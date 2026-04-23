// Package fixtures caches populated benchmark fixtures (keysets + blockstore
// contents + root CID) to disk so populating a 10M-key Pail or MST once is
// sufficient across many benchmark runs. Fixture directories are scoped by
// (backend, profile, scale, seed) so concurrent variations coexist without
// clobbering each other.
package fixtures

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/ipfs/go-cid"

	"github.com/storacha/ipld-bucket-test/internal/blockstore"
	"github.com/storacha/ipld-bucket-test/internal/workload"
)

// Fixture is an in-memory snapshot of a populated backend — its workload
// definition, the blocks the populated tree produced, and the root CID.
type Fixture struct {
	Keyset     *workload.Keyset
	Blockstore blockstore.Blockstore
	Root       cid.Cid
}

const (
	keysetFile     = "keyset.gob"
	blockstoreFile = "blockstore.gob"
	rootFile       = "root.cid"
)

// Save writes f to a fixture directory scoped by (backend, profile, scale,
// seed) under dir. The directory is created if it doesn't exist. Save
// requires f.Blockstore to be a *blockstore.InMemory because that is the
// only blockstore whose full contents we can serialize.
func Save(dir, backend string, profile workload.KeyProfile, scale int, seed int64, f *Fixture) error {
	if f == nil {
		return errors.New("fixtures: cannot save nil fixture")
	}
	inmem, ok := f.Blockstore.(*blockstore.InMemory)
	if !ok {
		return fmt.Errorf("fixtures: Save requires *blockstore.InMemory, got %T", f.Blockstore)
	}
	fixDir := fixtureDirPath(dir, backend, profile, scale, seed)
	if err := os.MkdirAll(fixDir, 0o755); err != nil {
		return fmt.Errorf("fixtures: mkdir: %w", err)
	}

	// Keyset
	wk := wireKeyset{
		Keys:     f.Keyset.Keys,
		Values:   make([][]byte, len(f.Keyset.Values)),
		PutOrder: f.Keyset.PutOrder,
	}
	for i, v := range f.Keyset.Values {
		wk.Values[i] = v.Bytes()
	}
	if err := writeGob(filepath.Join(fixDir, keysetFile), &wk); err != nil {
		return fmt.Errorf("fixtures: write keyset: %w", err)
	}

	// Blockstore — sorted for deterministic on-disk bytes across runs
	snap := inmem.Snapshot()
	wbs := wireBlockstore{Entries: make([]wireEntry, 0, len(snap))}
	for c, data := range snap {
		wbs.Entries = append(wbs.Entries, wireEntry{CID: c.Bytes(), Data: data})
	}
	sort.Slice(wbs.Entries, func(i, j int) bool {
		return bytes.Compare(wbs.Entries[i].CID, wbs.Entries[j].CID) < 0
	})
	if err := writeGob(filepath.Join(fixDir, blockstoreFile), &wbs); err != nil {
		return fmt.Errorf("fixtures: write blockstore: %w", err)
	}

	// Root
	if err := os.WriteFile(filepath.Join(fixDir, rootFile), f.Root.Bytes(), 0o644); err != nil {
		return fmt.Errorf("fixtures: write root: %w", err)
	}
	return nil
}

// Load reads a fixture previously written by Save. Returns (nil, false, nil)
// when the fixture doesn't exist. Returns (nil, false, err) when files exist
// but can't be parsed (corrupted). Returns (*Fixture, true, nil) on success.
func Load(dir, backend string, profile workload.KeyProfile, scale int, seed int64) (*Fixture, bool, error) {
	fixDir := fixtureDirPath(dir, backend, profile, scale, seed)

	info, err := os.Stat(fixDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("fixtures: stat: %w", err)
	}
	if !info.IsDir() {
		return nil, false, fmt.Errorf("fixtures: %s is not a directory", fixDir)
	}

	var wk wireKeyset
	if err := readGob(filepath.Join(fixDir, keysetFile), &wk); err != nil {
		return nil, false, fmt.Errorf("fixtures: decode keyset: %w", err)
	}
	ks := &workload.Keyset{
		Keys:     wk.Keys,
		Values:   make([]cid.Cid, len(wk.Values)),
		PutOrder: wk.PutOrder,
	}
	for i, raw := range wk.Values {
		c, err := cid.Cast(raw)
		if err != nil {
			return nil, false, fmt.Errorf("fixtures: cast value cid at index %d: %w", i, err)
		}
		ks.Values[i] = c
	}

	var wbs wireBlockstore
	if err := readGob(filepath.Join(fixDir, blockstoreFile), &wbs); err != nil {
		return nil, false, fmt.Errorf("fixtures: decode blockstore: %w", err)
	}
	bs := blockstore.NewInMemory()
	ctx := context.Background()
	for i, e := range wbs.Entries {
		c, err := cid.Cast(e.CID)
		if err != nil {
			return nil, false, fmt.Errorf("fixtures: cast blockstore cid at entry %d: %w", i, err)
		}
		if err := bs.Put(ctx, c, e.Data); err != nil {
			return nil, false, fmt.Errorf("fixtures: put into blockstore: %w", err)
		}
	}

	rootBytes, err := os.ReadFile(filepath.Join(fixDir, rootFile))
	if err != nil {
		return nil, false, fmt.Errorf("fixtures: read root: %w", err)
	}
	root, err := cid.Cast(rootBytes)
	if err != nil {
		return nil, false, fmt.Errorf("fixtures: cast root: %w", err)
	}

	return &Fixture{Keyset: ks, Blockstore: bs, Root: root}, true, nil
}

func fixtureDirPath(dir, backend string, profile workload.KeyProfile, scale int, seed int64) string {
	return filepath.Join(dir, fmt.Sprintf("%s-%s-%d-%d", backend, profile.String(), scale, seed))
}

// wire types use []byte for CIDs because cid.Cid has an unexported field that
// gob cannot encode directly.

type wireKeyset struct {
	Keys     []string
	Values   [][]byte
	PutOrder []int
}

type wireBlockstore struct {
	Entries []wireEntry
}

type wireEntry struct {
	CID  []byte
	Data []byte
}

func writeGob(path string, v any) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := gob.NewEncoder(f).Encode(v); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func readGob(path string, v any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return gob.NewDecoder(f).Decode(v)
}
