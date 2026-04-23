package latency_test

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/storacha/ipld-bucket-test/internal/latency"
)

// drawN draws N samples from a Jitter with the given seed. We expose a shared
// helper on the package so implementations don't have to re-invent seeded RNG
// plumbing in every test.
func drawN(j latency.Jitter, seed int64, n int) []time.Duration {
	return latency.SampleSequence(j, seed, n)
}

func meanAndStddev(samples []time.Duration) (float64, float64) {
	if len(samples) == 0 {
		return 0, 0
	}
	var sum float64
	for _, s := range samples {
		sum += float64(s)
	}
	mean := sum / float64(len(samples))
	var sqSum float64
	for _, s := range samples {
		d := float64(s) - mean
		sqSum += d * d
	}
	stddev := math.Sqrt(sqSum / float64(len(samples)))
	return mean, stddev
}

func TestConstantJitter_AlwaysReturnsSameValue(t *testing.T) {
	j := latency.ConstantJitter(3 * time.Millisecond)
	samples := drawN(j, 1, 1000)
	for i, s := range samples {
		assert.Equal(t, 3*time.Millisecond, s, "sample %d should equal the constant", i)
	}
}

func TestUniformJitter_MeanInBounds(t *testing.T) {
	min := 0 * time.Millisecond
	max := 10 * time.Millisecond
	j := latency.UniformJitter(min, max)

	samples := drawN(j, 42, 1000)
	mean, _ := meanAndStddev(samples)

	// Expected mean for Uniform(min, max) is (min+max)/2.
	expected := float64(min+max) / 2
	tol := expected * 0.10 // 10% tolerance

	assert.InDelta(t, expected, mean, tol, "uniform mean off spec: mean=%v expected=%v", time.Duration(mean), time.Duration(expected))

	// All samples must be within [min, max].
	for i, s := range samples {
		assert.GreaterOrEqual(t, s, min, "sample %d < min", i)
		assert.LessOrEqual(t, s, max, "sample %d > max", i)
	}
}

func TestNormalJitter_MeanAndStddevRoughlyMatch(t *testing.T) {
	mean := 5 * time.Millisecond
	stddev := 1 * time.Millisecond
	j := latency.NormalJitter(mean, stddev)

	samples := drawN(j, 7, 2000)
	gotMean, gotStddev := meanAndStddev(samples)

	assert.InDelta(t, float64(mean), gotMean, 0.10*float64(mean), "normal mean off spec: got %v expected %v", time.Duration(gotMean), mean)
	// Stddev tolerance is looser — sample stddev has higher variance.
	assert.InDelta(t, float64(stddev), gotStddev, 0.20*float64(stddev), "normal stddev off spec: got %v expected %v", time.Duration(gotStddev), stddev)

	// Normal jitter must never return negative durations (truncate-at-zero is the
	// expected behavior because negative delay is nonsensical).
	for i, s := range samples {
		assert.GreaterOrEqual(t, s, time.Duration(0), "sample %d is negative: %v", i, s)
	}
}

func TestJitter_SameSeedSameSamples(t *testing.T) {
	distributions := map[string]latency.Jitter{
		"constant": latency.ConstantJitter(2 * time.Millisecond),
		"uniform":  latency.UniformJitter(0, 10*time.Millisecond),
		"normal":   latency.NormalJitter(5*time.Millisecond, time.Millisecond),
	}
	for name, j := range distributions {
		t.Run(name, func(t *testing.T) {
			a := drawN(j, 111, 50)
			b := drawN(j, 111, 50)
			assert.Equal(t, a, b, "same seed must produce the same sequence")
		})
	}
}

func TestJitter_DifferentSeedsDifferentSamples(t *testing.T) {
	// Skip constant — by definition it's the same under every seed.
	distributions := map[string]latency.Jitter{
		"uniform": latency.UniformJitter(0, 10*time.Millisecond),
		"normal":  latency.NormalJitter(5*time.Millisecond, time.Millisecond),
	}
	for name, j := range distributions {
		t.Run(name, func(t *testing.T) {
			a := drawN(j, 1, 50)
			b := drawN(j, 2, 50)
			assert.NotEqual(t, a, b, "different seeds must produce different sequences")
		})
	}
}
