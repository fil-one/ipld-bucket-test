package harness

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	backendpkg "github.com/storacha/ipld-bucket-test/internal/backend"
	mstbackend "github.com/storacha/ipld-bucket-test/internal/backends/mst"
	pailbackend "github.com/storacha/ipld-bucket-test/internal/backends/pail"
	"github.com/storacha/ipld-bucket-test/internal/blockstore"
	"github.com/storacha/ipld-bucket-test/internal/cache"
	"github.com/storacha/ipld-bucket-test/internal/fixtures"
	"github.com/storacha/ipld-bucket-test/internal/latency"
	"github.com/storacha/ipld-bucket-test/internal/workload"
)

// Harness runs Scenario cells end-to-end: load-or-populate fixture, wrap the
// blockstore with latency and cache layers, exercise the configured operation
// for OpSamples samples, and emit a Result.
type Harness struct {
	backends map[string]backendpkg.Backend
}

// New returns a Harness with the reference, Pail, and MST backends registered.
func New() *Harness {
	h := &Harness{backends: make(map[string]backendpkg.Backend)}
	h.Register(backendpkg.NewReferenceBackend())
	h.Register(pailbackend.New())
	h.Register(mstbackend.New())
	return h
}

// Register adds a backend to the harness's registry, keyed by b.Name().
func (h *Harness) Register(b backendpkg.Backend) {
	h.backends[b.Name()] = b
}

// Run executes a single Scenario and returns its Result.
func (h *Harness) Run(ctx context.Context, s Scenario) (*Result, error) {
	startedAt := time.Now()

	b, ok := h.backends[s.Backend]
	if !ok {
		return nil, fmt.Errorf("harness: unknown backend %q", s.Backend)
	}

	profile, err := parseProfile(s.Profile)
	if err != nil {
		return nil, err
	}

	fix, err := h.getFixture(ctx, b, profile, s.Scale, s.Seed, s.FixtureDir)
	if err != nil {
		return nil, err
	}

	// Wrap blockstore: base -> latency -> (optional) cache. Cache is outermost
	// so cache hits bypass the latency layer.
	var bs blockstore.Blockstore = fix.Blockstore
	bs = latency.New(bs, buildLatencyConfig(s.Latency, s.Seed))

	var lru *cache.LRU
	if s.Cache != nil {
		lru = cache.NewLRU(bs, cache.Config{SizeBlocks: s.Cache.SizeBlocks})
		bs = lru
	}

	measurements, err := h.measureOperations(ctx, b, bs, fix, s, profile)
	if err != nil {
		return nil, err
	}

	res := &Result{
		Scenario:     s,
		Measurements: measurements,
		DurationMs:   time.Since(startedAt).Milliseconds(),
		Env:          currentEnv(),
		StartedAt:    startedAt.UTC(),
	}
	if lru != nil {
		st := lru.Stats()
		res.CacheStats = &CacheStats{
			Hits:      st.Hits,
			Misses:    st.Misses,
			Evictions: st.Evictions,
		}
	}
	return res, nil
}

func parseProfile(s string) (workload.KeyProfile, error) {
	switch s {
	case "nested", "nested-s3":
		return workload.ProfileNestedS3, nil
	case "flattened", "flat":
		return workload.ProfileFlattened, nil
	default:
		return 0, fmt.Errorf("harness: unknown profile %q", s)
	}
}

func buildLatencyConfig(ls LatencySpec, seed int64) latency.Config {
	msToDur := func(ms float64) time.Duration {
		return time.Duration(ms * float64(time.Millisecond))
	}
	return latency.Config{
		Read: latency.Delay{
			Base:   msToDur(ls.ReadBaseMs),
			Jitter: buildJitter(ls.Distribution, msToDur(ls.ReadJitterMs)),
		},
		Write: latency.Delay{
			Base:   msToDur(ls.WriteBaseMs),
			Jitter: buildJitter(ls.Distribution, msToDur(ls.WriteJitterMs)),
		},
		Seed: seed,
	}
}

func buildJitter(distribution string, amount time.Duration) latency.Jitter {
	if amount <= 0 {
		return latency.ConstantJitter(0)
	}
	switch distribution {
	case "uniform":
		return latency.UniformJitter(0, amount)
	case "normal":
		return latency.NormalJitter(amount/2, amount/4)
	case "constant", "":
		return latency.ConstantJitter(amount)
	default:
		return latency.ConstantJitter(amount)
	}
}

func (h *Harness) getFixture(ctx context.Context, b backendpkg.Backend, profile workload.KeyProfile, scale int, seed int64, fixtureDir string) (*fixtures.Fixture, error) {
	if fixtureDir != "" {
		fix, present, err := fixtures.Load(fixtureDir, b.Name(), profile, scale, seed)
		if err != nil {
			return nil, fmt.Errorf("harness: load fixture: %w", err)
		}
		if present {
			return fix, nil
		}
	}
	fix, err := h.populate(ctx, b, profile, scale, seed)
	if err != nil {
		return nil, err
	}
	if fixtureDir != "" {
		if err := fixtures.Save(fixtureDir, b.Name(), profile, scale, seed, fix); err != nil {
			return nil, fmt.Errorf("harness: save fixture: %w", err)
		}
	}
	return fix, nil
}

