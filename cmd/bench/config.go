package main

import (
	"fmt"

	"gopkg.in/yaml.v3"

	"github.com/storacha/ipld-bucket-test/internal/harness"
)

// configFile mirrors the top-level shape of the YAML input. Field names and
// layering match harness types but live in this package because we don't want
// harness to depend on yaml.v3.
type configFile struct {
	Scenarios []scenarioRaw `yaml:"scenarios"`
}

type scenarioRaw struct {
	Name       string     `yaml:"name"`
	Backend    string     `yaml:"backend"`
	Profile    string     `yaml:"profile"`
	Scale      int        `yaml:"scale"`
	Seed       int64      `yaml:"seed"`
	Operation  string     `yaml:"operation"`
	OpSamples  int        `yaml:"op_samples"`
	Latency    latencyRaw `yaml:"latency"`
	Cache      *cacheRaw  `yaml:"cache,omitempty"`
	FixtureDir string     `yaml:"fixture_dir,omitempty"`
	ListLimit  int        `yaml:"list_limit,omitempty"`
}

type latencyRaw struct {
	ReadBaseMs    float64 `yaml:"read_base_ms"`
	ReadJitterMs  float64 `yaml:"read_jitter_ms"`
	WriteBaseMs   float64 `yaml:"write_base_ms"`
	WriteJitterMs float64 `yaml:"write_jitter_ms"`
	Distribution  string  `yaml:"distribution"`
}

type cacheRaw struct {
	TargetHitRatio float64 `yaml:"target_hit_ratio"`
	SizeBlocks     int     `yaml:"size_blocks"`
}

// ParseConfig parses YAML config bytes into a slice of harness.Scenario.
func ParseConfig(data []byte) ([]harness.Scenario, error) {
	var cf configFile
	if err := yaml.Unmarshal(data, &cf); err != nil {
		return nil, fmt.Errorf("bench: parse YAML: %w", err)
	}

	scenarios := make([]harness.Scenario, 0, len(cf.Scenarios))
	for i, r := range cf.Scenarios {
		op, err := parseOperation(r.Operation)
		if err != nil {
			return nil, fmt.Errorf("bench: scenario[%d] %q: %w", i, r.Name, err)
		}
		s := harness.Scenario{
			Name:      r.Name,
			Backend:   r.Backend,
			Profile:   r.Profile,
			Scale:     r.Scale,
			Seed:      r.Seed,
			Operation: op,
			OpSamples: r.OpSamples,
			Latency: harness.LatencySpec{
				ReadBaseMs:    r.Latency.ReadBaseMs,
				ReadJitterMs:  r.Latency.ReadJitterMs,
				WriteBaseMs:   r.Latency.WriteBaseMs,
				WriteJitterMs: r.Latency.WriteJitterMs,
				Distribution:  r.Latency.Distribution,
			},
			FixtureDir: r.FixtureDir,
			ListLimit:  r.ListLimit,
		}
		if r.Cache != nil {
			s.Cache = &harness.CacheSpec{
				TargetHitRatio: r.Cache.TargetHitRatio,
				SizeBlocks:     r.Cache.SizeBlocks,
			}
		}
		scenarios = append(scenarios, s)
	}
	return scenarios, nil
}

func parseOperation(s string) (harness.Operation, error) {
	switch s {
	case "get":
		return harness.OpGet, nil
	case "list":
		return harness.OpList, nil
	case "put":
		return harness.OpPut, nil
	default:
		return 0, fmt.Errorf("unknown operation %q (expected: get|list|put)", s)
	}
}
