package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/iszk0/peep/internal/display"
	"github.com/iszk0/peep/internal/monitor"
)

const version = "v0.1.0"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, out, diagnostics io.Writer) int {
	var c monitor.Config
	var opts options
	f := flag.NewFlagSet("peep", flag.ContinueOnError)
	f.SetOutput(diagnostics)
	showVersion := f.Bool("version", false, "print version and exit")
	f.Usage = func() {
		fmt.Fprintln(diagnostics, "peep", version)
		fmt.Fprintln(diagnostics, "Usage: peep [options] HOST [HOST ...]\nSend ICMP echoes or measure TCP connect time. Ctrl+C prints summaries.")
		f.PrintDefaults()
	}
	f.IntVar(&c.Count, "c", 0, "attempts per host (0 runs continuously)")
	f.DurationVar(&c.Interval, "i", time.Second, "minimum interval per host")
	f.DurationVar(&c.Timeout, "W", 4*time.Second, "timeout per lookup or attempt (TCP default 2s)")
	f.DurationVar(&c.Linger, "linger", 10*time.Millisecond, "listen for late ICMP replies after the last probe")
	deadline := f.Duration("w", 0, "total run duration (0 is unlimited)")
	f.IntVar(&c.Size, "s", 56, "ICMP payload bytes (16–65507)")
	f.IntVar(&c.Port, "tcp", 0, "measure TCP connects to this port (1–65535)")
	f.IntVar(&c.TTL, "t", 0, "outgoing TTL or IPv6 hop limit (1–255)")
	f.StringVar(&c.Source, "S", "", "local source IP address")
	f.StringVar(&c.Device, "I", "", "outgoing interface name (Linux)")
	f.BoolVar(&c.DF, "df", false, "prevent fragmentation (Linux)")
	mtu := f.Bool("mtu", false, "discover path MTU with size probes (Linux)")
	maxSize := f.Int("mtu-max", 9000, "largest IP packet tested by -mtu")
	fast := f.Bool("f", false, "fast ICMP sampling at 10ms intervals (one host)")
	compact := f.Bool("compact", false, "dense live table with one row per host")
	sortBy := f.String("sort", "input", "live host order: input, loss or rtt")
	live := f.Bool("live", display.Terminal(out), "refresh dashboard in place")
	v4 := f.Bool("4", false, "IPv4 only")
	v6 := f.Bool("6", false, "IPv6 only")
	quiet := f.Bool("q", false, "summaries only")
	jsonMode := f.Bool("json", false, "newline-delimited JSON")
	color := f.String("color", "auto", "ANSI colors (auto, always, never)")
	graph := f.Bool("graph", true, "show live latency graphs and final histograms")
	width := f.Int("width", 24, "graph columns, 5–120 (one attempt each unless -window)")
	plain := f.Bool("no-banner", false, "hide startup art")
	limit := f.Duration("slow", 0, "mark probes above this latency and exit 1 (0 disables)")
	stamp := f.Bool("D", false, "timestamp text output")
	opts.register(f, &c)
	if err := f.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if *showVersion {
		if _, err := fmt.Fprintln(out, "peep", version); err != nil {
			fmt.Fprintln(diagnostics, "peep:", err)
			return 1
		}
		return 0
	}
	invalid := func(msg string) int { fmt.Fprintln(diagnostics, "peep:", msg, "(see -h)"); return 2 }
	if f.NArg() < 1 || f.NArg() > 128 {
		return invalid("supply 1–128 hosts")
	}
	if *width < 5 || *width > 120 || *limit < 0 {
		return invalid("require -width 5–120 and -slow >= 0")
	}
	seen := map[string]bool{}
	for _, host := range f.Args() {
		if strings.TrimSpace(host) == "" || strings.HasPrefix(host, "-") || strings.ContainsAny(host, " \t\r\n\x1b") || seen[host] {
			return invalid("use distinct host names or IPs and put options first")
		}
		seen[host] = true
	}
	if *v4 && *v6 {
		return invalid("choose one address family")
	}
	if *v4 {
		c.Family = "4"
	}
	if *v6 {
		c.Family = "6"
	}
	if c.Count < 0 || c.Interval < 10*time.Millisecond || c.Timeout <= 0 || *deadline < 0 {
		return invalid("require -c >= 0, -i >= 10ms, -W > 0 and -w >= 0")
	}
	flags := map[string]bool{}
	f.Visit(func(v *flag.Flag) { flags[v.Name] = true })
	if flags["tcp"] && !flags["W"] {
		c.Timeout = 2 * time.Second
	}
	if c.Linger < 0 || flags["linger"] && flags["tcp"] {
		return invalid("-linger requires a nonnegative duration and ICMP mode")
	}
	if flags["t"] && (c.TTL < 1 || c.TTL > 255) {
		return invalid("-t must be 1–255")
	}
	if flags["I"] && c.Device == "" {
		return invalid("missing interface")
	}
	if flags["S"] {
		ip, err := netip.ParseAddr(c.Source)
		if err != nil || ip.IsUnspecified() || ip.IsMulticast() {
			return invalid("-S requires a local unicast IP")
		}
		ip = ip.Unmap()
		family := "4"
		if ip.Is6() {
			family = "6"
		}
		if c.Family != "" && c.Family != family {
			return invalid("source address family conflicts with -4 or -6")
		}
		c.Source = ip.String()
		c.Family = family
	}
	if *fast {
		if f.NArg() != 1 || flags["i"] || *mtu {
			return invalid("-f requires one host without -i or -mtu")
		}
		c.Interval = 10 * time.Millisecond
	}
	if *mtu {
		if flags["s"] || flags["c"] || *maxSize < 68 || *maxSize > 65535 {
			return invalid("-mtu uses its own size and count, with -mtu-max 68–65535")
		}
		c.MTU = *maxSize
		c.DF = true
		if !flags["i"] {
			c.Interval = 100 * time.Millisecond
		}
	} else if flags["mtu-max"] {
		return invalid("-mtu-max requires -mtu")
	}
	if flags["tcp"] && (c.TTL != 0 || c.Device != "" || c.Source != "" || c.DF || *fast) {
		return invalid("-t, -I, -S, -df, -mtu and -f are ICMP options")
	}
	if flags["tcp"] && (c.Port < 1 || c.Port > 65535 || flags["s"]) {
		return invalid("use -tcp 1–65535 without -s")
	}
	if c.Size < 16 || c.Size > 65507 {
		return invalid("payload must be 16–65507 bytes")
	}
	if err := opts.validate(flags, &c, *quiet, *jsonMode, *graph); err != nil {
		return invalid(err.Error())
	}
	if opts.report > 0 || opts.changes {
		// These records should survive the next refresh, even on a terminal.
		if flags["live"] && *live {
			return invalid("use scrolling output for -changes or -report")
		}
		*live = false
	}
	palette := display.Auto(out)
	switch *color {
	case "always":
		palette = true
	case "never":
		palette = false
	case "auto":
	default:
		return invalid("use -color auto, always or never")
	}
	dashboard := *live && !*jsonMode && !*quiet
	if *sortBy != "input" && *sortBy != "rtt" && *sortBy != "loss" {
		return invalid("-sort accepts input, loss or rtt")
	}
	if *compact && opts.window > 0 {
		return invalid("-compact hides charts, omit -window")
	}
	if (*compact || flags["sort"]) && !dashboard {
		if *quiet || *jsonMode || opts.changes || opts.report > 0 || flags["live"] {
			return invalid("-compact and -sort require a live display")
		}
		dashboard = true
	}
	origin := time.Now()
	board := display.NewBoard(f.Args())
	charts := map[string]*display.Chart{}
	if opts.window > 0 {
		board.Timelines = make(map[string]*display.Timeline, f.NArg())
	}
	if !*jsonMode && !*quiet && !opts.changes {
		var header string
		if !*plain && !*compact {
			header = palette.Logo(version) + "\n"
		}
		if *graph && !*compact {
			if !dashboard {
				if opts.height > 1 {
					header += "Peak RTT (ms)   X failed   newest on right\n"
				} else {
					header += "Latency low " + palette.Scale("._-~=+*#%@") + " high   " + palette.Paint(display.Red, "X failed") + "   newest on right\n"
				}
				if opts.window > 0 {
					header += fmt.Sprintf("Shared %s window   ceiling %s   ! mixed   blank = no samples\n", opts.window, opts.scale)
				}
			}
			for _, host := range f.Args() {
				if opts.window > 0 {
					board.Timelines[host] = display.NewTimeline(origin, opts.window, opts.scale, *width, palette)
					board.Timelines[host].Height = opts.height
				}
				charts[host] = display.New(*width)
				charts[host].Palette = palette
			}
		}
		if header != "" {
			if _, err := io.WriteString(out, header); err != nil {
				fmt.Fprintln(diagnostics, err)
				return 2
			}
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if *deadline > 0 {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, *deadline)
		defer stop()
	}
	events := make(chan monitor.Event, f.NArg())
	for _, host := range f.Args() {
		go monitor.Run(ctx, host, c, events)
	}
	enc := json.NewEncoder(out)
	slowCounts := map[string]int{}
	// A nil timer channel disables its select case. Continuous runs use
	// at most one shared ticker per feature, regardless of host count.
	var refresh, reportsDue <-chan time.Time
	if dashboard {
		mode := "ICMP"
		if c.Port != 0 {
			mode = fmt.Sprintf("TCP %d", c.Port)
		} else if c.MTU != 0 {
			mode = "MTU"
		}
		board.Dashboard = &display.Dashboard{Start: origin, Palette: palette, Mode: mode, Sort: *sortBy, Compact: *compact, Stamp: *stamp, Interval: c.Interval, Timeout: c.Timeout, Window: opts.window, Scale: opts.scale, Charts: charts}
		period := time.Second
		if opts.window > 0 {
			period = max(80*time.Millisecond, min(period, opts.window/time.Duration(*width)))
		}
		ticker := time.NewTicker(period)
		defer ticker.Stop()
		refresh = ticker.C
	}
	var reports map[string]*monitor.Report
	if opts.report > 0 {
		reports = make(map[string]*monitor.Report, f.NArg())
		for _, h := range f.Args() {
			reports[h] = monitor.NewReport(origin)
		}
		ticker := time.NewTicker(opts.report)
		defer ticker.Stop()
		reportsDue = ticker.C
	}
	text := textOutput{board: board, charts: charts, palette: palette, stamp: *stamp || opts.changes, dashboard: dashboard, out: out}
	code := 0
	var writeErr error
	// Only this goroutine writes output. On an I/O failure we still drain
	// workers' final events so cancellation can release every socket.
	handleError := func(err error) {
		if err != nil && writeErr == nil {
			writeErr = err
			cancel()
			fmt.Fprintln(diagnostics, err)
			code = 2
		}
	}
	flushReport := func(host string, now time.Time) {
		if writeErr != nil {
			return
		}
		e, ok := reports[host].Flush(now)
		if !ok {
			return
		}
		if *jsonMode {
			handleError(enc.Encode(e))
			return
		}
		_, err := fmt.Fprintf(out, "%s  interval %s  %s\n", e.Time.Format(time.RFC3339Nano), e.Time.Sub(*e.Since).Round(time.Millisecond), format(e, palette))
		handleError(err)
	}
	for left := f.NArg(); left > 0; {
		var e monitor.Event
		select {
		case <-reportsDue:
			now := time.Now()
			for _, h := range f.Args() {
				if reports[h] != nil {
					flushReport(h, now)
				}
			}
			continue
		case <-refresh:
			// Normal arrivals already refresh the board. Redraw only when
			// the probes are quiet and the time axis needs to keep moving.
			if writeErr == nil && board.Pending == nil {
				handleError(board.Refresh(out))
			}
			continue
		case <-board.Pending:
			if writeErr == nil {
				handleError(board.Flush(out))
			}
			continue
		case e = <-events:
		}
		if r := reports[e.Host]; r != nil {
			if e.Stats == nil {
				r.Add(e)
			} else {
				flushReport(e.Host, e.Time)
				delete(reports, e.Host)
			}
		}
		if *limit > 0 && e.RTT != nil && *e.RTT > float64(*limit)/1e6 {
			e.Slow = true
			slowCounts[e.Host]++
			code = max(code, 1)
		}
		if e.Stats != nil {
			e.SlowCount = slowCounts[e.Host]
			e.Violations = opts.violations(e)
			if len(e.Violations) > 0 {
				code = max(code, 1)
			}
			left--
			if e.Error != "" && e.Mode != "mtu" {
				code = 2
			} else if e.Stats.Success == 0 || c.MTU > 0 && e.MTU == 0 {
				code = max(code, 1)
			}
		} else if *quiet || opts.changes && e.Transition == "" {
			continue
		}
		if writeErr != nil {
			continue
		}
		if *jsonMode {
			handleError(enc.Encode(e))
		} else {
			if dashboard {
				board.Dashboard.Observe(e)
			}
			line := text.line(e)
			if dashboard {
				handleError(board.Draw(out, e.Host, line, e.Stats != nil))
			} else {
				_, err := fmt.Fprintln(out, line)
				handleError(err)
			}
		}
	}
	return code
}
