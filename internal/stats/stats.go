// Package stats tracks lifetime moments and bounded recent percentiles.
package stats

import (
	"math"
	"slices"
	"time"
)

const Window = 4096

type Summary struct {
	Attempts int     `json:"attempts"`
	Success  int     `json:"success"`
	Loss     float64 `json:"loss_pct"`
	Min      float64 `json:"min_ms"`
	Mean     float64 `json:"mean_ms"`
	Max      float64 `json:"max_ms"`
	StdDev   float64 `json:"stddev_ms"`
	Jitter   float64 `json:"jitter_ms"`
	P50      float64 `json:"p50_ms"`
	P95      float64 `json:"p95_ms"`
	P99      float64 `json:"p99_ms"`
}

type Tracker struct {
	summary  Summary
	last, m2 float64
	recent   []float64
}

func (t *Tracker) Add(d time.Duration, err error) {
	t.Observe(float64(d)/1e6, err == nil)
}

// Observe also accepts samples from the JSON event pipeline. Using the
// same arithmetic for reports and lifetime summaries avoids a second
// conversion through integer nanoseconds.
func (t *Tracker) Observe(x float64, success bool) {
	s := &t.summary
	s.Attempts++
	if !success {
		return
	}
	// Grow with observed successes instead of reserving the full history
	// on every worker stack, including unreachable hosts.
	if len(t.recent) < Window {
		t.recent = append(t.recent, x)
	} else {
		t.recent[s.Success%Window] = x
	}
	if s.Success == 0 {
		s.Min = x
	} else {
		// Compare successive successes, so timeouts never become zero-RTT samples.
		s.Jitter += (math.Abs(x-t.last) - s.Jitter) / float64(s.Success)
	}
	t.last = x
	s.Success++
	s.Min = min(s.Min, x)
	s.Max = max(s.Max, x)
	// Welford’s update avoids subtracting large, nearly equal sums when
	// measuring a stable link over many hours.
	delta := x - s.Mean
	s.Mean += delta / float64(s.Success)
	t.m2 += delta * (x - s.Mean)
}

func (t *Tracker) Snapshot() Summary {
	s := t.summary
	if s.Attempts > 0 {
		s.Loss = 100 * float64(s.Attempts-s.Success) / float64(s.Attempts)
	}
	if s.Success > 0 {
		s.StdDev = math.Sqrt(t.m2 / float64(s.Success))
		// Sorting the ring directly would destroy its eviction order. Only
		// pay for this bounded copy when someone asks for a snapshot.
		a := slices.Clone(t.recent)
		slices.Sort(a)
		pct := func(p int) float64 { return a[(len(a)*p-1)/100] }
		s.P50, s.P95, s.P99 = pct(50), pct(95), pct(99)
	}
	return s
}

// Reset starts a new reporting period. The sample array contains only
// numbers, so reusing it keeps allocation bounded without retaining objects.
func (t *Tracker) Reset() {
	*t = Tracker{recent: t.recent[:0]}
}
