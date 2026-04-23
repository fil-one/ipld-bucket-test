// PROPOSED replacement for:
//   ipld-bucket-test/internal/latency/blockstore_test.go
//
// Reviewer-approved rewrite (TEST_BUG verdict). Replaces wall-clock tolerance
// assertions with testing/synctest (Go 1.25 stable) so assertions are exact
// and deterministic across platforms (macOS/Apple Silicon, Linux, CI VMs).
//
// To apply:
//   cp .specs/active/ipld-bucket-test/disputes/T3-blockstore_test.go.txt \
//      ipld-bucket-test/internal/latency/blockstore_test.go
//
// Then update the tests-snapshot copy to match:
//   cp ipld-bucket-test/internal/latency/blockstore_test.go \
//      .specs/active/ipld-bucket-test/tests-snapshot/internal/latency/blockstore_test.go
//
// Then log the dispute resolution:
//   echo '{"event":"test_dispute","test":"TestLatencyBlockstore_MeanLatencyWithinTenPercent","file":"internal/latency/blockstore_test.go","verdict":"TEST_BUG","resolution":"rewrite_with_synctest","reason":"wall-clock tolerance-floor approach is platform-fragile; Go 1.25 testing/synctest gives virtual-time determinism","fix":"all 6 tests rewritten under synctest.Test; exact duration assertions replace tolerance floors","timestamp":"2026-04-22T00:00:00Z"}' \
//     >> .specs/telemetry.jsonl
//
// The phase-gate hook blocks test-file edits in implement phase, so Claude
// cannot apply this directly — follow-up AIPIP-0013 proposes a token-based
// override for reviewer-authorized test edits.

package latency_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ipfs/go-cid"
	"github.com/multiformats/go-multihash"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/storacha/ipld-bucket-test/internal/blockstore"
	"github.com/storacha/ipld-bucket-test/internal/latency"
)

func rawCID(t *testing.T, b []byte) cid.Cid {
	t.Helper()
	mh, err := multihash.Sum(b, multihash.SHA2_256, -1)
	require.NoError(t, err)
	return cid.NewCidV1(cid.Raw, mh)
}

func newBase(t *testing.T) blockstore.Blockstore {
	t.Helper()
	return blockstore.NewInMemory()
}

func TestLatencyBlockstore_ReadDelayAppliedOnGet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		inner := newBase(t)
		v := []byte("hello")
		c := rawCID(t, v)
		require.NoError(t, inner.Put(ctx, c, v))

		cfg := latency.Config{
			Read:  latency.Delay{Base: 20 * time.Millisecond, Jitter: latency.ConstantJitter(0)},
			Write: latency.Delay{Base: 0, Jitter: latency.ConstantJitter(0)},
			Seed:  1,
		}
		lbs := latency.New(inner, cfg)

		start := time.Now()
		_, err := lbs.Get(ctx, c)
		elapsed := time.Since(start)
		require.NoError(t, err)

		// Under synctest, virtual time advances by exactly the configured sleep —
		// no scheduler overshoot, no platform variance.
		assert.Equal(t, 20*time.Millisecond, elapsed, "Get must advance virtual clock by exactly Base read delay")
	})
}

func TestLatencyBlockstore_WriteDelayAppliedOnPut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		inner := newBase(t)

		cfg := latency.Config{
			Read:  latency.Delay{Base: 0, Jitter: latency.ConstantJitter(0)},
			Write: latency.Delay{Base: 15 * time.Millisecond, Jitter: latency.ConstantJitter(0)},
			Seed:  1,
		}
		lbs := latency.New(inner, cfg)

		v := []byte("hi")
		c := rawCID(t, v)

		start := time.Now()
		require.NoError(t, lbs.Put(ctx, c, v))
		elapsed := time.Since(start)

		assert.Equal(t, 15*time.Millisecond, elapsed, "Put must advance virtual clock by exactly Base write delay")
	})
}

func TestLatencyBlockstore_ReadAndWriteDelaysIndependent(t *testing.T) {
	// Zero read delay, non-zero write delay: read path must not be delayed.
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		inner := newBase(t)
		v := []byte("x")
		c := rawCID(t, v)
		require.NoError(t, inner.Put(ctx, c, v))

		cfg := latency.Config{
			Read:  latency.Delay{Base: 0, Jitter: latency.ConstantJitter(0)},
			Write: latency.Delay{Base: 50 * time.Millisecond, Jitter: latency.ConstantJitter(0)},
			Seed:  42,
		}
		lbs := latency.New(inner, cfg)

		start := time.Now()
		_, err := lbs.Get(ctx, c)
		getElapsed := time.Since(start)
		require.NoError(t, err)

		assert.Equal(t, time.Duration(0), getElapsed, "Get must not be delayed by Write config (got %v)", getElapsed)
	})
}

