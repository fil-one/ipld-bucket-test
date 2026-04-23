// Package cache provides a bounded LRU blockstore wrapper. It sits between
// a backend adapter and the latency-simulating blockstore so hits skip the
// simulated network round-trip, letting the benchmark explore how cache
// size affects observed latency distributions.
package cache

import (
	"container/list"
	"context"
	"sync"

	"github.com/ipfs/go-cid"

	"github.com/storacha/ipld-bucket-test/internal/blockstore"
)

// Config configures an LRU cache.
type Config struct {
	// SizeBlocks is the maximum number of blocks resident in the cache.
	SizeBlocks int
}

// Stats are counters updated for every cache operation.
type Stats struct {
	Hits      uint64
	Misses    uint64
	Evictions uint64
}

// LRU is a bounded LRU blockstore wrapper. It satisfies blockstore.Blockstore.
type LRU struct {
	inner    blockstore.Blockstore
	capacity int

	mu    sync.Mutex
	ll    *list.List
	index map[cid.Cid]*list.Element
	stats Stats
}

type entry struct {
	key  cid.Cid
	data []byte
}

// NewLRU returns a cache wrapping inner with the given capacity.
func NewLRU(inner blockstore.Blockstore, cfg Config) *LRU {
	return &LRU{
		inner:    inner,
		capacity: cfg.SizeBlocks,
		ll:       list.New(),
		index:    make(map[cid.Cid]*list.Element),
	}
}

// Get returns the bytes for k. A hit returns from the cache without touching
// inner. A miss calls inner, inserts the result into the cache (evicting the
// oldest entry if at capacity), and returns the value.
func (l *LRU) Get(ctx context.Context, k cid.Cid) ([]byte, error) {
	l.mu.Lock()
	if elem, ok := l.index[k]; ok {
		l.ll.MoveToFront(elem)
		l.stats.Hits++
		data := elem.Value.(*entry).data
		out := make([]byte, len(data))
		copy(out, data)
		l.mu.Unlock()
		return out, nil
	}
	l.stats.Misses++
	l.mu.Unlock()

	data, err := l.inner.Get(ctx, k)
	if err != nil {
		return nil, err
	}

	l.mu.Lock()
	l.insertLocked(k, data)
	l.mu.Unlock()
	return data, nil
}

// Put writes to inner first (write-through) and then inserts into the cache.
func (l *LRU) Put(ctx context.Context, k cid.Cid, data []byte) error {
	if err := l.inner.Put(ctx, k, data); err != nil {
		return err
	}
	l.mu.Lock()
	l.insertLocked(k, data)
	l.mu.Unlock()
	return nil
}

// Has returns true without touching inner when the key is resident in the cache
// (write-through guarantees the block also exists in inner). On a miss we must
// delegate to inner because inner may hold blocks that were never routed
// through the cache — for example, fixture-loaded blockstores. Negative results
// are therefore never cached. Has does not update the LRU order: a presence
// probe should not promote an entry to most-recently-used on a
// backend-internal workload that mixes Has-then-Get.
func (l *LRU) Has(ctx context.Context, k cid.Cid) (bool, error) {
	l.mu.Lock()
	_, ok := l.index[k]
	l.mu.Unlock()
	if ok {
		return true, nil
	}
	return l.inner.Has(ctx, k)
}

// Stats returns a snapshot of the cache counters.
func (l *LRU) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats
}

func (l *LRU) insertLocked(k cid.Cid, data []byte) {
	stored := make([]byte, len(data))
	copy(stored, data)

	if elem, ok := l.index[k]; ok {
		elem.Value.(*entry).data = stored
		l.ll.MoveToFront(elem)
		return
	}

	elem := l.ll.PushFront(&entry{key: k, data: stored})
	l.index[k] = elem

	if l.capacity > 0 && l.ll.Len() > l.capacity {
		oldest := l.ll.Back()
		if oldest != nil {
			delete(l.index, oldest.Value.(*entry).key)
			l.ll.Remove(oldest)
			l.stats.Evictions++
		}
	}
}
