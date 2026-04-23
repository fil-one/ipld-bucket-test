package pail_test

import (
	"context"
	"testing"

	"github.com/ipfs/go-cid"
	"github.com/multiformats/go-multihash"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/storacha/ipld-bucket-test/internal/backend"
	"github.com/storacha/ipld-bucket-test/internal/backends/pail"
	"github.com/storacha/ipld-bucket-test/internal/blockstore"
)

func rawCID(t *testing.T, b []byte) cid.Cid {
	t.Helper()
	mh, err := multihash.Sum(b, multihash.SHA2_256, -1)
	require.NoError(t, err)
	return cid.NewCidV1(cid.Raw, mh)
}

// newBackend constructs a fresh Pail-backed Backend for a single test.
func newBackend(t *testing.T) (backend.Backend, blockstore.Blockstore) {
	t.Helper()
	bs := blockstore.NewInMemory()
	return pail.New(), bs
}

// TestPail_RunsContractSuite invokes the shared contract suite over the Pail
// adapter. All contract assertions must pass.
func TestPail_RunsContractSuite(t *testing.T) {
	backend.RunContractSuite(t, newBackend)
}

// TestPail_AcceptsMultiSlashS3Keys documents the Pail-specific acceptance
// criterion (T6): multi-slash S3-style keys round-trip cleanly.
func TestPail_AcceptsMultiSlashS3Keys(t *testing.T) {
	ctx := context.Background()
	b, bs := newBackend(t)
	root, err := b.Empty(ctx, bs)
	require.NoError(t, err)

	keys := []string{
		"data/2026/04/13/file-001.parquet",
		"data/2026/04/13/file-002.parquet",
		"data/2026/04/14/file-003.parquet",
		"bucket/prefix/nested/inner/item.bin",
	}
	for _, k := range keys {
		v := []byte("v-" + k)
		vc := rawCID(t, v)
		require.NoError(t, bs.Put(ctx, vc, v))
		root, err = b.Put(ctx, bs, root, k, vc)
		require.NoErrorf(t, err, "Pail must accept multi-slash key %q", k)
	}

	for _, k := range keys {
		got, found, err := b.Get(ctx, bs, root, k)
		require.NoError(t, err)
		require.True(t, found, "multi-slash key %q must be retrievable", k)
		assert.True(t, got.Defined())
	}
}
