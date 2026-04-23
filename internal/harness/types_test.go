package harness_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/storacha/ipld-bucket-test/internal/harness"
)

func TestScenario_JSONRoundtripLossless(t *testing.T) {
	s := harness.Scenario{
		Name:      "test-scenario",
		Backend:   "pail",
		Profile:   "nested-s3",
		Scale:     1000,
		Seed:      42,
		Operation: harness.OpGet,
		OpSamples: 100,
		Latency: harness.LatencySpec{
			ReadBaseMs:    1,
			ReadJitterMs:  0.5,
			WriteBaseMs:   2,
			WriteJitterMs: 0.5,
			Distribution: "uniform",
		},
		Cache: &harness.CacheSpec{
			TargetHitRatio: 0.9,
			SizeBlocks:     1024,
		},
	}

	bs, err := json.Marshal(s)
	require.NoError(t, err)

	var out harness.Scenario
	require.NoError(t, json.Unmarshal(bs, &out))
	assert.Equal(t, s, out, "Scenario must roundtrip losslessly")
}

func TestResult_JSONRoundtripLossless(t *testing.T) {
	r := harness.Result{
		Scenario: harness.Scenario{
			Name:      "r1",
			Backend:   "mst",
			Profile:   "flattened",
			Scale:     100,
			Seed:      1,
			Operation: harness.OpList,
			OpSamples: 5,
		},
		Measurements: []harness.Measurement{
			{LatencyNs: 1000, Allocs: 3, BytesAllocated: 128},
			{LatencyNs: 2000, Allocs: 4, BytesAllocated: 256},
		},
		DurationMs: 42,
		Env: harness.EnvInfo{
			OS:        "darwin",
			Arch:      "arm64",
			CPU:       "Apple M2",
			GoVersion: "go1.22",
			NumCPU:    8,
			MemMB:     16384,
		},
		StartedAt: time.Unix(1700000000, 0).UTC(),
	}

	bs, err := json.Marshal(r)
	require.NoError(t, err)

	var out harness.Result
	require.NoError(t, json.Unmarshal(bs, &out))

	// time.Time round-trips with monotonic stripped; compare via Unix seconds.
	assert.Equal(t, r.StartedAt.Unix(), out.StartedAt.Unix())
	// Zero-out StartedAt on both to compare the rest verbatim.
	out.StartedAt = r.StartedAt
	assert.Equal(t, r, out, "Result must roundtrip losslessly")
}

func TestOperation_MarshalsAsHumanReadableString(t *testing.T) {
	cases := map[harness.Operation]string{
		harness.OpGet:  `"get"`,
		harness.OpList: `"list"`,
		harness.OpPut:  `"put"`,
	}
	for op, want := range cases {
		bs, err := json.Marshal(op)
		require.NoError(t, err)
		assert.Equal(t, want, string(bs), "operation %v must marshal as %s", op, want)
	}
}

func TestOperation_UnmarshalsFromHumanReadableString(t *testing.T) {
	cases := map[string]harness.Operation{
		`"get"`:  harness.OpGet,
		`"list"`: harness.OpList,
		`"put"`:  harness.OpPut,
	}
	for in, want := range cases {
		var got harness.Operation
		require.NoError(t, json.Unmarshal([]byte(in), &got))
		assert.Equal(t, want, got)
	}
}

func TestResult_NilCacheStatsOmittedInJSON(t *testing.T) {
	r := harness.Result{
		Scenario: harness.Scenario{
			Name:      "no-cache",
			Backend:   "pail",
			Profile:   "nested-s3",
			Scale:     10,
			Seed:      1,
			Operation: harness.OpGet,
			OpSamples: 1,
		},
		CacheStats: nil,
	}
	bs, err := json.Marshal(r)
	require.NoError(t, err)
	assert.False(t, strings.Contains(string(bs), "cache_stats"),
		"nil CacheStats must be omitted — saw %s", string(bs))
	assert.False(t, strings.Contains(string(bs), "cacheStats"),
		"nil CacheStats must be omitted — saw %s", string(bs))
}

func TestResult_PopulatedCacheStatsIncludedInJSON(t *testing.T) {
	r := harness.Result{
		Scenario: harness.Scenario{
			Name:      "w-cache",
			Backend:   "pail",
			Profile:   "nested-s3",
			Scale:     10,
			Seed:      1,
			Operation: harness.OpGet,
			OpSamples: 1,
		},
		CacheStats: &harness.CacheStats{Hits: 7, Misses: 3, Evictions: 2},
	}
	bs, err := json.Marshal(r)
	require.NoError(t, err)
	s := string(bs)
	// Any reasonable JSON tag for the field must produce *something* mentioning
	// hits — either explicit field or nested object.
	assert.True(t, strings.Contains(s, "7") && strings.Contains(s, "3"),
		"CacheStats should surface hits/misses in output: %s", s)
}
