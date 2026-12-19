package display

import (
	"testing"
	"time"
)

func TestAlignedTimeline(t *testing.T) {
	start := time.Unix(1000, 0)
	a := NewTimeline(start, 5*time.Second, 100*time.Millisecond, 5, false)
	b := NewTimeline(start, 5*time.Second, 100*time.Millisecond, 5, false)
	zero, high, mid := 0., 250., 50.
	a.Add(start, &zero)
	a.Add(start.Add(time.Second), nil)
	a.Add(start.Add(2*time.Second), &high)
	a.Add(start.Add(2500*time.Millisecond), nil)
	a.Add(start.Add(4*time.Second), &mid)
	b.Add(start.Add(4*time.Second), &mid)
	now := start.Add(4 * time.Second)
	if a.Render(now) != "[.X! =] peak 250.000 ms" || b.Render(now) != "[    =] peak 50.000 ms" {
		t.Fatal(a.Render(now), b.Render(now))
	}
	if a.Render(now.Add(time.Minute)) != "[     ]" {
		t.Fatal("stale samples")
	}
	a.Add(start.Add(time.Minute), &high)
	a.Add(start, nil)
	if got := a.Render(start.Add(time.Minute)); got != "[    @] peak 250.000 ms" {
		t.Fatal(got)
	}
}

func TestPlotPreservesMixedBuckets(t *testing.T) {
	start := time.Unix(1000, 0)
	chart := NewTimeline(start, 5*time.Second, 100*time.Millisecond, 5, false)
	chart.Height = 3
	high, mid := 125., 50.
	chart.Add(start, &high)
	chart.Add(start, nil)
	chart.Add(start.Add(time.Second), &mid)
	chart.Add(start.Add(2*time.Second), nil)
	got := chart.Render(start.Add(4 * time.Second))
	want := " 100.000 |#    | peak 125.000 ms\n    50.000 |##   |\n     0.000 |!#X  | ms"
	if got != want {
		t.Fatalf("got %q", got)
	}
}
