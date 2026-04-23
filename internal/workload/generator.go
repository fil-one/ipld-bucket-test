// Package workload generates deterministic, seeded key/value sets mimicking
// S3-style object catalog workloads. A single Seed fully determines the Keys,
// Values, and PutOrder produced by Generate — the same seed under different
// profiles (nested vs flattened) produces parallel keysets whose Values align
// index-for-index so cross-profile benchmark runs are directly comparable.
package workload

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math/rand"
	"sort"
	"time"

	"github.com/ipfs/go-cid"
	"github.com/multiformats/go-multihash"
)

// Params parameterizes a single workload generation.
type Params struct {
	Scale   int
	Profile KeyProfile
	Seed    int64

	// Buckets is the number of distinct top-level bucket prefixes. Zero
	// defaults to 4.
	Buckets int
	// DateRange is the range of distinct days over which the generator spreads
	// generated entries. Zero defaults to 730 (two years).
	DateRange int
}

// Keyset is a deterministic workload output.
type Keyset struct {
	// Keys are lex-sorted.
	Keys []string
	// Values are content-addressed CIDs of deterministic payloads. Values[i]
	// corresponds to Keys[i]. Values depend only on (Seed, logical-index) —
	// not on Profile — so same-seed/same-scale runs across profiles produce
	// identical Values slices.
	Values []cid.Cid
	// PutOrder is a random permutation of [0, Scale) derived from Seed. It is
	// independent of Profile so cross-profile comparisons can exercise the same
	// insert-order. Indices are into Keys/Values after the lex sort.
	PutOrder []int
}

// Generate produces a Keyset for the given params.
func Generate(p Params) (*Keyset, error) {
	p = withDefaults(p)
	if p.Scale < 0 {
		return nil, fmt.Errorf("workload: scale must be non-negative (got %d)", p.Scale)
	}

	type entry struct {
		key string
		val cid.Cid
	}
	entries := make([]entry, p.Scale)
	for i := 0; i < p.Scale; i++ {
		tuple := deriveTuple(p.Seed, i, p.Buckets, p.DateRange)
		entries[i] = entry{
			key: formatKey(tuple, p.Profile),
			val: deriveCID(p.Seed, i),
		}
	}

	sort.Slice(entries, func(a, b int) bool { return entries[a].key < entries[b].key })

	ks := &Keyset{
		Keys:     make([]string, p.Scale),
		Values:   make([]cid.Cid, p.Scale),
		PutOrder: make([]int, p.Scale),
	}
	for i, e := range entries {
		ks.Keys[i] = e.key
		ks.Values[i] = e.val
	}

	rng := rand.New(rand.NewSource(p.Seed))
	for i := range ks.PutOrder {
		ks.PutOrder[i] = i
	}
	rng.Shuffle(len(ks.PutOrder), func(i, j int) {
		ks.PutOrder[i], ks.PutOrder[j] = ks.PutOrder[j], ks.PutOrder[i]
	})

	return ks, nil
}

func withDefaults(p Params) Params {
	if p.Buckets <= 0 {
		p.Buckets = 4
	}
	if p.DateRange <= 0 {
		p.DateRange = 730
	}
	return p
}

type logicalTuple struct {
	bucket  int
	year    int
	month   int
	day     int
	fileNum int
	ext     string
}

var exts = []string{"parquet", "csv", "json", "bin"}

// deriveTuple produces a deterministic tuple for (seed, index). The tuple's
// fileNum is the index itself, guaranteeing uniqueness across the keyset and
// making lex ordering match numeric ordering once zero-padded to 10 digits.
func deriveTuple(seed int64, index, buckets, dateRange int) logicalTuple {
	// Mix seed with index via the 64-bit golden-ratio multiplier so adjacent
	// indices diverge after one rng draw.
	rng := rand.New(rand.NewSource(seed + int64(index)*int64(6364136223846793005)))
	bucket := rng.Intn(buckets)
	dayOff := rng.Intn(dateRange)
	extIdx := rng.Intn(len(exts))
	y, m, d := offsetToDate(dayOff)
	return logicalTuple{
		bucket: bucket, year: y, month: m, day: d,
		fileNum: index, ext: exts[extIdx],
	}
}

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func offsetToDate(offset int) (int, int, int) {
	t := epoch.AddDate(0, 0, offset)
	return t.Year(), int(t.Month()), t.Day()
}

// formatKey renders the tuple in the chosen profile. Zero-padded field widths
// ensure lex order equals field-wise numeric order, and ensure the two profiles
// lex-sort to the same permutation (the single-byte '/' vs '_' separator choice
// is irrelevant to ordering when the operands on either side are equal).
func formatKey(t logicalTuple, profile KeyProfile) string {
	bucket := fmt.Sprintf("bkt%02d", t.bucket)
	switch profile {
	case ProfileNestedS3:
		return fmt.Sprintf("%s/%04d/%02d/%02d/file-%010d.%s",
			bucket, t.year, t.month, t.day, t.fileNum, t.ext)
	case ProfileFlattened:
		return fmt.Sprintf("%s/%04d_%02d_%02d_file-%010d.%s",
			bucket, t.year, t.month, t.day, t.fileNum, t.ext)
	default:
		return bucket + "/unknown"
	}
}

// deriveCID returns a content-addressed CID of a deterministic 16-byte payload
// derived from (seed, index). It is profile-independent so Values[i] matches
// across profiles for the same seed+scale.
func deriveCID(seed int64, index int) cid.Cid {
	var buf [16]byte
	binary.LittleEndian.PutUint64(buf[0:8], uint64(seed))
	binary.LittleEndian.PutUint64(buf[8:16], uint64(index))
	sum := sha256.Sum256(buf[:])
	mh, err := multihash.Encode(sum[:], multihash.SHA2_256)
	if err != nil {
		// SHA-256 encoding cannot fail for well-formed input.
		panic(err)
	}
	return cid.NewCidV1(cid.Raw, mh)
}
