// Command structstats reports structural metrics on a populated fixture:
// total block count, block-size distribution, and observed Get-depth
// (number of blockstore.Get calls per backend.Get on a sampled key). Runs
// against an existing fixture directory — no latency wrapping, no cache.
// Diagnostic tool for T9 REPORT.md; not part of the benchmark matrix.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"sort"
	"sync/atomic"

	"github.com/ipfs/go-cid"

	backendpkg "github.com/storacha/ipld-bucket-test/internal/backend"
	mstbackend "github.com/storacha/ipld-bucket-test/internal/backends/mst"
	pailbackend "github.com/storacha/ipld-bucket-test/internal/backends/pail"
	"github.com/storacha/ipld-bucket-test/internal/blockstore"
	"github.com/storacha/ipld-bucket-test/internal/fixtures"
	"github.com/storacha/ipld-bucket-test/internal/workload"
)

type countingBlockstore struct {
	inner blockstore.Blockstore
	gets  atomic.Int64
}

func (c *countingBlockstore) Get(ctx context.Context, cid cid.Cid) ([]byte, error) {
	c.gets.Add(1)
	return c.inner.Get(ctx, cid)
}

func (c *countingBlockstore) Put(ctx context.Context, cid cid.Cid, data []byte) error {
	return c.inner.Put(ctx, cid, data)
}

func (c *countingBlockstore) Has(ctx context.Context, cid cid.Cid) (bool, error) {
	return c.inner.Has(ctx, cid)
}

type result struct {
	Backend            string  `json:"backend"`
	Profile            string  `json:"profile"`
	Scale              int     `json:"scale"`
	Seed               int64   `json:"seed"`
	TotalBlocks        int     `json:"total_blocks"`
	TotalBlockBytes    int     `json:"total_block_bytes"`
	BlockSizeP50       int     `json:"block_size_p50"`
	BlockSizeP95       int     `json:"block_size_p95"`
	BlockSizeP99       int     `json:"block_size_p99"`
	BlockSizeMax       int     `json:"block_size_max"`
	GetSamples         int     `json:"get_samples"`
	GetDepthP50        float64 `json:"get_depth_p50"`
	GetDepthP95        float64 `json:"get_depth_p95"`
	GetDepthP99        float64 `json:"get_depth_p99"`
	GetDepthMax        int     `json:"get_depth_max"`
	GetDepthMean       float64 `json:"get_depth_mean"`
	ListSamples        int     `json:"list_samples"`
	ListBlocksFetchedP50 float64 `json:"list_blocks_p50"`
	ListBlocksFetchedP95 float64 `json:"list_blocks_p95"`
	ListBlocksFetchedP99 float64 `json:"list_blocks_p99"`
	ListBlocksFetchedMean float64 `json:"list_blocks_mean"`
	ListLimit          int     `json:"list_limit"`
}

func main() {
	fixDir := flag.String("fixture-dir", "fixtures/medium", "fixture root dir")
	backendName := flag.String("backend", "pail", "backend (pail|mst)")
	profileName := flag.String("profile", "nested-s3", "profile (nested-s3|flattened)")
	scale := flag.Int("scale", 1000000, "scale")
	seed := flag.Int64("seed", 42, "seed")
	getSamples := flag.Int("get-samples", 1000, "# Get samples")
	listSamples := flag.Int("list-samples", 100, "# List samples")
	listLimit := flag.Int("list-limit", 1000, "List page size")
	flag.Parse()

	var profile workload.KeyProfile
	switch *profileName {
	case "nested-s3":
		profile = workload.ProfileNestedS3
	case "flattened":
		profile = workload.ProfileFlattened
	default:
		fmt.Fprintf(os.Stderr, "unknown profile %q\n", *profileName)
		os.Exit(1)
	}

	var b backendpkg.Backend
	switch *backendName {
	case "pail":
		b = pailbackend.New()
	case "mst":
		b = mstbackend.New()
	default:
		fmt.Fprintf(os.Stderr, "unknown backend %q\n", *backendName)
		os.Exit(1)
	}

	fmt.Fprintf(os.Stderr, "loading fixture %s-%s-%d-%d ...\n", *backendName, profile.String(), *scale, *seed)
	fix, present, err := fixtures.Load(*fixDir, *backendName, profile, *scale, *seed)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load: %v\n", err)
		os.Exit(1)
	}
	if !present {
		fmt.Fprintf(os.Stderr, "fixture not found\n")
		os.Exit(1)
	}

	inmem := fix.Blockstore.(*blockstore.InMemory)
	snap := inmem.Snapshot()
	sizes := make([]int, 0, len(snap))
	total := 0
	for _, data := range snap {
		sizes = append(sizes, len(data))
		total += len(data)
	}
	sort.Ints(sizes)

	r := result{
		Backend:     *backendName,
		Profile:     profile.String(),
		Scale:       *scale,
		Seed:        *seed,
		TotalBlocks: len(sizes),
		TotalBlockBytes: total,
		BlockSizeP50: sizes[len(sizes)*50/100],
		BlockSizeP95: sizes[len(sizes)*95/100],
		BlockSizeP99: sizes[len(sizes)*99/100],
		BlockSizeMax: sizes[len(sizes)-1],
		ListLimit:    *listLimit,
	}

	// Sample Get depths
	fmt.Fprintf(os.Stderr, "sampling %d Get calls...\n", *getSamples)
	rng := rand.New(rand.NewSource(*seed ^ 0xdeadbeef))
	depths := make([]int, 0, *getSamples)
	ctx := context.Background()
	counter := &countingBlockstore{inner: fix.Blockstore}
	for i := 0; i < *getSamples; i++ {
		idx := rng.Intn(len(fix.Keyset.Keys))
		key := fix.Keyset.Keys[idx]
		counter.gets.Store(0)
		_, _, err := b.Get(ctx, counter, fix.Root, key)
		if err != nil {
			fmt.Fprintf(os.Stderr, "get failed at i=%d key=%q: %v\n", i, key, err)
			os.Exit(1)
		}
		depths = append(depths, int(counter.gets.Load()))
	}
	sort.Ints(depths)
	sum := 0
	for _, d := range depths {
		sum += d
	}
	r.GetSamples = len(depths)
	r.GetDepthP50 = float64(depths[len(depths)*50/100])
	r.GetDepthP95 = float64(depths[len(depths)*95/100])
	r.GetDepthP99 = float64(depths[len(depths)*99/100])
	r.GetDepthMax = depths[len(depths)-1]
	r.GetDepthMean = float64(sum) / float64(len(depths))

	// Sample List blocks-fetched
	fmt.Fprintf(os.Stderr, "sampling %d List calls...\n", *listSamples)
	listDepths := make([]int, 0, *listSamples)
	for i := 0; i < *listSamples; i++ {
		counter.gets.Store(0)
		_, _, err := b.List(ctx, counter, fix.Root, "", *listLimit, nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "list failed at i=%d: %v\n", i, err)
			os.Exit(1)
		}
		listDepths = append(listDepths, int(counter.gets.Load()))
	}
	sort.Ints(listDepths)
	listSum := 0
	for _, d := range listDepths {
		listSum += d
	}
	r.ListSamples = len(listDepths)
	r.ListBlocksFetchedP50 = float64(listDepths[len(listDepths)*50/100])
	r.ListBlocksFetchedP95 = float64(listDepths[len(listDepths)*95/100])
	r.ListBlocksFetchedP99 = float64(listDepths[len(listDepths)*99/100])
	r.ListBlocksFetchedMean = float64(listSum) / float64(len(listDepths))

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(r)
}
