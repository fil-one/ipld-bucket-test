package cache_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/ipfs/go-cid"
	"github.com/multiformats/go-multihash"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/storacha/ipld-bucket-test/internal/blockstore"
	"github.com/storacha/ipld-bucket-test/internal/cache"
)

func rawCID(t *testing.T, b []byte) cid.Cid {
	t.Helper()
	mh, err := multihash.Sum(b, multihash.SHA2_256, -1)
	require.NoError(t, err)
	return cid.NewCidV1(cid.Raw, mh)
}

// countingBS wraps an in-memory blockstore and counts Get/Put calls so we can
// assert cache hit/miss semantics via call-count rather than by peeking into
// cache internals.
type countingBS struct {
	inner    blockstore.Blockstore
	getCalls int64
	putCalls int64
	hasCalls int64
}

func newCounting(inner blockstore.Blockstore) *countingBS {
	return &countingBS{inner: inner}
}

func (c *countingBS) Get(ctx context.Context, k cid.Cid) ([]byte, error) {
	atomic.AddInt64(&c.getCalls, 1)
	return c.inner.Get(ctx, k)
}
func (c *countingBS) Put(ctx context.Context, k cid.Cid, v []byte) error {
	atomic.AddInt64(&c.putCalls, 1)
	return c.inner.Put(ctx, k, v)
}
func (c *countingBS) Has(ctx context.Context, k cid.Cid) (bool, error) {
	atomic.AddInt64(&c.hasCalls, 1)
	return c.inner.Has(ctx, k)
}

func (c *countingBS) Gets() int64 { return atomic.LoadInt64(&c.getCalls) }
func (c *countingBS) Puts() int64 { return atomic.LoadInt64(&c.putCalls) }

func TestLRU_PutAndGetRoundtrip(t *testing.T) {
	ctx := context.Background()
	inner := newCounting(blockstore.NewInMemory())
	lru := cache.NewLRU(inner, cache.Config{SizeBlocks: 4})

	v := []byte("hello")
	c := rawCID(t, v)
	require.NoError(t, lru.Put(ctx, c, v))

	got, err := lru.Get(ctx, c)
	require.NoError(t, err)
	assert.Equal(t, v, got)
}

func TestLRU_HitDoesNotTouchInner(t *testing.T) {
	ctx := context.Background()
	inner := newCounting(blockstore.NewInMemory())
	lru := cache.NewLRU(inner, cache.Config{SizeBlocks: 4})

	v := []byte("warm")
	c := rawCID(t, v)
	require.NoError(t, lru.Put(ctx, c, v))

	before := inner.Gets()
	// Cache should be warm from Put (write-through + insert).
	_, err := lru.Get(ctx, c)
	require.NoError(t, err)
	assert.Equal(t, before, inner.Gets(), "cache hit must not call inner Get")
}

func TestLRU_MissCallsInnerAndCaches(t *testing.T) {
	ctx := context.Background()
	mem := blockstore.NewInMemory()

	v := []byte("cold")
	c := rawCID(t, v)
	// Pre-populate inner directly, not through cache.
	require.NoError(t, mem.Put(context.Background(), c, v))

	inner := newCounting(mem)
	lru := cache.NewLRU(inner, cache.Config{SizeBlocks: 4})

	// First Get: miss, calls inner, then caches.
	got, err := lru.Get(ctx, c)
	require.NoError(t, err)
	assert.Equal(t, v, got)
	assert.Equal(t, int64(1), inner.Gets(), "miss should call inner exactly once")

	// Second Get: hit, must not call inner again.
	got, err = lru.Get(ctx, c)
	require.NoError(t, err)
	assert.Equal(t, v, got)
	assert.Equal(t, int64(1), inner.Gets(), "subsequent hit must not call inner again")
}

func TestLRU_PutIsWriteThrough(t *testing.T) {
	ctx := context.Background()
	inner := newCounting(blockstore.NewInMemory())
	lru := cache.NewLRU(inner, cache.Config{SizeBlocks: 4})

	v := []byte("wt")
	c := rawCID(t, v)
	require.NoError(t, lru.Put(ctx, c, v))

	// Put must have been forwarded to inner.
	assert.Equal(t, int64(1), inner.Puts(), "Put must be write-through")

	// And inner must now have the value independently of cache.
	innerGot, err := inner.inner.Get(ctx, c)
	require.NoError(t, err)
	assert.Equal(t, v, innerGot)
}

