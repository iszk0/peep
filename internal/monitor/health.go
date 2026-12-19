package monitor

import "time"

// Detection lets an operator trade response time for resistance to short
// bursts of loss. Leave Failures at zero to skip health tracking entirely.
type Detection struct {
	Failures   int
	Recoveries int
}

// Health is a snapshot. Keeping the current duration separate makes it clear
// whether the last incident is still open when the operator stops Peep.
type Health struct {
	Down       bool    `json:"down"`
	Outages    int     `json:"outages"`
	LongestRun int     `json:"longest_failure_run"`
	TotalMS    float64 `json:"total_down_ms"`
	LongestMS  float64 `json:"longest_down_ms"`
	CurrentMS  float64 `json:"current_down_ms,omitempty"`
}

// Each worker owns one detector. An incident costs the same amount of memory
// whether it lasts two probes or two days.
type detector struct {
	Detection
	fails, successes        int
	firstFailure, downSince time.Time
	closed, longest         time.Duration
	outages, longestRun     int
}

// observe consumes completed attempts in order. We only declare an outage
// after the configured streak, then date its start to the first failed
// observation. An isolated success during an outage resets the failure
// streak but doesn't end the outage until recovery has been confirmed.
func (d *detector) observe(at time.Time, success bool) (string, time.Duration) {
	if !success {
		d.successes = 0
		if d.fails == 0 {
			d.firstFailure = at
		}
		d.fails++
		d.longestRun = max(d.longestRun, d.fails)
		if d.downSince.IsZero() && d.fails == d.Failures {
			d.downSince = d.firstFailure
			d.outages++
			return "down", at.Sub(d.downSince)
		}
		return "", 0
	}
	d.fails = 0
	if d.downSince.IsZero() {
		return "", 0
	}
	d.successes++
	if d.successes < d.Recoveries {
		return "", 0
	}
	elapsed := at.Sub(d.downSince)
	d.closed += elapsed
	d.longest = max(d.longest, elapsed)
	d.downSince = time.Time{}
	return "recovered", elapsed
}

// The monotonic component of time.Time protects duration accounting from
// wall-clock corrections. Sampling an active incident must not close it.
func (d *detector) snapshot(at time.Time) *Health {
	var open time.Duration
	down := !d.downSince.IsZero()
	if down {
		open = at.Sub(d.downSince)
	}
	return &Health{Down: down, Outages: d.outages, LongestRun: d.longestRun,
		TotalMS: float64(d.closed+open) / 1e6, LongestMS: float64(max(d.longest, open)) / 1e6, CurrentMS: float64(open) / 1e6}
}
