package latency

import (
	"context"
	"math/rand"
	"sync"
	"time"

	"github.com/ipfs/go-cid"

	"github.com/storacha/ipld-bucket-test/internal/blockstore"
)

// Delay describes the latency imposed on one side of a blockstore operation:
// a fixed Base plus an additional Jitter-distributed amount.
type Delay struct {
	Base   time.Duration
	Jitter Jitter
}

func (d Delay) sample(rng *rand.Rand) time.Duration {
	var j time.Duration
	if d.Jitter != nil {
		j = d.Jitter.Sample(rng)
	}
	return d.Base + j
}

// Config configures a latency-wrapping Blockstore.
type Config struct {
	// Read applies to Get and Has.
	Read Delay
	// Write applies to Put.
	Write Delay
	// Seed seeds the jitter RNGs. Read and Write draw from independent
	// deterministic streams derived from Seed so a reader-only workload
	// produces the same sequence regardless of Write configuration.
	Seed int64
}

// Blockstore wraps a blockstore.Blockstore and imposes a Config-driven delay on
// every operation to simulate network round-trip cost.
type Blockstore struct {
	inner blockstore.Blockstore
	cfg   Config

	readMu   sync.Mutex
	readRng  *rand.Rand
	writeMu  sync.Mutex
	writeRng *rand.Rand
}

// New constructs a latency-wrapping Blockstore around inner.
func New(inner blockstore.Blockstore, cfg Config) *Blockstore {
	return &Blockstore{
		inner: inner,
		cfg:   cfg,
		// Seed the two streams from the same Seed but with a stream offset so
		// Read jitter is independent of Write jitter. A fixed XOR keeps the
		// derivation deterministic.
		readRng:  rand.New(rand.NewSource(cfg.Seed)),
		writeRng: rand.New(rand.NewSource(cfg.Seed ^ 0x5F375A86)),
	}
}

func (b *Blockstore) sampleRead() time.Duration {
	b.readMu.Lock()
	defer b.readMu.Unlock()
	return b.cfg.Read.sample(b.readRng)
}

func (b *Blockstore) sampleWrite() time.Duration {
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	return b.cfg.Write.sample(b.writeRng)
}

// Get applies Read latency (even when inner returns an error — the round-trip
// cost is paid regardless of whether the block is found).
func (b *Blockstore) Get(ctx context.Context, c cid.Cid) ([]byte, error) {
	time.Sleep(b.sampleRead())
	return b.inner.Get(ctx, c)
}

// Put applies Write latency.
func (b *Blockstore) Put(ctx context.Context, c cid.Cid, data []byte) error {
	time.Sleep(b.sampleWrite())
	return b.inner.Put(ctx, c, data)
}

// Has applies Read latency — it is a read-side operation.
func (b *Blockstore) Has(ctx context.Context, c cid.Cid) (bool, error) {
	time.Sleep(b.sampleRead())
	return b.inner.Has(ctx, c)
}