func TestLatencyBlockstore_MeanLatencyMatchesJitterDistribution(t *testing.T) {
	// Under virtual time there is no scheduler noise — the only remaining
	// variance is the jitter RNG sample variance itself.
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		inner := newBase(t)
		v := []byte("stat")
		c := rawCID(t, v)
		require.NoError(t, inner.Put(ctx, c, v))

		base := 5 * time.Millisecond
		jMin, jMax := 0*time.Millisecond, 2*time.Millisecond
		expectedMean := base + (jMin+jMax)/2

		cfg := latency.Config{
			Read:  latency.Delay{Base: base, Jitter: latency.UniformJitter(jMin, jMax)},
			Write: latency.Delay{Base: 0, Jitter: latency.ConstantJitter(0)},
			Seed:  7,
		}
		lbs := latency.New(inner, cfg)

		const samples = 200
		var total time.Duration
		for i := 0; i < samples; i++ {
			start := time.Now()
			_, err := lbs.Get(ctx, c)
			total += time.Since(start)
			require.NoError(t, err)
		}
		meanActual := total / samples

		// Standard error of the mean for Uniform(0, 2ms) over 200 samples is
		// (2ms/sqrt(12)) / sqrt(200) ≈ 41µs. A 300µs tolerance is ~7σ headroom
		// while still tight enough to catch an actually-broken jitter.
		tol := 300 * time.Microsecond
		delta := meanActual - expectedMean
		if delta < 0 {
			delta = -delta
		}
		assert.LessOrEqual(t, delta, tol, "mean observed %v vs expected %v (tol %v)", meanActual, expectedMean, tol)
	})
}

func TestLatencyBlockstore_SameSeedSameSequence(t *testing.T) {
	// The load-bearing assertion is on latency.SampleSequence — deterministic
	// and platform-independent; no synctest required for that part. The
	// smoke-run portion (actually running Gets through the latency blockstore)
	// is wrapped in synctest so it's fast and deterministic too.
	ctx := context.Background()

	runGets := func(t *testing.T, seed int64, n int) {
		t.Helper()
		synctest.Test(t, func(t *testing.T) {
			inner := newBase(t)
			v := []byte("seed")
			c := rawCID(t, v)
			require.NoError(t, inner.Put(ctx, c, v))

			cfg := latency.Config{
				Read:  latency.Delay{Base: 0, Jitter: latency.UniformJitter(0, 5*time.Millisecond)},
				Write: latency.Delay{Base: 0, Jitter: latency.ConstantJitter(0)},
				Seed:  seed,
			}
			lbs := latency.New(inner, cfg)

			for i := 0; i < n; i++ {
				_, err := lbs.Get(ctx, c)
				require.NoError(t, err)
			}
		})
	}

	runGets(t, 12345, 20)

	seqA := latency.SampleSequence(latency.UniformJitter(0, 5*time.Millisecond), 12345, 20)
	seqB := latency.SampleSequence(latency.UniformJitter(0, 5*time.Millisecond), 12345, 20)
	assert.Equal(t, seqA, seqB, "same seed must produce the same jitter sequence")

	seqC := latency.SampleSequence(latency.UniformJitter(0, 5*time.Millisecond), 67890, 20)
	assert.NotEqual(t, seqA, seqC, "different seed must produce different jitter sequence")
}

func TestLatencyBlockstore_ErrorsPassThroughWithDelay(t *testing.T) {
	// Even when the inner blockstore returns an error, latency must still be
	// applied (the simulated round-trip is paid regardless of result) and the
	// error must be returned unchanged.
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		inner := newBase(t) // empty — Get will return ErrNotFound

		cfg := latency.Config{
			Read:  latency.Delay{Base: 20 * time.Millisecond, Jitter: latency.ConstantJitter(0)},
			Write: latency.Delay{Base: 0, Jitter: latency.ConstantJitter(0)},
			Seed:  99,
		}
		lbs := latency.New(inner, cfg)

		missing := rawCID(t, []byte("absent"))
		start := time.Now()
		_, err := lbs.Get(ctx, missing)
		elapsed := time.Since(start)

		require.Error(t, err)
		assert.True(t, errors.Is(err, blockstore.ErrNotFound), "error from inner must pass through unchanged")
		assert.Equal(t, 20*time.Millisecond, elapsed, "latency must apply even when inner errors")
	})
}
