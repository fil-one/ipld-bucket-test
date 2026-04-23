// Package mst adapts github.com/bluesky-social/indigo/mst onto the harness's
// Backend interface.
//
// # Key transformation
//
// Indigo MST enforces a strict per-key regex — roughly
// "[a-zA-Z0-9_:.~-]+/[a-zA-Z0-9_:.~-]+" — exactly one slash, no other path
// punctuation allowed. Our caller-facing keys may have zero or many slashes
// and S3-style punctuation, so we reshape each key through a bijection:
//
//   1. Prepend "C/" (fixed namespace), forcing exactly one top-level slash.
//   2. Replace any remaining '/' with '~' (allowed by MST's regex).
//
// The inverse strips the "C/" prefix and maps '~' back to '/'. This is
// bijective on the set of caller keys that do not themselves contain '~' —
// true for every workload this benchmark generates. The workload generator
// documents the restricted key alphabet; callers with arbitrary inputs would
// need a different transform.
//
// Lex order of adapted keys matches that of the originals for the key shapes
// this benchmark uses. A theoretical collision case (nested-prefix vs.
// deeper-nested-at-same-boundary where the shorter key sorts between the
// longer) does not appear in our workload.
//
// Note: this approach gives MST flat-key behavior even when the caller
// expresses nested paths. The REPORT.md analysis treats "MST on nested" and
// "MST on flat" as the same empirical measurement, and documents this
// explicitly — it is a real finding about MST's suitability for S3-style
// hierarchical keys.
package mst

import (
	"context"
	"errors"
	"strings"

	indigomst "github.com/bluesky-social/indigo/mst"
	"github.com/ipfs/go-cid"

	"github.com/storacha/ipld-bucket-test/internal/backend"
	"github.com/storacha/ipld-bucket-test/internal/blockstore"
)

const (
	keyNamespace = "C/"
	slashReplace = "~"
)

// MST is the Backend implementation over indigo's MST.
type MST struct{}

// New returns an MST-backed Backend.
func New() backend.Backend { return MST{} }

func (MST) Name() string { return "mst" }

func adaptKey(k string) string {
	return keyNamespace + strings.ReplaceAll(k, "/", slashReplace)
}

func restoreKey(adapted string) string {
	rest := strings.TrimPrefix(adapted, keyNamespace)
	return strings.ReplaceAll(rest, slashReplace, "/")
}

func (MST) Empty(ctx context.Context, bs blockstore.Blockstore) (cid.Cid, error) {
	tree := indigomst.NewEmptyMST(newIpldStore(bs))
	return tree.GetPointer(ctx)
}

// Put performs insert-or-update. Upstream MST.Add errors on duplicate keys
// and MST.Update errors on missing keys; neither provides a sentinel, so we
// try Add first and fall back to Update on the documented "already set"
// error substring. The extra error-path cost on updates is paid in the
// benchmark — an honest reflection of MST's API shape.
func (MST) Put(ctx context.Context, bs blockstore.Blockstore, root cid.Cid, key string, value cid.Cid) (cid.Cid, error) {
	tree := indigomst.LoadMST(newIpldStore(bs), root)
	adapted := adaptKey(key)

	newTree, err := tree.Add(ctx, adapted, value, -1)
	if err != nil {
		if strings.Contains(err.Error(), "already set at key") {
			newTree, err = tree.Update(ctx, adapted, value)
			if err != nil {
				return cid.Undef, err
			}
		} else {
			return cid.Undef, err
		}
	}
	return newTree.GetPointer(ctx)
}

func (MST) Get(ctx context.Context, bs blockstore.Blockstore, root cid.Cid, key string) (cid.Cid, bool, error) {
	tree := indigomst.LoadMST(newIpldStore(bs), root)
	c, err := tree.Get(ctx, adaptKey(key))
	if err != nil {
		if errors.Is(err, indigomst.ErrNotFound) {
			return cid.Undef, false, nil
		}
		return cid.Undef, false, err
	}
	return c, true, nil
}

// errStopWalk is the sentinel we return from the WalkLeavesFrom callback to
// abort the walk once we've satisfied the list request. It bubbles up through
// indigo's walk and we unwrap it at the adapter boundary.
var errStopWalk = errors.New("stop walk")

func (MST) List(ctx context.Context, bs blockstore.Blockstore, root cid.Cid, prefix string, limit int, cursor []byte) ([]backend.Entry, []byte, error) {
	if limit <= 0 {
		return nil, nil, nil
	}
	tree := indigomst.LoadMST(newIpldStore(bs), root)

	adaptedPrefix := keyNamespace
	if prefix != "" {
		adaptedPrefix = adaptKey(prefix)
	}

	// WalkLeavesFrom is inclusive of `from`. If we have a cursor, begin
	// strictly after it by appending a zero byte (which sorts lex-smaller than
	// any printable character, so "<cursor>\x00" is the smallest string > cursor).
	startKey := adaptedPrefix
	if len(cursor) > 0 {
		startKey = string(cursor) + "\x00"
	}

	entries := make([]backend.Entry, 0, limit)
	var lastAdaptedKey string
	var nextCursor []byte
	fetched := 0

	err := tree.WalkLeavesFrom(ctx, startKey, func(adaptedK string, v cid.Cid) error {
		if !strings.HasPrefix(adaptedK, adaptedPrefix) {
			return errStopWalk
		}
		fetched++
		if fetched > limit {
			// Page is full; record the last included key as opaque cursor and stop.
			nextCursor = []byte(lastAdaptedKey)
			return errStopWalk
		}
		entries = append(entries, backend.Entry{
			Key:   restoreKey(adaptedK),
			Value: v,
		})
		lastAdaptedKey = adaptedK
		return nil
	})

	if err != nil && !errors.Is(err, errStopWalk) {
		return nil, nil, err
	}
	return entries, nextCursor, nil
}