func (h *Harness) populate(ctx context.Context, b backendpkg.Backend, profile workload.KeyProfile, scale int, seed int64) (*fixtures.Fixture, error) {
	ks, err := workload.Generate(workload.Params{Scale: scale, Profile: profile, Seed: seed})
	if err != nil {
		return nil, err
	}

	bs := blockstore.NewInMemory()
	root, err := b.Empty(ctx, bs)
	if err != nil {
		return nil, err
	}

	// Populate in the seeded PutOrder to match how real workloads arrive.
	for _, idx := range ks.PutOrder {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		newRoot, err := b.Put(ctx, bs, root, ks.Keys[idx], ks.Values[idx])
		if err != nil {
			return nil, fmt.Errorf("harness: populate Put: %w", err)
		}
		root = newRoot
	}
	return &fixtures.Fixture{Keyset: ks, Blockstore: bs, Root: root}, nil
}

func (h *Harness) measureOperations(ctx context.Context, b backendpkg.Backend, bs blockstore.Blockstore, fix *fixtures.Fixture, s Scenario, profile workload.KeyProfile) ([]Measurement, error) {
	// Sampling RNG is derived from Seed but different from the workload-gen
	// stream so repeated runs with the same seed don't keep hitting the same
	// keys in the same order.
	rng := rand.New(rand.NewSource(s.Seed ^ 0x5eed_5a7_1e))
	measurements := make([]Measurement, 0, s.OpSamples)
	root := fix.Root

	listLimit := s.ListLimit
	if listLimit <= 0 {
		listLimit = 1000
	}

	warmup := resolveWarmup(s)
	total := warmup + s.OpSamples

	for i := 0; i < total; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		var m Measurement
		var opErr error
		switch s.Operation {
		case OpGet:
			key := fix.Keyset.Keys[rng.Intn(len(fix.Keyset.Keys))]
			m, opErr = measureFn(func() error {
				_, _, err := b.Get(ctx, bs, root, key)
				return err
			})
		case OpList:
			m, opErr = measureFnWithCount(func() (int, error) {
				entries, _, err := b.List(ctx, bs, root, "", listLimit, nil)
				return len(entries), err
			})
		case OpPut:
			// PUT chain: synthesize a fresh key each sample that lives inside
			// the workload's key-space shape (far-future date, high fileNum) so
			// the insert exercises the same shard/tree structure the populated
			// keys created. Root drifts across samples — steady-state write
			// semantics; note the methodology caveat in REPORT.md that later
			// samples measure against a slightly-larger tree than earlier ones.
			key := workload.SyntheticPutKey(profile, i)
			val := fix.Keyset.Values[rng.Intn(len(fix.Keyset.Values))]
			var newRoot = root
			m, opErr = measureFn(func() error {
				nr, err := b.Put(ctx, bs, root, key, val)
				newRoot = nr
				return err
			})
			if opErr == nil {
				root = newRoot
			}
		default:
			return nil, fmt.Errorf("harness: unknown operation %v", s.Operation)
		}
		if opErr != nil {
			return nil, fmt.Errorf("harness: sample %d: %w", i, opErr)
		}
		if i >= warmup {
			measurements = append(measurements, m)
		}
	}
	return measurements, nil
}

// resolveWarmup returns the effective warmup count for a scenario. Explicit
// WarmupSamples wins; otherwise we auto-tune: no warmup when there's no cache
// (each sample is independent), min(2*SizeBlocks, OpSamples/10) when a cache
// is configured (gives the LRU enough writes to reach a steady working set
// before we start measuring hit-ratio-dependent latency).
func resolveWarmup(s Scenario) int {
	if s.WarmupSamples > 0 {
		return s.WarmupSamples
	}
	if s.Cache == nil {
		return 0
	}
	w := 2 * s.Cache.SizeBlocks
	cap := s.OpSamples / 10
	if cap > 0 && w > cap {
		w = cap
	}
	if w < 0 {
		w = 0
	}
	return w
}

// measureFn runs fn and records wall-clock latency + alloc delta.
// runtime.ReadMemStats is a stop-the-world operation and adds ~0.5ms of
// overhead per call — significant for sub-millisecond ops. We accept this
// for a first-pass investigation; T9 can profile and refine if needed.
func measureFn(fn func() error) (Measurement, error) {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	err := fn()
	latencyNs := time.Since(start).Nanoseconds()
	runtime.ReadMemStats(&after)
	return Measurement{
		LatencyNs:      latencyNs,
		Allocs:         int64(after.Mallocs - before.Mallocs),
		BytesAllocated: int64(after.TotalAlloc - before.TotalAlloc),
	}, err
}

func measureFnWithCount(fn func() (int, error)) (Measurement, error) {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	count, err := fn()
	latencyNs := time.Since(start).Nanoseconds()
	runtime.ReadMemStats(&after)
	return Measurement{
		LatencyNs:       latencyNs,
		Allocs:          int64(after.Mallocs - before.Mallocs),
		BytesAllocated:  int64(after.TotalAlloc - before.TotalAlloc),
		EntriesReturned: count,
	}, err
}

func currentEnv() EnvInfo {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return EnvInfo{
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		GoVersion: runtime.Version(),
		NumCPU:    runtime.NumCPU(),
		MemMB:     int(ms.Sys / 1024 / 1024),
		CPU:       detectCPU(),
	}
}

// detectCPU probes the CPU model string per-OS. Returns "" on any failure —
// callers treat missing CPU info as a reporting gap, not an error.
func detectCPU() string {
	switch runtime.GOOS {
	case "darwin":
		out, err := exec.Command("sysctl", "-n", "machdep.cpu.brand_string").Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	case "linux":
		data, err := os.ReadFile("/proc/cpuinfo")
		if err != nil {
			return ""
		}
		for _, line := range strings.Split(string(data), "\n") {
			after, ok := strings.CutPrefix(line, "model name")
			if !ok {
				continue
			}
			if i := strings.IndexByte(after, ':'); i >= 0 {
				return strings.TrimSpace(after[i+1:])
			}
		}
	}
	return ""
}
