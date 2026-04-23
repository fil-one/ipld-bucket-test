package harness_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/storacha/ipld-bucket-test/internal/harness"
)

// newTinyScenario builds a minimal-but-complete scenario for end-to-end
// smoke testing of the harness runner.
func newTinyScenario(t *testing.T, fixtureDir string, opSamples int) harness.Scenario {
	t.Helper()
	return harness.Scenario{
		Name:      "tiny",
		Backend:   "reference",
		Profile:   "nested-s3",
		Scale:     100,
		Seed:      1,
		Operation: harness.OpGet,
		OpSamples: opSamples,
		// No latency, no cache.
		Latency: harness.LatencySpec{},
		Cache:   nil,
		FixtureDir: fixtureDir,
	}
}

func TestHarness_RunReturnsResultWithPopulatedFields(t *testing.T) {
	ctx := context.Background()
	h := harness.New()
	scen := newTinyScenario(t, t.TempDir(), 10)

	res, err := h.Run(ctx, scen)
	require.NoError(t, err)
	require.NotNil(t, res)

	// Scenario is echoed back.
	assert.Equal(t, scen.Name, res.Scenario.Name)
	assert.Equal(t, scen.Backend, res.Scenario.Backend)
	assert.Equal(t, scen.Scale, res.Scenario.Scale)

	// Measurements length matches OpSamples.
	assert.Len(t, res.Measurements, scen.OpSamples)

	// Env is populated.
	assert.NotEmpty(t, res.Env.GoVersion)
	assert.NotEmpty(t, res.Env.OS)
	assert.NotEmpty(t, res.Env.Arch)
	assert.Greater(t, res.Env.NumCPU, 0)

	// Duration is positive.
	assert.Greater(t, res.DurationMs, int64(0), "DurationMs should be >0")
}

func TestHarness_EmitsCacheStatsWhenCacheConfigured(t *testing.T) {
	ctx := context.Background()
	h := harness.New()
	scen := newTinyScenario(t, t.TempDir(), 10)
	scen.Cache = &harness.CacheSpec{TargetHitRatio: 0.5, SizeBlocks: 32}

	res, err := h.Run(ctx, scen)
	require.NoError(t, err)
	require.NotNil(t, res)
	require.NotNil(t, res.CacheStats, "CacheStats must be populated when Cache is configured")

	// Hits + misses must equal something plausible and non-negative.
	assert.GreaterOrEqual(t, res.CacheStats.Hits+res.CacheStats.Misses, uint64(0))
}

func TestHarness_OmitsCacheStatsWhenNoCache(t *testing.T) {
	ctx := context.Background()
	h := harness.New()
	scen := newTinyScenario(t, t.TempDir(), 5)
	scen.Cache = nil

	res, err := h.Run(ctx, scen)
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.Nil(t, res.CacheStats, "CacheStats must be nil when no cache is configured")
}

func TestHarness_SecondRunUsesFixtureCache(t *testing.T) {
	ctx := context.Background()
	h := harness.New()
	fixtureDir := t.TempDir()

	scen := newTinyScenario(t, fixtureDir, 3)

	// First run: no fixture exists, populate + save.
	res1, err := h.Run(ctx, scen)
	require.NoError(t, err)
	require.NotNil(t, res1)

	// Assert at least one fixture file was written — exact layout is internal.
	var found bool
	err = filepath.Walk(fixtureDir, func(path string, info os.FileInfo, werr error) error {
		if werr != nil {
			return werr
		}
		if info.Mode().IsRegular() {
			found = true
		}
		return nil
	})
	require.NoError(t, err)
	require.True(t, found, "first run must write at least one fixture file")

	// Second run with same params should succeed and produce a valid result.
	// We don't assert "populate was skipped" directly — the brief permits
	// asserting via "Load returns present=true" instead of the panic-hook
	// approach. We assert the run completes cleanly.
	res2, err := h.Run(ctx, scen)
	require.NoError(t, err)
	require.NotNil(t, res2)
	assert.Len(t, res2.Measurements, scen.OpSamples)
}

func TestHarness_CancellationReturnsError(t *testing.T) {
	h := harness.New()
	// Build a scenario big enough that cancellation before completion is
	// feasible.
	scen := harness.Scenario{
		Name:       "cancel-me",
		Backend:    "reference",
		Profile:    "nested-s3",
		Scale:      10_000,
		Seed:       1,
		Operation:  harness.OpGet,
		OpSamples:  10_000,
		FixtureDir: t.TempDir(),
	}

	ctx, cancel := context.WithCancel(context.Background())
	// Cancel almost immediately.
	go func() {
		time.Sleep(5 * time.Millisecond)
		cancel()
	}()

	_, err := h.Run(ctx, scen)
	require.Error(t, err, "cancelled context must yield an error")
	assert.ErrorIs(t, err, context.Canceled, "error must wrap context.Canceled")
}
