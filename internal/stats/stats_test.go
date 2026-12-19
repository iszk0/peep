package stats

import (
	"errors"
	"testing"
	"time"
)

func TestStats(t *testing.T) {
	var a Tracker
	if a.Snapshot() != (Summary{}) {
		t.Fatal("empty")
	}
	a.Add(0, errors.New("failed"))
	for _, v := range []time.Duration{1, 5, 3} {
		a.Add(v*time.Millisecond, nil)
	}
	s := a.Snapshot()
	if s.Loss != 25 || s.Min != 1 || s.Max != 5 || s.Mean != 3 || s.P50 != 3 || s.P95 != 5 || s.Jitter != 3 || s.StdDev < 1.63 || s.StdDev > 1.64 {
		t.Fatal(s)
	}
	for range Window {
		a.Add(7*time.Millisecond, nil)
	}
	if a.Snapshot().P50 != 7 || a.Snapshot().Min != 1 {
		t.Fatal(a.Snapshot())
	}
}
