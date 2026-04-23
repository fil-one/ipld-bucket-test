package workload_test

import (
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/storacha/ipld-bucket-test/internal/workload"
)

func TestGenerate_LengthEqualsScale(t *testing.T) {
	for _, scale := range []int{0, 1, 100, 1000} {
		t.Run("", func(t *testing.T) {
			ks, err := workload.Generate(workload.Params{
				Scale:   scale,
				Profile: workload.ProfileNestedS3,
				Seed:    1,
			})
			require.NoError(t, err)
			require.NotNil(t, ks)
			assert.Equal(t, scale, len(ks.Keys))
			assert.Equal(t, scale, len(ks.Values))
			assert.Equal(t, scale, len(ks.PutOrder))
		})
	}
}

func TestGenerate_Deterministic(t *testing.T) {
	params := workload.Params{
		Scale:   500,
		Profile: workload.ProfileNestedS3,
		Seed:    12345,
	}
	a, err := workload.Generate(params)
	require.NoError(t, err)
	b, err := workload.Generate(params)
	require.NoError(t, err)

	assert.Equal(t, a.Keys, b.Keys, "keys must be deterministic")
	assert.Equal(t, a.Values, b.Values, "values must be deterministic")
	assert.Equal(t, a.PutOrder, b.PutOrder, "put order must be deterministic")
}

func TestGenerate_DifferentSeedDifferentOutput(t *testing.T) {
	base := workload.Params{Scale: 200, Profile: workload.ProfileNestedS3, Seed: 1}
	other := base
	other.Seed = 2

	a, err := workload.Generate(base)
	require.NoError(t, err)
	b, err := workload.Generate(other)
	require.NoError(t, err)

	assert.NotEqual(t, a.Keys, b.Keys, "different seeds should produce different keys (extremely high probability)")
}

func TestGenerate_ProfileNestedS3HasMultipleSlashes(t *testing.T) {
	ks, err := workload.Generate(workload.Params{
		Scale:   200,
		Profile: workload.ProfileNestedS3,
		Seed:    1,
	})
	require.NoError(t, err)
	for i, k := range ks.Keys {
		assert.GreaterOrEqual(t, strings.Count(k, "/"), 2, "nested key %d has <2 slashes: %q", i, k)
	}
}

func TestGenerate_ProfileFlattenedHasExactlyOneSlash(t *testing.T) {
	ks, err := workload.Generate(workload.Params{
		Scale:   200,
		Profile: workload.ProfileFlattened,
		Seed:    1,
	})
	require.NoError(t, err)
	for i, k := range ks.Keys {
		assert.Equal(t, 1, strings.Count(k, "/"), "flattened key %d does not have exactly 1 slash: %q", i, k)
	}
}

func TestGenerate_KeysLexSorted(t *testing.T) {
	ks, err := workload.Generate(workload.Params{
		Scale:   500,
		Profile: workload.ProfileNestedS3,
		Seed:    3,
	})
	require.NoError(t, err)
	assert.True(t, sort.StringsAreSorted(ks.Keys), "Keys slice must be lex-sorted")
}

func TestGenerate_PutOrderIsPermutation(t *testing.T) {
	ks, err := workload.Generate(workload.Params{
		Scale:   300,
		Profile: workload.ProfileFlattened,
		Seed:    99,
	})
	require.NoError(t, err)

	seen := make(map[int]bool, len(ks.PutOrder))
	for _, idx := range ks.PutOrder {
		assert.GreaterOrEqual(t, idx, 0, "PutOrder entry %d out of range", idx)
		assert.Less(t, idx, len(ks.Keys), "PutOrder entry %d out of range", idx)
		assert.False(t, seen[idx], "duplicate in PutOrder: %d", idx)
		seen[idx] = true
	}
	assert.Equal(t, len(ks.Keys), len(seen), "PutOrder must cover every index exactly once")
}

func TestGenerate_NestedAndFlattenedRepresentSameLogicalPaths(t *testing.T) {
	// Brief requirement: "the two formats represent the same logical paths so
	// results are comparable". With the same Seed + Scale, the workload
	// generator should produce parallel key sets — each nested key must map to
	// a corresponding flattened key representing the same logical path. We
	// probe this by asserting the two key sets are the same length and their
	// values align index-for-index.
	nested, err := workload.Generate(workload.Params{
		Scale: 150, Profile: workload.ProfileNestedS3, Seed: 7,
	})
	require.NoError(t, err)
	flat, err := workload.Generate(workload.Params{
		Scale: 150, Profile: workload.ProfileFlattened, Seed: 7,
	})
	require.NoError(t, err)

	require.Equal(t, len(nested.Keys), len(flat.Keys))
	// Values mirror the same logical path-index, so with the same seed+scale
	// they should be equal across profiles.
	assert.Equal(t, nested.Values, flat.Values, "Values must match across profiles for the same seed")
}

func TestGenerate_ValuesDeterministicPerIndex(t *testing.T) {
	ks1, err := workload.Generate(workload.Params{Scale: 50, Profile: workload.ProfileNestedS3, Seed: 11})
	require.NoError(t, err)
	ks2, err := workload.Generate(workload.Params{Scale: 50, Profile: workload.ProfileNestedS3, Seed: 11})
	require.NoError(t, err)
	for i := 0; i < 50; i++ {
		assert.True(t, ks1.Values[i].Equals(ks2.Values[i]), "value at index %d not deterministic", i)
	}
}

func TestGenerate_EmptyScale(t *testing.T) {
	ks, err := workload.Generate(workload.Params{Scale: 0, Profile: workload.ProfileNestedS3, Seed: 1})
	require.NoError(t, err)
	require.NotNil(t, ks)
	assert.Empty(t, ks.Keys)
	assert.Empty(t, ks.Values)
	assert.Empty(t, ks.PutOrder)
}
