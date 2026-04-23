package workload

// KeyProfile selects the key-string format used by the workload generator.
type KeyProfile int

const (
	// ProfileNestedS3 produces keys like "bkt03/2026/04/13/file-0000123.parquet",
	// modeling realistic S3 object paths with multi-segment date hierarchies.
	ProfileNestedS3 KeyProfile = iota

	// ProfileFlattened produces keys like "bkt03/2026_04_13_file-0000123.parquet",
	// modeling the single-slash form required by unmodified MST (exactly one slash
	// separating bucket prefix from the remainder of the key). Our MST adapter
	// vendors a patched MST that accepts multi-slash keys, but we still benchmark
	// both profiles on both backends so the report can isolate key-format effects
	// from underlying structural effects.
	ProfileFlattened
)

// SyntheticPutKey returns a key in the given profile's format reserved for
// benchmark-driven PUT chains. The key is guaranteed not to collide with any
// key Generate produces for reasonable (seed, scale, dateRange) combinations
// — it uses a far-future date (2099-12-31) and a fileNum well above any
// plausible scale.
//
// Using this helper — rather than a made-up key outside the workload's lex
// shape — ensures PUT measurements exercise the same shard/tree structure the
// populated keys created, matching the intended "insert into a populated
// catalog" semantic.
func SyntheticPutKey(profile KeyProfile, index int) string {
	t := logicalTuple{
		bucket:  0,
		year:    2099,
		month:   12,
		day:     31,
		fileNum: 1_000_000_000 + index,
		ext:     "parquet",
	}
	return formatKey(t, profile)
}

func (p KeyProfile) String() string {
	switch p {
	case ProfileNestedS3:
		return "nested"
	case ProfileFlattened:
		return "flattened"
	default:
		return "unknown"
	}
}
