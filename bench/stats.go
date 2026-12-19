package main

import (
	"math"
	"math/rand/v2"
	"slices"
)

func median(xs []float64) float64 {
	if len(xs) == 0 {
		return math.NaN()
	}
	s := slices.Clone(xs)
	slices.Sort(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// medianCI is a 95% percentile-bootstrap interval for the median. The seed is
// fixed so the same samples always print the same interval.
func medianCI(xs []float64) (lo, hi float64) {
	if len(xs) < 2 {
		m := median(xs)
		return m, m
	}
	rng := rand.New(rand.NewPCG(1, 2))
	const rounds = 2000
	meds := make([]float64, rounds)
	buf := make([]float64, len(xs))
	for i := range meds {
		for j := range buf {
			buf[j] = xs[rng.IntN(len(xs))]
		}
		meds[i] = median(buf)
	}
	slices.Sort(meds)
	return meds[rounds*25/1000], meds[rounds*975/1000]
}

// halfSplitNoise compares the medians of the odd and even samples, an A/A'
// estimate of how much two runs of the same thing disagree. It is a fraction
// of the overall median.
func halfSplitNoise(xs []float64) float64 {
	if len(xs) < 4 {
		return math.NaN()
	}
	var a, b []float64
	for i, x := range xs {
		if i%2 == 0 {
			a = append(a, x)
		} else {
			b = append(b, x)
		}
	}
	return math.Abs(median(a)-median(b)) / median(xs)
}
