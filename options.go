package main

import (
	"flag"
	"fmt"
	"math"
	"time"

	"github.com/iszk0/peep/internal/monitor"
)

// These options are opt-in. A plain ping keeps its original output and exit
// status, including when the user is piping JSON to an existing consumer.
type options struct {
	height                int
	window, scale, report time.Duration
	changes               bool
	maxLoss               float64
	maxP95, maxJitter     time.Duration
}

func (o *options) register(f *flag.FlagSet, c *monitor.Config) {
	f.IntVar(&o.height, "height", 1, "timeline rows (1–12, requires -window)")
	f.DurationVar(&o.window, "window", 0, "align charts by elapsed time, e.g. 30s")
	f.DurationVar(&o.scale, "scale", 100*time.Millisecond, "shared chart ceiling with -window")
	f.DurationVar(&o.report, "report", 0, "emit nonempty interval summaries, e.g. 10s")
	f.IntVar(&c.Failures, "outage", 0, "declare down after N consecutive failures (0 disables)")
	f.IntVar(&c.Recoveries, "recover", 2, "successes in a row to confirm recovery")
	f.BoolVar(&o.changes, "changes", false, "only outage transitions and summaries (defaults to -outage 3)")
	f.Float64Var(&o.maxLoss, "max-loss", -1, "maximum allowed loss percentage per host (0–100)")
	f.DurationVar(&o.maxP95, "max-p95", 0, "maximum allowed 95th percentile RTT")
	f.DurationVar(&o.maxJitter, "max-jitter", 0, "maximum allowed mean absolute RTT change")
}

func (o *options) validate(flags map[string]bool, c *monitor.Config, quiet, jsonMode, graph bool) error {
	if o.changes && !flags["outage"] {
		c.Failures = 3
	}
	if c.Failures < 0 || c.Recoveries < 1 || c.Failures == 0 && (flags["recover"] || o.changes) {
		return fmt.Errorf("use positive -outage and -recover counts for detection")
	}
	if o.changes && (quiet || o.report != 0) {
		return fmt.Errorf("-changes cannot be combined with -q or -report")
	}
	if o.report < 0 || o.report > 0 && o.report < 100*time.Millisecond {
		return fmt.Errorf("-report must be at least 100ms or zero")
	}
	if o.height < 1 || o.height > 12 || flags["height"] && o.window == 0 {
		return fmt.Errorf("use -height 1–12 with -window")
	}
	if o.window < 0 || o.scale <= 0 || flags["scale"] && o.window == 0 {
		return fmt.Errorf("use a positive -scale with -window")
	}
	if o.window > 0 && (!graph || quiet || jsonMode || o.changes || o.report > 0) {
		return fmt.Errorf("-window requires text graphs without -q, -changes or -report")
	}
	// Float parsing accepts NaN. Without this check every comparison with
	// the configured limit would silently be false.
	if flags["max-loss"] && (math.IsNaN(o.maxLoss) || o.maxLoss < 0 || o.maxLoss > 100) {
		return fmt.Errorf("-max-loss must be between 0 and 100")
	}
	if o.maxP95 < 0 || o.maxJitter < 0 {
		return fmt.Errorf("latency limits must be nonnegative")
	}
	if c.MTU != 0 && (c.Failures > 0 || o.report > 0 || o.maxLoss >= 0 || o.maxP95 > 0 || o.maxJitter > 0) {
		return fmt.Errorf("MTU search has intentional rejections, use normal probes for reports, detection and limits")
	}
	return nil
}

// Check final results only. A temporary spike in a short interval shouldn't
// fail a run whose final p95 meets the requested limit. The existing -slow
// option remains available for a strict per-probe limit.
func (o options) violations(e monitor.Event) []string {
	s := e.Stats
	var reasons []string
	if e.Health != nil && e.Health.Down {
		reasons = append(reasons, "outage")
	}
	if o.maxLoss >= 0 && s.Attempts > 0 && s.Loss > o.maxLoss {
		reasons = append(reasons, "loss")
	}
	if o.maxP95 > 0 && s.Success > 0 && s.P95 > float64(o.maxP95)/1e6 {
		reasons = append(reasons, "p95")
	}
	if o.maxJitter > 0 && s.Success > 1 && s.Jitter > float64(o.maxJitter)/1e6 {
		reasons = append(reasons, "jitter")
	}
	return reasons
}
