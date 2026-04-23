package blockstore_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/ipfs/go-cid"
	"github.com/multiformats/go-multihash"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/storacha/ipld-bucket-test/internal/blockstore"
)

// cidOf builds a deterministic CID for some bytes — we use raw codec (0x55)
// because the blockstore must be codec-agnostic.
func cidOf(t *testing.T, data []byte) cid.Cid {
	t.Helper()
	mh, err := multihash.Sum(data, multihash.SHA2_256, -1)
	require.NoError(t, err)
	return cid.NewCidV1(cid.Raw, mh)
}

func TestInMemoryBlockstore_PutGetRoundtrip(t *testing.T) {
	ctx := context.Background()
	bs := blockstore.NewInMemory()

	value := []byte("hello, world")
	c := cidOf(t, value)

	require.NoError(t, bs.Put(ctx, c, value))

	got, err := bs.Get(ctx, c)
	require.NoError(t, err)
	assert.Equal(t, value, got, "Get must return bit-identical bytes")
}

func TestInMemoryBlockstore_GetAbsentReturnsErrNotFound(t *testing.T) {
	ctx := context.Background()
	bs := blockstore.NewInMemory()

	missing := cidOf(t, []byte("not-there"))
	_, err := bs.Get(ctx, missing)
	require.Error(t, err)
	assert.True(t, errors.Is(err, blockstore.ErrNotFound), "absent CID must return ErrNotFound (got %v)", err)
}

func TestInMemoryBlockstore_HasSemantics(t *testing.T) {
	ctx := context.Background()
	bs := blockstore.NewInMemory()

	present := []byte("present")
	cPresent := cidOf(t, present)
	require.NoError(t, bs.Put(ctx, cPresent, present))

	hasPresent, err := bs.Has(ctx, cPresent)
	require.NoError(t, err)
	assert.True(t, hasPresent, "Has must return true for stored CID")

	cAbsent := cidOf(t, []byte("absent"))
	hasAbsent, err := bs.Has(ctx, cAbsent)
	require.NoError(t, err, "Has on absent CID must not return an error")
	assert.False(t, hasAbsent, "Has must return false for absent CID")
}

func TestInMemoryBlockstore_ConcurrentPutGetIsSafe(t *testing.T) {
	ctx := context.Background()
	bs := blockstore.NewInMemory()

	const goroutines = 32
	const perG = 64

	var wg sync.WaitGroup
	wg.Add(goroutines)
	for g := 0; g < goroutines; g++ {
		go func(g int) {
			defer wg.Done()
			for i := 0; i < perG; i++ {
				data := []byte(fmt.Sprintf("g%d-i%d", g, i))
				c := cidOf(t, data)
				require.NoError(t, bs.Put(ctx, c, data))
				got, err := bs.Get(ctx, c)
				require.NoError(t, err)
				assert.Equal(t, data, got)
			}
		}(g)
	}
	wg.Wait()

	// Post-condition: all entries should be retrievable.
	for g := 0; g < goroutines; g++ {
		for i := 0; i < perG; i++ {
			data := []byte(fmt.Sprintf("g%d-i%d", g, i))
			c := cidOf(t, data)
			has, err := bs.Has(ctx, c)
			require.NoError(t, err)
			assert.True(t, has, "concurrent-inserted CID must be retrievable")
		}
	}
}

func TestInMemoryBlockstore_PutIsIdempotent(t *testing.T) {
	ctx := context.Background()
	bs := blockstore.NewInMemory()

	v := []byte("duplicate")
	c := cidOf(t, v)
	require.NoError(t, bs.Put(ctx, c, v))
	require.NoError(t, bs.Put(ctx, c, v), "Put of the same (CID, bytes) pair must be idempotent")

	got, err := bs.Get(ctx, c)
	require.NoError(t, err)
	assert.Equal(t, v, got)
}
