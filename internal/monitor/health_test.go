package monitor

import (
	"testing"
	"time"
)

func TestConfirmedOutages(t *testing.T) {
	d := detector{Detection: Detection{Failures: 2, Recoveries: 2}}
	start := time.Unix(1000, 0)
	// Ignore the first isolated miss. The success at t=4 fails to confirm
	// recovery, so the two bursts around it form a single five-second outage.
	for i, ok := range []bool{false, true, false, false, true, false, true, true, false, false} {
		change, duration := d.observe(start.Add(time.Duration(i)*time.Second), ok)
		want := map[int]string{3: "down", 7: "recovered", 9: "down"}[i]
		if change != want || change == "recovered" && duration != 5*time.Second {
			t.Fatal(i, change, duration)
		}
	}
	first := d.snapshot(start.Add(10 * time.Second))
	second := d.snapshot(start.Add(11 * time.Second))
	if !first.Down || first.Outages != 2 || first.LongestRun != 2 || first.TotalMS != 7000 || first.LongestMS != 5000 || second.CurrentMS != 3000 || second.TotalMS != 8000 {
		t.Fatal(first, second)
	}
}

func TestReportBoundaries(t *testing.T) {
	start := time.Unix(1000, 0)
	r := NewReport(start)
	if _, ok := r.Flush(start.Add(time.Second)); ok {
		t.Fatal("empty interval emitted")
	}
	v := 2.5
	r.Add(Event{Host: "a", RTT: &v})
	r.Add(Event{Host: "a", Error: "timeout"})
	batch, ok := r.Flush(start.Add(2 * time.Second))
	if !ok || batch.Type != "interval" || batch.Stats.Loss != 50 || batch.Stats.P95 != v || !batch.Since.Equal(start.Add(time.Second)) {
		t.Fatal(batch)
	}
	v = 9
	r.Add(Event{Host: "a", RTT: &v})
	next, _ := r.Flush(start.Add(3 * time.Second))
	if next.Stats.Attempts != 1 || next.Stats.P95 != 9 || next.Stats.Jitter != 0 || batch.Stats.P95 != 2.5 {
		t.Fatal(next)
	}
}
