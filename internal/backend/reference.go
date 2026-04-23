package backend

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/gob"
	"fmt"
	"sort"
	"strings"

	"github.com/ipfs/go-cid"
	"github.com/multiformats/go-multihash"

	"github.com/storacha/ipld-bucket-test/internal/blockstore"
)

// NewReferenceBackend returns a trivial, correctness-first Backend. Every
// mutation serializes the entire map into a single block whose CID becomes the
// new root. This is intentionally a terrible data structure for scale — its
// purpose is to serve as a semantic oracle for the contract suite and for
// sanity-checking the harness itself.
func NewReferenceBackend() Backend {
	return refBackend{}
}

type refBackend struct{}

func (refBackend) Name() string { return "reference" }

type refEntry struct {
	Key   string
	Value []byte // cid.Cid bytes
}
type refState struct {
	Entries []refEntry
}

func (refBackend) Empty(ctx context.Context, bs blockstore.Blockstore) (cid.Cid, error) {
	return writeState(ctx, bs, nil)
}

func (refBackend) Get(ctx context.Context, bs blockstore.Blockstore, root cid.Cid, key string) (cid.Cid, bool, error) {
	m, err := readState(ctx, bs, root)
	if err != nil {
		return cid.Undef, false, err
	}
	v, ok := m[key]
	if !ok {
		return cid.Undef, false, nil
	}
	return v, true, nil
}

func (refBackend) Put(ctx context.Context, bs blockstore.Blockstore, root cid.Cid, key string, value cid.Cid) (cid.Cid, error) {
	m, err := readState(ctx, bs, root)
	if err != nil {
		return cid.Undef, err
	}
	m[key] = value
	return writeState(ctx, bs, m)
}

func (refBackend) List(ctx context.Context, bs blockstore.Blockstore, root cid.Cid, prefix string, limit int, cursor []byte) ([]Entry, []byte, error) {
	if limit < 0 {
		return nil, nil, fmt.Errorf("backend: limit must be non-negative")
	}
	m, err := readState(ctx, bs, root)
	if err != nil {
		return nil, nil, err
	}

	keys := make([]string, 0, len(m))
	for k := range m {
		if prefix == "" || strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	start := 0
	if len(cursor) > 0 {
		cursorStr := string(cursor)
		start = sort.SearchStrings(keys, cursorStr)
		// SearchStrings finds the first index i with keys[i] >= cursorStr.
		// We want strict greater-than, so advance one more if we landed on a match.
		if start < len(keys) && keys[start] == cursorStr {
			start++
		}
	}

	end := start + limit
	if end > len(keys) {
		end = len(keys)
	}

	entries := make([]Entry, end-start)
	for i, k := range keys[start:end] {
		entries[i] = Entry{Key: k, Value: m[k]}
	}

	var nextCursor []byte
	if end < len(keys) {
		nextCursor = []byte(keys[end-1])
	}
	return entries, nextCursor, nil
}

func readState(ctx context.Context, bs blockstore.Blockstore, root cid.Cid) (map[string]cid.Cid, error) {
	data, err := bs.Get(ctx, root)
	if err != nil {
		return nil, err
	}
	var s refState
	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&s); err != nil {
		return nil, fmt.Errorf("backend reference: decode state: %w", err)
	}
	m := make(map[string]cid.Cid, len(s.Entries))
	for _, e := range s.Entries {
		c, err := cid.Cast(e.Value)
		if err != nil {
			return nil, fmt.Errorf("backend reference: cast cid: %w", err)
		}
		m[e.Key] = c
	}
	return m, nil
}

func writeState(ctx context.Context, bs blockstore.Blockstore, m map[string]cid.Cid) (cid.Cid, error) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	s := refState{Entries: make([]refEntry, 0, len(keys))}
	for _, k := range keys {
		s.Entries = append(s.Entries, refEntry{Key: k, Value: m[k].Bytes()})
	}
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(&s); err != nil {
		return cid.Undef, fmt.Errorf("backend reference: encode state: %w", err)
	}
	data := buf.Bytes()
	root := cidOfBytes(data)
	if err := bs.Put(ctx, root, data); err != nil {
		return cid.Undef, err
	}
	return root, nil
}

func cidOfBytes(data []byte) cid.Cid {
	sum := sha256.Sum256(data)
	mh, err := multihash.Encode(sum[:], multihash.SHA2_256)
	if err != nil {
		panic(err)
	}
	return cid.NewCidV1(cid.Raw, mh)
}
