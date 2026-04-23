package harness

import "time"

// Result is the output of running a single Scenario. Emitted as JSON for
// downstream aggregation into REPORT.md.
type Result struct {
	Scenario     Scenario      `json:"scenario"`
	Measurements []Measurement `json:"measurements"`
	DurationMs   int64         `json:"duration_ms"`
	Env          EnvInfo       `json:"env"`
	StartedAt    time.Time     `json:"started_at"`
	// CacheStats is populated only when the scenario configured a cache.
	CacheStats *CacheStats `json:"cache_stats,omitempty"`
}

// Measurement is one per-op sample produced during the measurement phase.
type Measurement struct {
	LatencyNs      int64 `json:"latency_ns"`
	Allocs         int64 `json:"allocs"`
	BytesAllocated int64 `json:"bytes_allocated"`
	// EntriesReturned is populated only for list operations.
	EntriesReturned int `json:"entries_returned,omitempty"`
}

// EnvInfo captures the runtime environment so re-runs on different hardware
// are comparable in the report.
type EnvInfo struct {
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	CPU       string `json:"cpu"`
	GoVersion string `json:"go_version"`
	NumCPU    int    `json:"num_cpu"`
	MemMB     int    `json:"mem_mb"`
}

// CacheStats are the observed cache counters for this scenario. Reported
// alongside the Scenario's target-hit-ratio so the report can call out
// divergence between intent and reality.
type CacheStats struct {
	Hits      uint64 `json:"hits"`
	Misses    uint64 `json:"misses"`
	Evictions uint64 `json:"evictions"`
}
