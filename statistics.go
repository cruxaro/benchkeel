package benchkeel

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"slices"
	"sort"
)

type Environment struct {
	Key       string `json:"key"`
	Baseline  string `json:"baseline"`
	Candidate string `json:"candidate"`
	Status    string `json:"status"`
}

type Distribution struct {
	Samples []float64 `json:"samples"`
	P50     float64   `json:"p50"`
	P95     float64   `json:"p95"`
}

type Interval struct {
	Low  float64 `json:"low"`
	High float64 `json:"high"`
}

type Comparison struct {
	Version        int           `json:"version"`
	Benchmark      string        `json:"benchmark"`
	BaselineLabel  string        `json:"baseline_label"`
	CandidateLabel string        `json:"candidate_label"`
	Status         string        `json:"status"`
	Environment    []Environment `json:"environment"`
	Baseline       Distribution  `json:"baseline"`
	Candidate      Distribution  `json:"candidate"`
	Effect         float64       `json:"effect_percent"`
	Interval       *Interval     `json:"interval_percent,omitempty"`
	Threshold      float64       `json:"threshold_percent"`
	Replicates     int           `json:"bootstrap_replicates,omitempty"`
	Flame          *Flame        `json:"flame,omitempty"`
}

func Compare(baseline, candidate Run, name string, threshold float64) (Comparison, error) {
	for _, run := range []Run{baseline, candidate} {
		if err := run.Validate(); err != nil {
			return Comparison{}, err
		}
	}
	if threshold <= 0 || threshold > 100 || math.IsNaN(threshold) {
		return Comparison{}, errors.New("effect threshold must be greater than zero and at most 100 percent")
	}
	if name == "" {
		var common []string
		for key := range baseline.Latency {
			if len(candidate.Latency[key]) != 0 {
				common = append(common, key)
			}
		}
		sort.Strings(common)
		if len(common) != 1 {
			return Comparison{}, fmt.Errorf("select one shared benchmark with -bench (found %d)", len(common))
		}
		name = common[0]
	}
	a, b := baseline.Latency[name], candidate.Latency[name]
	if len(a) == 0 || len(b) == 0 {
		return Comparison{}, errors.New("benchmark must occur in both runs")
	}
	result := Comparison{Version: 1, Benchmark: name, Threshold: threshold,
		BaselineLabel: baseline.Label, CandidateLabel: candidate.Label,
		Baseline: describe(a), Candidate: describe(b)}
	result.Effect = percent(result.Baseline.P50, result.Candidate.P50)
	incomparable := false
	for _, key := range metadataKeys {
		left, right := baseline.Env[key], candidate.Env[key]
		status := "match"
		switch {
		case left == "" || right == "":
			status = "absent"
		case left != right:
			status = "differs"
			incomparable = true
		}
		result.Environment = append(result.Environment, Environment{key, left, right, status})
	}
	if incomparable {
		result.Status = "incomparable"
		return result, nil
	}
	if len(a) < 5 || len(b) < 5 {
		result.Status = "insufficient_samples"
		return result, nil
	}
	result.Replicates = 1600
	interval := bootstrap(a, b, result.Replicates)
	result.Interval = &interval
	switch {
	case interval.Low > threshold:
		result.Status = "regression"
	case interval.High < -threshold:
		result.Status = "improvement"
	default:
		result.Status = "inconclusive"
	}
	return result, nil
}

func describe(values []float64) Distribution {
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	return Distribution{slices.Clone(values), median(sorted), rank(sorted, 0.95)}
}

func rank(ordered []float64, p float64) float64 {
	return ordered[max(0, int(math.Ceil(p*float64(len(ordered))))-1)]
}

func median(ordered []float64) float64 {
	return (ordered[(len(ordered)-1)/2] + ordered[len(ordered)/2]) / 2
}

func percent(a, b float64) float64 { return 100 * (b/a - 1) }

func bootstrap(a, b []float64, repeats int) Interval {
	rng := rand.New(rand.NewSource(810593))
	estimates := make([]float64, repeats)
	left, right := make([]float64, len(a)), make([]float64, len(b))
	for i := range estimates {
		for j := range left {
			left[j] = a[rng.Intn(len(a))]
		}
		for j := range right {
			right[j] = b[rng.Intn(len(b))]
		}
		slices.Sort(left)
		slices.Sort(right)
		estimates[i] = percent(median(left), median(right))
	}
	slices.Sort(estimates)
	return Interval{rank(estimates, 0.025), rank(estimates, 0.975)}
}
