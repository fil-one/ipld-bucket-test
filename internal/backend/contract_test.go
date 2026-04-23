// Package backend_test exercises the Backend contract and documents the
// RunContractSuite entry point that concrete adapters must satisfy.
//
// Implementation note for Phase 4: RunContractSuite must be callable from
// sibling test packages (internal/backends/pail, internal/backends/mst). In
// Go, _test files cannot be imported across packages — so the runner must be
// defined in a non-test file (e.g. internal/backend/contract.go) that
// declares `func RunContractSuite(t *testing.T, newBackend NewBackendFunc)`.
// The assertions this file exercises via an internal harness instance must
// match those the exported runner performs, one-for-one.
package backend_test

import (
	"bytes"
	"context"
	"sort"
	"testing"

	"github.com/ipfs/go-cid"
	"github.com/multiformats/go-multihash"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/storacha/ipld-bucket-test/internal/backend"
	"github.com/storacha/ipld-bucket-test/internal/blockstore"
)

func mustCID(t *testing.T, b []byte) cid.Cid {
	t.Helper()
	mh, err := multihash.Sum(b, multihash.SHA2_256, -1)
	require.NoError(t, err)
	return cid.NewCidV1(cid.Raw, mh)
}

// padKey produces a lex-sortable 3-digit key suffix.
func padKey(i int) string {
	out := make([]byte, 3)
	out[0] = byte('0' + (i/100)%10)
	out[1] = byte('0' + (i/10)%10)
	out[2] = byte('0' + i%10)
	return "k-" + string(out)
}

// TestRunContractSuite_SignatureExists is a compile-time assertion that the
// exported RunContractSuite helper has the signature the brief promises.
// During RED (pre-implementation) this test fails to compile, which is the
// point — it anchors the public shape.
func TestRunContractSuite_SignatureExists(t *testing.T) {
	// Reference the exported symbol so compilation fails loudly if it is
	// missing or mis-typed.
	var _ func(t *testing.T, newBackend func(t *testing.T) (backend.Backend, blockstore.Blockstore)) = backend.RunContractSuite
	t.Log("RunContractSuite symbol is present with the expected signature")
}

// TestContractSuite_AgainstInMemoryReferenceBackend exercises every contract
// assertion against a simple, in-package reference backend that ships with
// the harness for sanity-checking the suite itself. The reference backend
// is expected to exist at backend.NewReferenceBackend — a trivial map-based
// implementation useful as a test oracle.
func TestContractSuite_AgainstInMemoryReferenceBackend(t *testing.T) {
	backend.RunContractSuite(t, func(t *testing.T) (backend.Backend, blockstore.Blockstore) {
		return backend.NewReferenceBackend(), blockstore.NewInMemory()
	})
}

// Below we also assert each individual contract directly, so that if a
// future refactor moves RunContractSuite around, the contract remains
// documented in one place.

func testSuiteSetup(t *testing.T) (backend.Backend, blockstore.Blockstore, cid.Cid) {
	t.Helper()
	ctx := context.Background()
	b := backend.NewReferenceBackend()
	bs := blockstore.NewInMemory()
	root, err := b.Empty(ctx, bs)
	require.NoError(t, err)
	return b, bs, root
}

func TestBackendContract_EmptyReturnsDefinedRoot(t *testing.T) {
	_, _, root := testSuiteSetup(t)
	assert.True(t, root.Defined(), "Empty must return a defined root CID")
}

func TestBackendContract_PutGetRoundtrip(t *testing.T) {
	ctx := context.Background()
	b, bs, root := testSuiteSetup(t)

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
}

func TestBackendContract_GetAbsentKeyNotFoundNoError(t *testing.T) {
	ctx := context.Background()
	b, bs, root := testSuiteSetup(t)
	got, found, err := b.Get(ctx, bs, root, "absent")
	require.NoError(t, err, "absent-key Get must not error")
	assert.False(t, found)
	assert.False(t, got.Defined())
}

func TestBackendContract_ListAllLexOrder(t *testing.T) {
	ctx := context.Background()
	b, bs, root := testSuiteSetup(t)

	inputs := []string{"charlie", "alpha", "bravo"}
	var err error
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
}

func TestBackendContract_ListPrefixFilter(t *testing.T) {
	ctx := context.Background()
	b, bs, root := testSuiteSetup(t)

	inputs := []string{"bucket/a", "bucket/b", "other/x", "bucket/c"}
	var err error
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
		assert.Truef(t, startsWith(e.Key, "bucket/"), "key %q should start with bucket/", e.Key)
	}
}

func TestBackendContract_ListPaginationCoversAllWithoutDuplicates(t *testing.T) {
	ctx := context.Background()
	b, bs, root := testSuiteSetup(t)

	const total = 13
	want := make([]string, 0, total)
	var err error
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
		// Cursors must be comparable bytes; equality across pages would signal a bug.
		require.False(t, bytes.Equal(next, cursor), "cursor must advance between pages")
		cursor = next
	}
	assert.Equal(t, want, got, "pagination must cover every key exactly once in order")
}

func TestBackendContract_PutOverwriteUpdatesValue(t *testing.T) {
	ctx := context.Background()
	b, bs, root := testSuiteSetup(t)

	v1 := []byte("first")
	v2 := []byte("second")
	c1, c2 := mustCID(t, v1), mustCID(t, v2)
	require.NoError(t, bs.Put(ctx, c1, v1))
	require.NoError(t, bs.Put(ctx, c2, v2))

	var err error
	root, err = b.Put(ctx, bs, root, "k", c1)
	require.NoError(t, err)
	root, err = b.Put(ctx, bs, root, "k", c2)
	require.NoError(t, err)

	got, found, err := b.Get(ctx, bs, root, "k")
	require.NoError(t, err)
	require.True(t, found)
	assert.True(t, got.Equals(c2), "second Put should overwrite first")
}

func startsWith(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}
