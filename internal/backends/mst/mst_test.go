package mst_test

import (
	"context"
	"testing"

	"github.com/ipfs/go-cid"
	"github.com/multiformats/go-multihash"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/storacha/ipld-bucket-test/internal/backend"
	"github.com/storacha/ipld-bucket-test/internal/backends/mst"
	"github.com/storacha/ipld-bucket-test/internal/blockstore"
)

func rawCID(t *testing.T, b []byte) cid.Cid {
	t.Helper()
	mh, err := multihash.Sum(b, multihash.SHA2_256, -1)
	require.NoError(t, err)
	return cid.NewCidV1(cid.Raw, mh)
}

func newBackend(t *testing.T) (backend.Backend, blockstore.Blockstore) {
	t.Helper()
	bs := blockstore.NewInMemory()
	return mst.New(), bs
}

// TestMST_RunsContractSuite invokes the shared contract suite over the MST
// adapter — all contract assertions must pass.
func TestMST_RunsContractSuite(t *testing.T) {
	backend.RunContractSuite(t, newBackend)
}

// TestMST_AcceptsMultiSlashKeysAfterPatch confirms that the vendored patch
// relaxing indigo's single-slash key regex is in effect. Upstream MST would
// reject keys with more than one slash; this test must succeed for the
// benchmark to be meaningful. Keep it separate from the shared suite so
// regressing the patch produces a specific failure.
func TestMST_AcceptsMultiSlashKeysAfterPatch(t *testing.T) {
	ctx := context.Background()
	b, bs := newBackend(t)
	root, err := b.Empty(ctx, bs)
	require.NoError(t, err)

	multiSlashKeys := []string{
		"data/2026/04/13/file-001.parquet",
		"data/2026/04/13/file-002.parquet",
		"data/2026/04/14/file-003.parquet",
		"bucket/prefix/nested/inner/item.bin",
	}

	for _, k := range multiSlashKeys {
		v := []byte("v-" + k)
		vc := rawCID(t, v)
		require.NoError(t, bs.Put(ctx, vc, v))

		root, err = b.Put(ctx, bs, root, k, vc)
		require.NoErrorf(t, err,
			"MST adapter must accept multi-slash key %q (vendored patch must be applied)", k)
	}

	// And every one must be retrievable — the patch must not have broken core behavior.
	for _, k := range multiSlashKeys {
		got, found, err := b.Get(ctx, bs, root, k)
		require.NoError(t, err)
		require.True(t, found, "multi-slash key %q must round-trip", k)
		assert.True(t, got.Defined())
	}
}
