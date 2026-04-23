// Package latency provides a blockstore wrapper that simulates network
// round-trip cost on every block access, plus the jitter distributions
// used to model realistic latency variance.
package latency

import (
	"math"
	"math/rand"
	"time"
)

// Jitter samples an additional delay to add to a base latency. Implementations
// must be deterministic for a given seeded RNG.
type Jitter interface {
	Sample(rng *rand.Rand) time.Duration
}

// ConstantJitter returns a Jitter that always yields d.
func ConstantJitter(d time.Duration) Jitter { return constantJitter(d) }

type constantJitter time.Duration

func (c constantJitter) Sample(_ *rand.Rand) time.Duration { return time.Duration(c) }

// UniformJitter returns a Jitter uniformly distributed on the inclusive range
// [min, max]. If max <= min, samples are always min.
func UniformJitter(min, max time.Duration) Jitter { return uniformJitter{min: min, max: max} }

type uniformJitter struct{ min, max time.Duration }

func (u uniformJitter) Sample(rng *rand.Rand) time.Duration {
	if u.max <= u.min {
		return u.min
	}
	span := int64(u.max - u.min)
	return u.min + time.Duration(rng.Int63n(span+1))
}

// NormalJitter returns a Jitter drawn from a normal distribution with the given
// mean and standard deviation, truncated at zero (negative delays are
// nonsensical).
func NormalJitter(mean, stddev time.Duration) Jitter {
	return normalJitter{mean: float64(mean), stddev: float64(stddev)}
}

type normalJitter struct{ mean, stddev float64 }

func (n normalJitter) Sample(rng *rand.Rand) time.Duration {
	d := time.Duration(math.Round(rng.NormFloat64()*n.stddev + n.mean))
	if d < 0 {
		return 0
	}
	return d
}

// SampleSequence draws n samples from j using a fresh RNG seeded by seed. It is
// a debug/test helper that exposes the deterministic jitter sequence without
// running any blockstore; the production Get/Put path does not use it.
func SampleSequence(j Jitter, seed int64, n int) []time.Duration {
	rng := rand.New(rand.NewSource(seed))
	out := make([]time.Duration, n)
	for i := range out {
		out[i] = j.Sample(rng)
	}
	return out
}
