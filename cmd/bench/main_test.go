package main_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	bench "github.com/storacha/ipld-bucket-test/cmd/bench"
	"github.com/storacha/ipld-bucket-test/internal/harness"
)

const minimalYAML = `
scenarios:
  - name: smoke
    backend: reference
    profile: nested-s3
    scale: 50
    seed: 1
    operation: get
    op_samples: 5
    latency:
      read_base_ms: 0
      read_jitter_ms: 0
      write_base_ms: 0
      write_jitter_ms: 0
      distribution: constant
`

const invalidYAML = `
scenarios:
  - name: "unterminated-string
    backend: reference
`

func TestConfig_ParsesValidYAMLIntoScenarios(t *testing.T) {
	scenarios, err := bench.ParseConfig([]byte(minimalYAML))
	require.NoError(t, err)
	require.Len(t, scenarios, 1)

	s := scenarios[0]
	assert.Equal(t, "smoke", s.Name)
	assert.Equal(t, "reference", s.Backend)
	assert.Equal(t, "nested-s3", s.Profile)
	assert.Equal(t, 50, s.Scale)
	assert.Equal(t, int64(1), s.Seed)
	assert.Equal(t, harness.OpGet, s.Operation)
	assert.Equal(t, 5, s.OpSamples)
}

func TestConfig_RejectsInvalidYAML(t *testing.T) {
	_, err := bench.ParseConfig([]byte(invalidYAML))
	require.Error(t, err, "invalid YAML must surface an error")
}

func TestBenchCLI_SmokeProducesNonEmptyResultsJSON(t *testing.T) {
	// Write the config to a temp file and ask bench.Run (the exported CLI
	// entry point) to execute it. This lets us test the CLI without shelling
	// out to an actual binary — equivalent to os.Args injection.
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	outputPath := filepath.Join(dir, "results.json")
	fixtureDir := filepath.Join(dir, "fixtures")
	require.NoError(t, os.MkdirAll(fixtureDir, 0o755))

	require.NoError(t, os.WriteFile(configPath, []byte(minimalYAML), 0o644))

	err := bench.Run([]string{
		"bench",
		"-config", configPath,
		"-output", outputPath,
		"-fixture-dir", fixtureDir,
	})
	require.NoError(t, err)

	data, err := os.ReadFile(outputPath)
	require.NoError(t, err)
	require.NotEmpty(t, data, "output file must be non-empty")

	var results []harness.Result
	require.NoError(t, json.Unmarshal(data, &results), "output must be a JSON array of Result")
	require.NotEmpty(t, results, "output array must contain at least one result")

	r := results[0]
	assert.Equal(t, "smoke", r.Scenario.Name)
	assert.NotEmpty(t, r.Measurements)
	assert.Greater(t, r.DurationMs, int64(0))
	assert.NotEmpty(t, r.Env.GoVersion)
}

func TestBenchCLI_MissingConfigReturnsError(t *testing.T) {
	err := bench.Run([]string{
		"bench",
		"-config", "/nonexistent/path/nope.yaml",
		"-output", filepath.Join(t.TempDir(), "out.json"),
	})
	require.Error(t, err, "missing config file must surface an error")
}
