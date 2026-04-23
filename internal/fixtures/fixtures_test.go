package fixtures_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ipfs/go-cid"
	"github.com/multiformats/go-multihash"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/storacha/ipld-bucket-test/internal/blockstore"
	"github.com/storacha/ipld-bucket-test/internal/fixtures"
	"github.com/storacha/ipld-bucket-test/internal/workload"
)

func rawCID(t *testing.T, b []byte) cid.Cid {
	t.Helper()
	mh, err := multihash.Sum(b, multihash.SHA2_256, -1)
	require.NoError(t, err)
	return cid.NewCidV1(cid.Raw, mh)
}

// buildFixture constructs a deterministic fixture suitable for round-trip
// testing — a small Keyset, a blockstore with a handful of blocks, and a
// root CID.
func buildFixture(t *testing.T) *fixtures.Fixture {
	t.Helper()
	ctx := context.Background()
	bs := blockstore.NewInMemory()

	// Tiny deterministic keyset.
	ks, err := workload.Generate(workload.Params{
		Scale:   10,
		Profile: workload.ProfileNestedS3,
		Seed:    42,
	})
	require.NoError(t, err)

	// Add a couple of arbitrary blocks to the blockstore so the fixture has
	// content to round-trip.
	for i := 0; i < 5; i++ {
		v := []byte{byte(i), byte(i + 1), byte(i + 2)}
		vc := rawCID(t, v)
		require.NoError(t, bs.Put(ctx, vc, v))
	}
	rootData := []byte("pretend-root")
	rootCID := rawCID(t, rootData)
	require.NoError(t, bs.Put(ctx, rootCID, rootData))

	return &fixtures.Fixture{
		Keyset:     ks,
		Blockstore: bs,
		Root:       rootCID,
	}
}

func TestFixture_RoundtripBitIdentical(t *testing.T) {
	dir := t.TempDir()
	orig := buildFixture(t)

	backend := "pail"
	profile := workload.ProfileNestedS3
	scale := 10
	seed := int64(42)

	require.NoError(t, fixtures.Save(dir, backend, profile, scale, seed, orig))

	loaded, present, err := fixtures.Load(dir, backend, profile, scale, seed)
	require.NoError(t, err)
	require.True(t, present, "fixture must be marked present after save")
	require.NotNil(t, loaded)

	assert.Equal(t, orig.Keyset.Keys, loaded.Keyset.Keys, "Keys must round-trip")
	assert.Equal(t, orig.Keyset.Values, loaded.Keyset.Values, "Values must round-trip")
	assert.Equal(t, orig.Keyset.PutOrder, loaded.Keyset.PutOrder, "PutOrder must round-trip")
	assert.True(t, orig.Root.Equals(loaded.Root), "Root CID must round-trip")

	// Blockstore contents must round-trip identically — iterate over every CID
	// known in the original and assert the loaded blockstore returns the same
	// bytes.
	ctx := context.Background()
	for _, vc := range orig.Keyset.Values {
		// Values may or may not have been inserted into the blockstore; only
		// assert for those we explicitly added. The ones we inserted above are
		// covered by the manual loop in buildFixture.
		_ = vc
	}
	// Assert the manually-inserted blocks are present.
	for i := 0; i < 5; i++ {
		v := []byte{byte(i), byte(i + 1), byte(i + 2)}
		vc := rawCID(t, v)
		got, err := loaded.Blockstore.Get(ctx, vc)
		require.NoError(t, err, "block %d must be recoverable after roundtrip", i)
		assert.Equal(t, v, got)
	}
	// And the root block.
	gotRoot, err := loaded.Blockstore.Get(ctx, orig.Root)
	require.NoError(t, err)
	assert.Equal(t, []byte("pretend-root"), gotRoot)
}

func TestFixture_LoadMissingReturnsPresentFalseNoError(t *testing.T) {
	dir := t.TempDir()
	loaded, present, err := fixtures.Load(dir, "pail", workload.ProfileNestedS3, 100, 1)
	require.NoError(t, err, "missing fixture must not be an error")
	assert.False(t, present, "missing fixture must report present=false")
	assert.Nil(t, loaded)
}

func TestFixture_LoadCorruptedReturnsPresentFalseWithError(t *testing.T) {
	dir := t.TempDir()
	orig := buildFixture(t)
	require.NoError(t, fixtures.Save(dir, "pail", workload.ProfileNestedS3, 10, 42, orig))

	// Corrupt a file inside the fixture directory. We look for any regular
	// file beneath dir and truncate it.
	var corrupted string
	err := filepath.Walk(dir, func(path string, info os.FileInfo, werr error) error {
		if werr != nil {
			return werr
		}
		if info.Mode().IsRegular() && corrupted == "" {
			corrupted = path
		}
		return nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, corrupted, "expected at least one file in the saved fixture")
	// Truncate to a short/invalid payload.
	require.NoError(t, os.WriteFile(corrupted, []byte{0x00}, 0o644))

	loaded, present, err := fixtures.Load(dir, "pail", workload.ProfileNestedS3, 10, 42)
	require.Error(t, err, "corrupted fixture must surface a non-nil error")
	assert.False(t, present, "corrupted fixture must report present=false")
	assert.Nil(t, loaded)
}

func TestFixture_DirectoryLayoutIsScopedByParams(t *testing.T) {
	// Different (backend, profile, scale, seed) tuples must live in different
	// subdirectories — verifying our key scheme is actually scoped. We don't
	// assert exact directory names (that's an internal detail), only that
	// two distinct Save calls with different params don't clobber each other.
	dir := t.TempDir()
	a := buildFixture(t)
	b := buildFixture(t)

	require.NoError(t, fixtures.Save(dir, "pail", workload.ProfileNestedS3, 10, 42, a))
	require.NoError(t, fixtures.Save(dir, "mst", workload.ProfileFlattened, 20, 99, b))

	loadedA, presentA, err := fixtures.Load(dir, "pail", workload.ProfileNestedS3, 10, 42)
	require.NoError(t, err)
	require.True(t, presentA)
	require.NotNil(t, loadedA)

	loadedB, presentB, err := fixtures.Load(dir, "mst", workload.ProfileFlattened, 20, 99)
	require.NoError(t, err)
	require.True(t, presentB)
	require.NotNil(t, loadedB)

	// Loading with the A-tuple must not accidentally surface B's fixture.
	_, presentMissing, err := fixtures.Load(dir, "pail", workload.ProfileFlattened, 10, 42)
	require.NoError(t, err)
	assert.False(t, presentMissing, "unrelated tuple must miss")
}
