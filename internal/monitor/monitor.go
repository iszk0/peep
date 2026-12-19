// Package monitor schedules independent probe streams.
package monitor

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/iszk0/peep/internal/probe"
	"github.com/iszk0/peep/internal/stats"
)

type Config struct {
	probe.Config
	Detection
	Count, MTU                int
	Interval, Timeout, Linger time.Duration
}

// A probe may carry a state change. Keeping it on the same event preserves
// the one-event-per-attempt contract for consumers counting JSON lines.
type Event struct {
	Transition string         `json:"transition,omitempty"`
	IncidentMS float64        `json:"incident_ms,omitempty"`
	Down       bool           `json:"down,omitempty"`
	Health     *Health        `json:"health,omitempty"`
	Violations []string       `json:"violations,omitempty"`
	Since      *time.Time     `json:"since,omitempty"`
	Late       int            `json:"late,omitempty"`
	OutOfOrder int            `json:"out_of_order,omitempty"`
	Rejected   int            `json:"size_rejections,omitempty"`
	TTL        int            `json:"ttl,omitempty"`
	Duplicates int            `json:"duplicates,omitempty"`
	PacketSize int            `json:"packet_bytes,omitempty"`
	MTU        int            `json:"mtu,omitempty"`
	AtLeast    bool           `json:"at_least,omitempty"`
	SlowCount  int            `json:"slow_count,omitempty"`
	Slow       bool           `json:"slow,omitempty"`
	Time       time.Time      `json:"time"`
	Type       string         `json:"type"`
	Mode       string         `json:"mode"`
	Host       string         `json:"host"`
	Address    string         `json:"address,omitempty"`
	Seq        int            `json:"seq,omitempty"`
	RTT        *float64       `json:"rtt_ms,omitempty"`
	Error      string         `json:"error,omitempty"`
	Stats      *stats.Summary `json:"stats,omitempty"`
}

func Run(ctx context.Context, host string, c Config, out chan<- Event) {
	base := Event{Host: host, Mode: "icmp"}
	if c.Port > 0 {
		base.Mode = "tcp"
	}
	setup, cancel := context.WithTimeout(ctx, c.Timeout)
	session, err := probe.Open(setup, host, c.Config)
	cancel()
	var t stats.Tracker
	health := detector{Detection: c.Detection}
	// The final summary must follow the last probe even on cancellation.
	// Drain runs first so its late and duplicate counters make it into JSON.
	defer func() {
		summary := t.Snapshot()
		base.Type = "summary"
		base.Time = time.Now()
		base.Stats = &summary
		out <- base
	}()
	if err != nil {
		if ctx.Err() == nil {
			base.Error = err.Error()
		}
		return
	}
	defer session.Close()
	defer func() {
		session.Drain(ctx, c.Linger)
		base.Duplicates, base.Late, base.OutOfOrder = session.Duplicates, session.Late, session.OutOfOrder
	}()
	// Stop the observation clock before the optional duplicate-listening
	// period. A longer -linger should never inflate reported downtime.
	if c.Failures > 0 {
		defer func() { base.Health = health.snapshot(time.Now()) }()
	}
	var search *probe.Search
	if c.MTU > 0 {
		base.Error = "path MTU inconclusive (interrupted)"
		search = session.Search(c.MTU)
		base.Mode = "mtu"
	}
	base.Address = session.Address
	for i := 0; c.Count == 0 || i < c.Count; i++ {
		if ctx.Err() != nil {
			return
		}
		size := 0
		if search != nil {
			var payload int
			size, payload = search.Next()
			session.Resize(payload)
		}
		start := time.Now()
		attempt, cancel := context.WithTimeout(ctx, c.Timeout)
		rtt, err := session.Ping(attempt, i+1)
		cancel()
		if err != nil && ctx.Err() != nil {
			return
		}
		var tooBig *probe.TooBig
		if search != nil && errors.As(err, &tooBig) {
			base.Rejected++
		} else {
			t.Add(rtt, err)
		}
		e := base
		e.Error = ""
		e.Time = time.Now()
		if c.Failures > 0 {
			change, duration := health.observe(e.Time, err == nil)
			e.Transition = change
			e.IncidentMS = float64(duration) / 1e6
			e.Down = !health.downSince.IsZero()
		}
		e.Type = "probe"
		e.Seq = i + 1
		e.TTL = session.TTL
		e.PacketSize = size
		e.Duplicates, e.Late, e.OutOfOrder = session.Duplicates, session.Late, session.OutOfOrder
		if err == nil {
			ms := float64(rtt) / 1e6
			e.RTT = &ms
		} else if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
			e.Error = "timeout"
		} else {
			e.Error = err.Error()
		}
		out <- e
		if search != nil && !search.Observe(size, err) {
			base.Error = ""
			base.MTU = search.Confirmed()
			base.AtLeast = base.MTU > 0 && !search.Failed
			if base.MTU == 0 {
				base.Error = "path MTU inconclusive: " + e.Error
			}
			return
		}
		if i+1 == c.Count {
			return
		}
		// Anchor the interval to the send time. If the probe took longer
		// than the interval, resume immediately without a burst of catch-up probes.
		select {
		case <-ctx.Done():
			return
		case <-time.After(c.Interval - time.Since(start)):
		}
	}
}
