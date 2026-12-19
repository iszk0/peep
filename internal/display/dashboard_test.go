package display

import (
	"strings"
	"testing"
	"time"

	"github.com/iszk0/peep/internal/monitor"
)

func TestDashboardSortAndPaging(t *testing.T) {
	now := time.Unix(1000, 0)
	b := NewBoard([]string{"fast", "broken", "slow", "idle", "last"})
	d := Dashboard{Start: now, Mode: "ICMP", Sort: "loss", Compact: true}
	fast, slow := 1., 80.
	d.Observe(monitor.Event{Host: "fast", Seq: 1, RTT: &fast})
	d.Observe(monitor.Event{Host: "slow", Seq: 1, RTT: &slow, Slow: true})
	d.Observe(monitor.Event{Host: "broken", Seq: 1, Down: true, Error: "timeout"})
	frame := func(at time.Time) string {
		rows := d.Frame(b, 60, 6, at)
		if len(rows) > 6 {
			t.Fatal(rows)
		}
		return strings.Join(rows, "\n")
	}
	first := frame(now)
	if !strings.Contains(first, "DOWN   broken") || !strings.Contains(first, "100.0%") || !strings.Contains(first, "Page 1/3") || !strings.Contains(first, "timeout") {
		t.Fatal(first)
	}
	if second := frame(now.Add(5 * time.Second)); !strings.Contains(second, "SLOW   slow") || !strings.Contains(second, "Page 2/3") {
		t.Fatal(second)
	}
	d.Sort = "rtt"
	if d.order(b.Hosts)[0] != "slow" || b.Hosts[0] != "fast" {
		t.Fatal("sort changed the input or lost highest RTT")
	}
}

func TestDashboardNarrowTimeline(t *testing.T) {
	now := time.Unix(1000, 0)
	h := "2001:db8:1234:5678:90ab:cdef:1234:9999"
	b := NewBoard([]string{h})
	d := Dashboard{Start: now, Mode: "ICMP", Charts: map[string]*Chart{h: New(100)}, Window: time.Minute}
	plot := NewTimeline(now, time.Minute, time.Second, 100, false)
	plot.Height = 6
	b.Timelines = map[string]*Timeline{h: plot}
	high := 1200.
	plot.Add(now, &high)
	plot.Add(now, nil)
	d.Observe(monitor.Event{Host: h, Seq: 1, RTT: &high})
	rows := d.Frame(b, 60, 11, now)
	var bars int
	for _, line := range rows {
		if strings.Contains(line, "|") {
			if bars == 0 {
				bars = strings.IndexByte(line, '|')
			}
			if strings.IndexByte(line, '|') != bars || len(line) > 60 {
				t.Fatal(rows)
			}
		}
	}
	result := strings.Join(rows, "\n")
	if bars == 0 || !strings.Contains(result, "9999") || !strings.Contains(result, "!") || !strings.Contains(result, "1200.000 ms") {
		t.Fatal(result)
	}
	if len(d.Frame(b, 22, 3, now)) != 1 {
		t.Fatal("tiny terminal")
	}
}
