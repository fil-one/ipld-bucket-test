package backend

import (
	"bytes"
	"context"
	"sort"
	"testing"

	"github.com/ipfs/go-cid"
	"github.com/multiformats/go-multihash"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/storacha/ipld-bucket-test/internal/blockstore"
)

// NewBackendFunc constructs a fresh Backend + its paired Blockstore for a
// single subtest. The paired blockstore is used by the contract suite for all
// operations so each subtest is isolated.
type NewBackendFunc = func(t *testing.T) (Backend, blockstore.Blockstore)

// RunContractSuite runs every Backend-contract assertion as a t.Run subtest.
// It is the canonical location of the behavioral contract — any concrete
// adapter must pass this suite.
func RunContractSuite(t *testing.T, newBackend NewBackendFunc) {
	t.Helper()

	t.Run("EmptyReturnsDefinedRoot", func(t *testing.T) {
		ctx := context.Background()
		b, bs := newBackend(t)
		root, err := b.Empty(ctx, bs)
		require.NoError(t, err)
		assert.True(t, root.Defined(), "Empty must return a defined root CID")
	})

	t.Run("PutGetRoundtrip", func(t *testing.T) {
		ctx := context.Background()
		b, bs := newBackend(t)
		root, err := b.Empty(ctx, bs)
		require.NoError(t, err)

		v := []byte("value")
		vc := mustCID(t, v)
		require.NoError(t, bs.Put(ctx, vc, v))

		newRoot, err := b.Put(ctx, bs, root, "key", vc)
		require.NoError(t, err)
		assert.True(t, newRoot.Defined())

		got, found, err := b.Get(ctx, bs, newRoot, "key")
		require.NoError(t, err)
		require.True(t, found)
		assert.True(t, got.Equals(vc))
	})

	t.Run("GetAbsentKeyNotFoundNoError", func(t *testing.T) {
		ctx := context.Background()
		b, bs := newBackend(t)
		root, err := b.Empty(ctx, bs)
		require.NoError(t, err)
		got, found, err := b.Get(ctx, bs, root, "absent")
		require.NoError(t, err, "absent-key Get must not error")
		assert.False(t, found)
		assert.False(t, got.Defined())
	})

	t.Run("ListAllLexOrder", func(t *testing.T) {
		ctx := context.Background()
		b, bs := newBackend(t)
		root, err := b.Empty(ctx, bs)
		require.NoError(t, err)

		inputs := []string{"charlie", "alpha", "bravo"}
		for _, k := range inputs {
			vc := mustCID(t, []byte("v-"+k))
			require.NoError(t, bs.Put(ctx, vc, []byte("v-"+k)))
			root, err = b.Put(ctx, bs, root, k, vc)
			require.NoError(t, err)
		}
		entries, next, err := b.List(ctx, bs, root, "", 10, nil)
		require.NoError(t, err)
		assert.Empty(t, next)

		gotKeys := make([]string, len(entries))
		for i, e := range entries {
			gotKeys[i] = e.Key
		}
		wantKeys := append([]string(nil), inputs...)
		sort.Strings(wantKeys)
		assert.Equal(t, wantKeys, gotKeys)
	})

	t.Run("ListPrefixFilter", func(t *testing.T) {
		ctx := context.Background()
		b, bs := newBackend(t)
		root, err := b.Empty(ctx, bs)
		require.NoError(t, err)

		inputs := []string{"bucket/a", "bucket/b", "other/x", "bucket/c"}
		for _, k := range inputs {
			vc := mustCID(t, []byte(k))
			require.NoError(t, bs.Put(ctx, vc, []byte(k)))
			root, err = b.Put(ctx, bs, root, k, vc)
			require.NoError(t, err)
		}

		entries, _, err := b.List(ctx, bs, root, "bucket/", 100, nil)
		require.NoError(t, err)
		assert.Len(t, entries, 3)
		for _, e := range entries {
			assert.Truef(t, hasPrefix(e.Key, "bucket/"), "key %q should start with bucket/", e.Key)
		}
	})

	t.Run("ListPaginationCoversAllWithoutDuplicates", func(t *testing.T) {
		ctx := context.Background()
		b, bs := newBackend(t)
		root, err := b.Empty(ctx, bs)
		require.NoError(t, err)

		const total = 13
		want := make([]string, 0, total)
		for i := 0; i < total; i++ {
			k := padKey(i)
			vc := mustCID(t, []byte(k))
			require.NoError(t, bs.Put(ctx, vc, []byte(k)))
			root, err = b.Put(ctx, bs, root, k, vc)
			require.NoError(t, err)
			want = append(want, k)
		}
		sort.Strings(want)

		const pageSize = 5
		var got []string
		var cursor []byte
		for i := 0; i < 100; i++ {
			entries, next, err := b.List(ctx, bs, root, "", pageSize, cursor)
			require.NoError(t, err)
			for _, e := range entries {
				got = append(got, e.Key)
			}
			if len(next) == 0 {
				break
			}
			require.Equal(t, pageSize, len(entries), "non-final page must be full")
			require.False(t, bytes.Equal(next, cursor), "cursor must advance between pages")
			cursor = next
		}
		assert.Equal(t, want, got, "pagination must cover every key exactly once in order")
	})

	t.Run("PutOverwriteUpdatesValue", func(t *testing.T) {
		ctx := context.Background()
		b, bs := newBackend(t)
		root, err := b.Empty(ctx, bs)
		require.NoError(t, err)

		v1 := []byte("first")
		v2 := []byte("second")
		c1, c2 := mustCID(t, v1), mustCID(t, v2)
		require.NoError(t, bs.Put(ctx, c1, v1))
		require.NoError(t, bs.Put(ctx, c2, v2))

		root, err = b.Put(ctx, bs, root, "k", c1)
		require.NoError(t, err)
		root, err = b.Put(ctx, bs, root, "k", c2)
		require.NoError(t, err)

		got, found, err := b.Get(ctx, bs, root, "k")
		require.NoError(t, err)
		require.True(t, found)
		assert.True(t, got.Equals(c2), "second Put should overwrite first")
	})
}

func mustCID(t *testing.T, b []byte) cid.Cid {
	t.Helper()
	mh, err := multihash.Sum(b, multihash.SHA2_256, -1)
	require.NoError(t, err)
	return cid.NewCidV1(cid.Raw, mh)
}

func padKey(i int) string {
	out := make([]byte, 3)
	out[0] = byte('0' + (i/100)%10)
	out[1] = byte('0' + (i/10)%10)
	out[2] = byte('0' + i%10)
	return "k-" + string(out)
}

func hasPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}
