// Package blockstore defines the lowest-common-denominator block-storage
// interface used throughout the benchmark harness, along with a concurrent-safe
// in-memory implementation. Every backend adapter (pail, mst) ultimately
// reads and writes blocks through this interface, which the harness can wrap
// in latency-simulating and caching layers.
package blockstore

import (
	"context"
	"errors"
	"sync"

	"github.com/ipfs/go-cid"
)

// ErrNotFound is returned by Get when the requested CID is absent.
var ErrNotFound = errors.New("block not found")

// Blockstore is the minimal content-addressed block-storage interface.
type Blockstore interface {
	Get(ctx context.Context, c cid.Cid) ([]byte, error)
	Put(ctx context.Context, c cid.Cid, data []byte) error
	Has(ctx context.Context, c cid.Cid) (bool, error)
}

// InMemory is a concurrent-safe Blockstore backed by a map.
type InMemory struct {
	mu     sync.RWMutex
	blocks map[cid.Cid][]byte
}

// NewInMemory returns an empty in-memory blockstore.
func NewInMemory() *InMemory {
	return &InMemory{blocks: make(map[cid.Cid][]byte)}
}

func (b *InMemory) Get(_ context.Context, c cid.Cid) ([]byte, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	data, ok := b.blocks[c]
	if !ok {
		return nil, ErrNotFound
	}
	out := make([]byte, len(data))
	copy(out, data)
	return out, nil
}

func (b *InMemory) Put(_ context.Context, c cid.Cid, data []byte) error {
	stored := make([]byte, len(data))
	copy(stored, data)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.blocks[c] = stored
	return nil
}

func (b *InMemory) Has(_ context.Context, c cid.Cid) (bool, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	_, ok := b.blocks[c]
	return ok, nil
}

// Len returns the number of blocks currently stored. Useful for cache sizing
// and fixture inspection; not part of the Blockstore interface.
func (b *InMemory) Len() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.blocks)
}

// Snapshot returns a point-in-time copy of all (CID, bytes) pairs stored in b.
// Used by the fixture cache to serialize state to disk. Not part of the
// Blockstore interface; the caller must type-assert to *InMemory.
func (b *InMemory) Snapshot() map[cid.Cid][]byte {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make(map[cid.Cid][]byte, len(b.blocks))
	for k, v := range b.blocks {
		cp := make([]byte, len(v))
		copy(cp, v)
		out[k] = cp
	}
	return out
}
