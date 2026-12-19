package display

import (
	"fmt"
	"golang.org/x/term"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/iszk0/peep/internal/monitor"
)

// Dashboard holds one current observation per host. Formatting, sorting and
// graph rendering happen at frame rate, even if thousands of replies arrive
// between redraws.
type Dashboard struct {
	Start                            time.Time
	Palette                          Palette
	Mode, Sort                       string
	Compact, Stamp                   bool
	Interval, Timeout, Window, Scale time.Duration
	Charts                           map[string]*Chart
	rows                             map[string]*row
}

type row struct {
	last     monitor.Event
	failures int
	mean     float64
	finished bool
}

func (d *Dashboard) Observe(e monitor.Event) {
	if d.rows == nil {
		d.rows = make(map[string]*row)
	}
	r := d.rows[e.Host]
	if r == nil {
		r = &row{}
		d.rows[e.Host] = r
	}
	if e.Stats != nil {
		r.finished = true
		if e.Error != "" || r.last.Seq == 0 {
			r.last = e
		}
		return
	}
	r.last = e
	if e.RTT == nil {
		r.failures++
	} else {
		// A running mean gives a useful reference next to the latest RTT without
		// sorting or copying a worker's percentile window on every frame.
		r.mean += (*e.RTT - r.mean) / float64(e.Seq-r.failures)
	}
}
func (r *row) loss() float64 {
	if r == nil || r.last.Seq == 0 {
		return 0
	}
	return 100 * float64(r.failures) / float64(r.last.Seq)
}
func (r *row) status() (string, string) {
	if r == nil {
		return "WAIT", Blue
	}
	e := r.last
	switch {
	case e.Down:
		return "DOWN", Red
	case e.Error != "" && e.Seq == 0:
		return "ERROR", Red
	case e.Error != "":
		return "MISS", Red
	case e.Slow:
		return "SLOW", Yellow
	case r.finished:
		return "DONE", Blue
	default:
		return "UP", Green
	}
}

// Keep the ends of a long hostname or IPv6 address. The last few characters
// often distinguish machines sharing a long prefix. Format before coloring
// so escape sequences never count as columns.
func fit(s string, n int) string {
	if n < 1 {
		return ""
	}
	chars := []rune(s)
	if len(chars) <= n {
		return fmt.Sprintf("%-*s", n, s)
	}
	if n < 5 {
		return string(chars[:n])
	}
	left := (n - 1) / 2
	return string(chars[:left]) + "~" + string(chars[len(chars)-(n-left-1):])
}

