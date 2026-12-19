package main

import (
	"bytes"
	"encoding/json"
	"github.com/iszk0/peep/internal/monitor"
	"github.com/iszk0/peep/internal/stats"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLimits(t *testing.T) {
	o := options{maxLoss: 0, maxP95: time.Millisecond, maxJitter: 2 * time.Millisecond}
	e := monitor.Event{Stats: &stats.Summary{Attempts: 3, Success: 3, P95: 1, Jitter: 2}}
	if got := o.violations(e); len(got) != 0 {
		t.Fatal(got)
	}
	e.Health = &monitor.Health{Down: true}
	e.Stats = &stats.Summary{Attempts: 4, Success: 2, Loss: 50, P95: 1.001, Jitter: 3}
	if got := o.violations(e); !slices.Equal(got, []string{"outage", "loss", "p95", "jitter"}) {
		t.Fatal(got)
	}
}
func TestInvalidOptions(t *testing.T) {
	for _, s := range []string{"-max-loss NaN", "-max-loss 101", "-recover 0", "-changes -outage 0", "-changes -q", "-report 10ms", "-report 1s -live", "-scale 20ms", "-window 10s -json", "-height 3", "-height 0 -window 10s", "-height 13 -window 5s", "-mtu -outage 2", "-max-p95 -1ms"} {
		if code := run(t.Context(), append(strings.Fields(s), "-w", "10ms", "127.0.0.1"), io.Discard, io.Discard); code != 2 {
			t.Fatalf("%s exit %d", s, code)
		}
	}
}
func TestReportsAndTransitions(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	var b bytes.Buffer
	defer ln.Close()
	args := []string{"-json", "-tcp", port, "-c", "6", "-i", "25ms"}
	if run(t.Context(), append(args, "-report", "100ms", "-q", "-max-p95", "1ns", "127.0.0.1"), &b, io.Discard) != 1 {
		t.Fatal(b.String())
	}
	var events []monitor.Event
	read := func() {
		events = nil
		dec := json.NewDecoder(&b)
		for dec.More() {
			var e monitor.Event
			if err := dec.Decode(&e); err != nil {
				t.Fatal(err)
			}
			events = append(events, e)
		}
	}
	read()
	total := 0
	for _, e := range events[:len(events)-1] {
		if e.Type != "interval" || e.Since == nil || e.Stats.Attempts == 0 {
			t.Fatal(e)
		}
		total += e.Stats.Attempts
	}
	last := events[len(events)-1]
	if len(events) < 3 || total != 6 || last.Stats.Success != 6 || !slices.Equal(last.Violations, []string{"p95"}) {
		t.Fatal(events)
	}
	ln.Close()
	b.Reset()
	if run(t.Context(), append(args, "-changes", "-max-loss", "0", "127.0.0.1"), &b, io.Discard) != 1 {
		t.Fatal(b.String())
	}
	read()
	if len(events) != 2 || events[0].Transition != "down" || events[0].Seq != 3 || !events[1].Health.Down || !slices.Equal(events[1].Violations, []string{"outage", "loss"}) {
		t.Fatal(events)
	}
}
