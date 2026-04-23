// Package pail adapts github.com/storacha/go-pail onto the harness's Backend
// interface. The adapter is stateless — every call takes a Blockstore, wraps
// it in a block.Fetcher shim, and either reads shards from it or writes new
// shards to it based on what go-pail's API returns.
package pail

import (
	"context"
	"errors"

	"github.com/ipfs/go-cid"
	gopail "github.com/storacha/go-pail"

	"github.com/storacha/ipld-bucket-test/internal/backend"
	"github.com/storacha/ipld-bucket-test/internal/blockstore"
)

// Pail is the Backend implementation over go-pail.
type Pail struct{}

// New returns a Pail-backed Backend.
func New() backend.Backend { return Pail{} }

func (Pail) Name() string { return "pail" }

// Empty creates a new empty root, writes it to bs, and returns its CID.
func (Pail) Empty(ctx context.Context, bs blockstore.Blockstore) (cid.Cid, error) {
	rootView, err := gopail.New()
	if err != nil {
		return cid.Undef, err
	}
	c := linkToCID(rootView.Link())
	if err := bs.Put(ctx, c, rootView.Bytes()); err != nil {
		return cid.Undef, err
	}
	return c, nil
}

// Put inserts or updates key=value rooted at root and writes all produced
// additions to bs. Removals are intentionally not deleted — keeping them in
// the blockstore matches the "content-addressed, keep-old-roots" model the
// benchmark measures and avoids conflating Put cost with deletion cost.
func (Pail) Put(ctx context.Context, bs blockstore.Blockstore, root cid.Cid, key string, value cid.Cid) (cid.Cid, error) {
	f := newFetcher(bs)
	newRootLink, diff, err := gopail.Put(ctx, f, cidToLink(root), key, cidToLink(value))
	if err != nil {
		return cid.Undef, err
	}
	for _, add := range diff.Additions {
		if err := bs.Put(ctx, linkToCID(add.Link()), add.Bytes()); err != nil {
			return cid.Undef, err
		}
	}
	return linkToCID(newRootLink), nil
}

// Get returns the value stored at key, or (cid.Undef, false, nil) for a
// missing key. go-pail distinguishes "not found" via pail.ErrNotFound.
func (Pail) Get(ctx context.Context, bs blockstore.Blockstore, root cid.Cid, key string) (cid.Cid, bool, error) {
	f := newFetcher(bs)
	valueLink, err := gopail.Get(ctx, f, cidToLink(root), key)
	if err != nil {
		if errors.Is(err, gopail.ErrNotFound) {
			return cid.Undef, false, nil
		}
		return cid.Undef, false, err
	}
	return linkToCID(valueLink), true, nil
}

// List uses pail.Entries with WithKeyPrefix + WithKeyGreaterThan cursors. We
// fetch limit+1 entries: if a (limit+1)th entry arrives, there's more, so we
// emit a nextCursor of the last included key.
func (Pail) List(ctx context.Context, bs blockstore.Blockstore, root cid.Cid, prefix string, limit int, cursor []byte) ([]backend.Entry, []byte, error) {
	if limit <= 0 {
		return nil, nil, nil
	}
	f := newFetcher(bs)
	opts := []gopail.EntriesOption{}
	if prefix != "" {
		opts = append(opts, gopail.WithKeyPrefix(prefix))
	}
	if len(cursor) > 0 {
		opts = append(opts, gopail.WithKeyGreaterThan(string(cursor)))
	}

	seq := gopail.Entries(ctx, f, cidToLink(root), opts...)

	entries := make([]backend.Entry, 0, limit)
	var nextCursor []byte
	fetched := 0
	for entry, err := range seq {
		if err != nil {
			return nil, nil, err
		}
		fetched++
		if fetched > limit {
			nextCursor = []byte(entries[len(entries)-1].Key)
			break
		}
		entries = append(entries, backend.Entry{
			Key:   entry.Key,
			Value: linkToCID(entry.Value),
		})
	}
	return entries, nextCursor, nil
}