func (d *Dashboard) order(hosts []string) []string {
	if d.Sort == "input" || d.Sort == "" {
		return hosts
	}
	ordered := slices.Clone(hosts)
	score := func(h string) float64 {
		r := d.rows[h]
		if d.Sort == "loss" {
			return r.loss()
		}
		if r == nil || r.last.RTT == nil {
			return -1
		}
		return *r.last.RTT
	}
	slices.SortStableFunc(ordered, func(a, b string) int {
		if score(a) > score(b) {
			return -1
		}
		if score(a) < score(b) {
			return 1
		}
		return 0
	})
	return ordered
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

func durationLabel(elapsed time.Duration) string {
	seconds := max(0, int(elapsed/time.Second))
	return fmt.Sprintf("%02d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
}

// Each breakpoint drops the least important measurements first. A host's
// current status, latency and loss stay in the same columns for all rows.
func (d *Dashboard) tableLine(host string, width int) string {
	p := d.Palette
	status, shade := "STATE", Blue
	r := d.rows[host]
	last, loss, mean, seq, ttl := "RTT ms", "LOSS", "AVG ms", "SENT", "TTL"
	if host != "" {
		status, shade = r.status()
		last, loss, mean, seq, ttl = "-", "-", "-", "-", "-"
		if r != nil && r.last.Seq > 0 {
			e := r.last
			seq = fmt.Sprint(e.Seq)
			if e.Mode != "mtu" {
				loss = fmt.Sprintf("%.1f%%", r.loss())
			}
			if e.TTL > 0 {
				ttl = fmt.Sprint(e.TTL)
			}
			if e.RTT != nil {
				last = fmt.Sprintf("%.3f", *e.RTT)
			}
			if e.Seq > r.failures {
				mean = fmt.Sprintf("%.3f", r.mean)
			}
		}
	}
	fields := fmt.Sprintf(" %9s %7s", last, loss)
	if width < 34 {
		fields = fmt.Sprintf(" %7s", loss)
	}
	if width < 22 {
		fields = ""
	}
	if width >= 55 {
		fields += fmt.Sprintf(" %9s", mean)
	}
	if width >= 67 {
		fields += fmt.Sprintf(" %7s", seq)
	}
	if width >= 75 && !strings.HasPrefix(d.Mode, "TCP") {
		fields += fmt.Sprintf(" %4s", ttl)
	}
	nameWidth := min(42, width-7-len(fields))
	if host == "" {
		return p.Paint("1;94", fmt.Sprintf("%-5s  %s%s", status, fit("HOST", nameWidth), fields))
	}
	return p.Paint("1;"+shade, fmt.Sprintf("%-5s", status)) + "  " + p.Paint(Cyan, fit(host, nameWidth)) + fields
}

// Frame builds only the visible page. Leave a consistent amount of space
// per host so a failure does not push other hosts onto a different page.
func (d *Dashboard) Frame(b *Board, width, height int, now time.Time) []string {
	p := d.Palette
	age := max(0, now.Sub(d.Start))
	hosts := d.order(b.Hosts)
	waiting, issues := 0, 0
	var firstProblem string
	for _, h := range hosts {
		r := d.rows[h]
		if r == nil {
			waiting++
			continue
		}
		if r.last.Down || r.last.Error != "" || r.last.Slow {
			issues++
			if firstProblem == "" {
				firstProblem = h
			}
		}
	}
	title := fmt.Sprintf("PEEP   %s   %s", d.Mode, durationLabel(age))
	if width >= 40 {
		title += fmt.Sprintf("   %d %s", len(hosts), plural(len(hosts), "host"))
		if waiting > 0 {
			title += fmt.Sprintf("   %d waiting", waiting)
		}
	}
	if issues > 0 {
		title += fmt.Sprintf("   %d %s", issues, plural(issues, "alert"))
	}
	lines := []string{p.Paint("1;96", title)}
	if width >= 48 && height >= 10 {
		info := fmt.Sprintf("Every %s   Timeout %s", d.Interval, d.Timeout)
		if d.Window > 0 {
			info = fmt.Sprintf("Window %s   Scale %s   Every %s", d.Window, d.Scale, d.Interval)
		}
		if d.Stamp {
			info = now.Format("15:04:05") + "   " + info
		}
		lines = append(lines, info)
	}
	if !d.Compact && height >= 10 {
		lines = append(lines, p.Paint(Blue, strings.Repeat("-", width)))
	}
	lines = append(lines, d.tableLine("", width))
	graphRows := 0
	if !d.Compact && len(d.Charts) > 0 && width >= 30 {
		graphRows = 1
		if t := b.Timelines[hosts[0]]; t != nil {
			graphRows = max(1, t.Height)
		}
	}
	available := height - len(lines) - 1
	if available < 2 {
		// Even a tiny terminal should show a measurement rather than only a logo.
		h := hosts[0]
		if firstProblem != "" {
			h = firstProblem
		}
		return []string{d.tableLine(h, width)}
	}
	// Reserve one diagnostic line and a footer. Avoid slicing a plot in half
	// when the terminal becomes shorter than the chosen graph height.
	graphRows = min(graphRows, available-2)
	perPage := max(1, (available-1)/(1+graphRows))
	pages := (len(hosts) + perPage - 1) / perPage
	page := int(age/(5*time.Second)) % pages
	start := page * perPage
	visible := hosts[start:min(len(hosts), start+perPage)]
	detail := ""
	for _, h := range visible {
		lines = append(lines, d.tableLine(h, width))
		r := d.rows[h]
		if r != nil {
			e := r.last
			if e.Error != "" && detail == "" {
				detail = p.Paint(Red, strings.TrimSpace(fit(h+"  "+e.Error, width)))
			}
			if e.Down && detail == "" {
				detail = p.Paint(Red, h+"  awaiting confirmed recovery")
			}
		}
		if graphRows > 0 {
			chart := d.Charts[h]
			trend := ""
			if t := b.Timelines[h]; t != nil {
				trend = t.fitted(now, width-2, graphRows)
			} else if chart != nil {
				trend = chart.fitted(width - 2)
			}
			lines = append(lines, strings.Split("  "+trend, "\n")...)
		}
	}
	if detail == "" && firstProblem != "" {
		r := d.rows[firstProblem]
		state, color := r.status()
		detail = p.Paint(color, firstProblem+"  "+state+"  "+r.last.Error)
	}
	if detail == "" && len(visible) == 1 {
		if r := d.rows[visible[0]]; r != nil {
			e := r.last
			detail = fmt.Sprintf("%s   seq %d", e.Address, e.Seq)
			if e.TTL != 0 {
				detail += fmt.Sprintf("   ttl=%d", e.TTL)
			}
			if e.PacketSize != 0 {
				detail += fmt.Sprintf("   size=%d", e.PacketSize)
			}
			detail += fmt.Sprintf("   late=%d   dup=%d   reordered=%d", e.Late, e.Duplicates, e.OutOfOrder)
		}
	}
	if detail != "" {
		lines = append(lines, detail)
	}
	if width >= 55 && len(hosts) == 1 && graphRows == 1 && d.Window == 0 && len(lines)+4 <= height {
		histogram := d.Charts[hosts[0]].Histogram()
		parts := strings.Split(histogram, "\n")
		if histogram != "" && len(lines)+len(parts) < height {
			lines = append(lines, parts...)
		}
	}
	footer := "Ctrl+C  finish"
	if pages > 1 {
		footer = fmt.Sprintf("Page %d/%d  auto 5s   ", page+1, pages) + footer
	}
	if graphRows > 0 && width >= len(footer)+28 {
		footer += "    X miss   newest on right"
	}
	lines = append(lines, p.Paint(Blue, footer))
	return lines
}

// A completed run stays in the terminal's scrollback. Lay out the most
// useful numbers in short groups rather than wrapping a long telemetry line.
func (d *Dashboard) Summary(e monitor.Event, width int) string {
	p := d.Palette
	s := e.Stats
	label := e.Host
	if e.Address != "" && e.Address != e.Host {
		label += " (" + e.Address + ")"
	}
	var out strings.Builder
	out.WriteString(p.Paint("1;96", label))
	if e.Error != "" {
		return out.String() + "\n  " + p.Paint(Red, e.Error)
	}
	if s.Attempts == 0 {
		return out.String() + "  no completed probes"
	}
	color := Green
	if s.Loss > 0 {
		color = Red
	}
	counts := fmt.Sprintf("%d/%d succeeded   %.2f%% loss", s.Success, s.Attempts, s.Loss)
	if len(label)+len(counts)+3 > width {
		out.WriteByte('\n')
	}
	out.WriteString("  " + p.Paint(color, counts))
	if r := d.rows[e.Host]; r != nil && r.last.Seq != 0 {
		last := r.last
		if last.Error != "" {
			out.WriteString("\n  " + p.Paint(Red, last.Error))
		} else if !d.Compact && last.RTT != nil {
			fmt.Fprintf(&out, "\n  Last    %.3f ms   seq=%d", *last.RTT, last.Seq)
			if last.TTL > 0 {
				fmt.Fprintf(&out, "   ttl=%d", last.TTL)
			}
		}
	}
	if s.Success > 0 {
		if width < 54 {
			fmt.Fprintf(&out, "\n  avg %.3f   p95 %.3f ms\n  jitter %.3f ms", s.Mean, s.P95, s.Jitter)
			if !d.Compact {
				fmt.Fprintf(&out, "\n  min %.3f   max %.3f ms\n  p50 %.3f   p99 %.3f ms\n  stddev %.3f ms", s.Min, s.Max, s.P50, s.P99, s.StdDev)
			}
		} else if d.Compact {
			fmt.Fprintf(&out, "\n  avg %.3f   p95 %.3f   jitter %.3f ms", s.Mean, s.P95, s.Jitter)
		} else {
			fmt.Fprintf(&out, "\n  RTT     min %.3f   avg %.3f   max %.3f ms", s.Min, s.Mean, s.Max)
			fmt.Fprintf(&out, "\n  Tail    p50 %.3f   p95 %.3f   p99 %.3f ms", s.P50, s.P95, s.P99)
			fmt.Fprintf(&out, "\n  Spread  jitter %.3f   stddev %.3f ms", s.Jitter, s.StdDev)
		}
	}
	return out.String()
}

// Width reserves a column for terminals that wrap immediately at the edge.
func Width(out io.Writer) int {
	if f, ok := out.(*os.File); ok {
		if w, _, err := term.GetSize(int(f.Fd())); err == nil && w > 1 {
			return w - 1
		}
	}
	return 99
}

func (c *Chart) FinalTrend(width int) string { return c.fitted(width) }
func (t *Timeline) FinalTrend(now time.Time, width int) string {
	return t.fitted(now, width, max(1, t.Height))
}
