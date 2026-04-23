// Package backend defines the common interface implemented by every catalog
// backend (go-pail, MST, and any future alternatives). It also hosts the
// shared test-suite runner and a reference in-memory implementation used as
// an oracle for validating both the runner and new adapters.
//
// Backends are stateless — the caller hands a blockstore.Blockstore to every
// operation. The harness exploits this to swap latency-wrapped and cached
// blockstores per benchmark cell without reconstructing the backend.
package backend

import (
	"context"

	"github.com/ipfs/go-cid"

	"github.com/storacha/ipld-bucket-test/internal/blockstore"
)

// Backend is the catalog-style KV interface our benchmark drives.
type Backend interface {
	// Name returns a short human-readable label (e.g. "pail", "mst").
	// Used by the harness for scenario tagging and reports.
	Name() string

	// Empty returns the root CID of an empty backend. Implementations MUST write
	// any empty-state blocks to bs so subsequent operations against this root
	// can resolve them.
	Empty(ctx context.Context, bs blockstore.Blockstore) (cid.Cid, error)

	// Put inserts or updates a key-value mapping rooted at root, returning the
	// new root CID. Implementations are responsible for writing any new blocks
	// to bs; callers must not need to post-process a diff.
	Put(ctx context.Context, bs blockstore.Blockstore, root cid.Cid, key string, value cid.Cid) (cid.Cid, error)

	// Get returns the value CID for key. A missing key returns
	// (cid.Undef, false, nil) — "not found" is not an error.
	Get(ctx context.Context, bs blockstore.Blockstore, root cid.Cid, key string) (cid.Cid, bool, error)

	// List enumerates entries whose keys begin with prefix, in lex order,
	// starting from after cursor (nil cursor starts from the beginning). At
	// most limit entries are returned; if there may be more, a non-empty
	// nextCursor is returned that, passed back as cursor, yields the next
	// page. Cursor bytes are backend-opaque — callers must treat them as
	// opaque tokens.
	List(ctx context.Context, bs blockstore.Blockstore, root cid.Cid, prefix string, limit int, cursor []byte) (entries []Entry, nextCursor []byte, err error)
}

// Entry is a single key-value pair returned by List.
type Entry struct {
	Key   string
	Value cid.Cid
}
