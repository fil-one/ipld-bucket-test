// Package harness drives the benchmark matrix: turning declarative Scenarios
// into Result records by running the configured operation against a backend
// wrapped with optional latency and cache layers, against a cached fixture.
package harness

import (
	"encoding/json"
	"fmt"
)

// Scenario declares one cell of the benchmark matrix.
type Scenario struct {
	Name      string      `json:"name"`
	Backend   string      `json:"backend"`
	Profile   string      `json:"profile"`
	Scale     int         `json:"scale"`
	Seed      int64       `json:"seed"`
	Operation Operation   `json:"operation"`
	OpSamples int         `json:"op_samples"`
	Latency   LatencySpec `json:"latency"`
	Cache     *CacheSpec  `json:"cache,omitempty"`
	// FixtureDir is the directory used to cache populated backends on disk.
	// Empty means "do not persist" — populate fresh each run.
	FixtureDir string `json:"fixture_dir,omitempty"`
	// ListLimit is the page size for OpList measurements. Zero defaults to
	// 1000 (the S3 LIST default) at runtime.
	ListLimit int `json:"list_limit,omitempty"`
	// WarmupSamples run the configured operation and discard measurements, so
	// caches have a chance to populate and lazy hydration is paid outside the
	// measurement phase. Zero leaves warm-up to the runner's default heuristic
	// (no warm-up when no cache; min(2*SizeBlocks, OpSamples/10) when cache is
	// configured).
	WarmupSamples int `json:"warmup_samples,omitempty"`
}

// LatencySpec configures the latency-wrapping blockstore. Durations are given
// in milliseconds (fractional allowed) so YAML and JSON configs are editable
// without go-duration syntax.
type LatencySpec struct {
	ReadBaseMs    float64 `json:"read_base_ms"`
	ReadJitterMs  float64 `json:"read_jitter_ms"`
	WriteBaseMs   float64 `json:"write_base_ms"`
	WriteJitterMs float64 `json:"write_jitter_ms"`
	// Distribution names the jitter distribution: "constant", "uniform", "normal".
	Distribution string `json:"distribution"`
}

// CacheSpec configures the LRU cache wrapper. If absent from a Scenario, no
// cache is applied.
type CacheSpec struct {
	// TargetHitRatio is the hit ratio the cache sizing aims for. The harness
	// reports the observed ratio alongside.
	TargetHitRatio float64 `json:"target_hit_ratio"`
	// SizeBlocks is the bounded LRU capacity.
	SizeBlocks int `json:"size_blocks"`
}

// Operation is the benchmarked operation kind.
type Operation int

const (
	OpGet Operation = iota
	OpList
	OpPut
)

func (o Operation) String() string {
	switch o {
	case OpGet:
		return "get"
	case OpList:
		return "list"
	case OpPut:
		return "put"
	default:
		return fmt.Sprintf("op(%d)", int(o))
	}
}

// MarshalJSON emits the operation as a human-readable string.
func (o Operation) MarshalJSON() ([]byte, error) {
	switch o {
	case OpGet, OpList, OpPut:
		return json.Marshal(o.String())
	default:
		return nil, fmt.Errorf("harness: unknown Operation value %d", int(o))
	}
}

// UnmarshalJSON accepts the string forms produced by MarshalJSON.
func (o *Operation) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return fmt.Errorf("harness: Operation must be a JSON string: %w", err)
	}
	switch s {
	case "get":
		*o = OpGet
	case "list":
		*o = OpList
	case "put":
		*o = OpPut
	default:
		return fmt.Errorf("harness: unknown Operation %q", s)
	}
	return nil
}