func TestLRU_BoundedSizeEvictsOldest(t *testing.T) {
	ctx := context.Background()
	mem := blockstore.NewInMemory()
	inner := newCounting(mem)
	lru := cache.NewLRU(inner, cache.Config{SizeBlocks: 3})

	// Insert 4 distinct blocks in known order.
	values := make([][]byte, 4)
	cids := make([]cid.Cid, 4)
	for i := 0; i < 4; i++ {
		values[i] = []byte(fmt.Sprintf("v%d", i))
		cids[i] = rawCID(t, values[i])
		require.NoError(t, lru.Put(ctx, cids[i], values[i]))
	}

	// cids[0] is the oldest and should have been evicted. A Get for cids[0]
	// must now hit the inner (miss), while cids[1..3] should be hits.
	innerGetsBefore := inner.Gets()
	_, err := lru.Get(ctx, cids[0])
	require.NoError(t, err)
	assert.Equal(t, innerGetsBefore+1, inner.Gets(), "evicted entry must miss cache and hit inner")

	innerGetsBefore = inner.Gets()
	// cids[3] was last inserted; it should still be resident — but re-fetching
	// cids[0] we just did might have evicted cids[1]. To keep this robust we
	// check that cids[3] is still hot.
	_, err = lru.Get(ctx, cids[3])
	require.NoError(t, err)
	assert.Equal(t, innerGetsBefore, inner.Gets(), "most-recent entry should still be a hit")
}

func TestLRU_StatsReflectHitsMissesEvictions(t *testing.T) {
	ctx := context.Background()
	mem := blockstore.NewInMemory()
	inner := newCounting(mem)
	lru := cache.NewLRU(inner, cache.Config{SizeBlocks: 2})

	// Pre-populate inner so misses succeed.
	values := make([][]byte, 3)
	cids := make([]cid.Cid, 3)
	for i := 0; i < 3; i++ {
		values[i] = []byte(fmt.Sprintf("s%d", i))
		cids[i] = rawCID(t, values[i])
		require.NoError(t, mem.Put(ctx, cids[i], values[i]))
	}

	// Three misses — third causes an eviction.
	for i := 0; i < 3; i++ {
		_, err := lru.Get(ctx, cids[i])
		require.NoError(t, err)
	}
	// One hit (cids[2] is definitely resident as the most-recent fetch).
	_, err := lru.Get(ctx, cids[2])
	require.NoError(t, err)

	stats := lru.Stats()
	assert.Equal(t, uint64(3), stats.Misses, "expected 3 misses")
	assert.Equal(t, uint64(1), stats.Hits, "expected 1 hit")
	assert.GreaterOrEqual(t, stats.Evictions, uint64(1), "at least one eviction expected (size=2, 3 insertions)")
}

func TestLRU_DeterministicAccessPattern(t *testing.T) {
	// Same access pattern + same size → identical Stats in independent runs.
	ctx := context.Background()

	run := func() cache.Stats {
		mem := blockstore.NewInMemory()
		inner := newCounting(mem)
		lru := cache.NewLRU(inner, cache.Config{SizeBlocks: 4})

		// Populate 8 blocks then access in a fixed pattern.
		keys := make([]cid.Cid, 8)
		for i := 0; i < 8; i++ {
			v := []byte(fmt.Sprintf("k%d", i))
			k := rawCID(t, v)
			keys[i] = k
			require.NoError(t, mem.Put(ctx, k, v))
		}
		pattern := []int{0, 1, 2, 3, 0, 4, 5, 0, 6, 7, 0}
		for _, idx := range pattern {
			_, err := lru.Get(ctx, keys[idx])
			require.NoError(t, err)
		}
		return lru.Stats()
	}

	statsA := run()
	statsB := run()
	assert.Equal(t, statsA, statsB, "same access pattern must yield identical stats")
}
