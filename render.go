package main

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/iszk0/peep/internal/display"
	"github.com/iszk0/peep/internal/monitor"
)

// textOutput belongs to the event loop. Workers send plain measurements,
// so slow terminal writes cannot race with updates to a chart or its scale.
type textOutput struct {
	board            *display.Board
	charts           map[string]*display.Chart
	palette          display.Palette
	out              io.Writer
	stamp, dashboard bool
}

// The rolling view can render immediately. Time-based charts wait until
// Board.Flush so all rows in the frame have exactly the same right edge.
func (r *textOutput) line(e monitor.Event) string {
	palette, board, dashboard := r.palette, r.board, r.dashboard
	// Live rows are drawn from the latest event at refresh time. Avoid
	// formatting every sample and allocating trend strings that nobody sees.
	if dashboard && e.Stats == nil {
		if chart := r.charts[e.Host]; chart != nil {
			chart.Add(e.RTT)
		}
		if timeline := board.Timelines[e.Host]; timeline != nil {
			timeline.Add(e.Time, e.RTT)
		}
		return ""
	}
	width := 99
	prefix := ""
	if r.stamp {
		prefix = e.Time.Format(time.RFC3339Nano) + " "
	}
	var line string
	if dashboard {
		width = display.Width(r.out)
		line = prefix + board.Dashboard.Summary(e, width)
	} else {
		line = prefix + format(e, palette)
	}
	if dashboard && (e.Health != nil || len(e.Violations) > 0 || e.Late+e.Duplicates+e.SlowCount+e.MTU+e.Rejected > 0) {
		line += "\n "
	}
	line += healthText(e, palette)
	if e.TTL > 0 {
		line += fmt.Sprintf(" ttl=%d", e.TTL)
	}
	if e.PacketSize > 0 {
		line += fmt.Sprintf(" size=%d", e.PacketSize)
	}
	if e.Late > 0 {
		line += palette.Paint(display.Yellow, fmt.Sprintf(" late=%d", e.Late))
	}
	if e.OutOfOrder > 0 {
		line += palette.Paint(display.Yellow, fmt.Sprintf(" out-of-order=%d", e.OutOfOrder))
	}
	if e.Duplicates > 0 {
		line += palette.Paint(display.Yellow, fmt.Sprintf(" dup=%d", e.Duplicates))
	}
	if e.MTU > 0 {
		op := "="
		if e.AtLeast {
			op = ">="
		}
		line += palette.Paint(display.Green, fmt.Sprintf("  path MTU %s %d bytes", op, e.MTU))
	}
	if e.SlowCount > 0 {
		line += palette.Paint(display.Yellow, fmt.Sprintf("  %d slow", e.SlowCount))
	}
	if e.Slow {
		line += palette.Paint(display.Yellow, "  SLOW")
	}
	if e.Rejected > 0 && e.Stats != nil {
		line += fmt.Sprintf("  size rejections=%d", e.Rejected)
	}
	if chart := r.charts[e.Host]; chart != nil {
		timeline := board.Timelines[e.Host]
		if e.Stats == nil {
			chart.Add(e.RTT)
			if timeline != nil {
				timeline.Add(e.Time, e.RTT)
				if timeline.Height > 1 {
					line += "\n"
				}
				line += "  " + timeline.Render(e.Time)
			} else {
				line += "  " + chart.Trend()
			}
		} else {
			if timeline != nil {
				if dashboard {
					line += "\n  " + timeline.FinalTrend(e.Time, width-2)
				} else {
					line += "\n  " + timeline.Render(e.Time)
				}
			} else if dashboard {
				line += "\n  " + chart.FinalTrend(width-2)
			}
			line += chart.HistogramWidth(width)
		}
	}
	return line
}

func format(e monitor.Event, p display.Palette) string {
	label := e.Mode + " " + e.Host
	if e.Address != "" && e.Address != e.Host {
		label += " (" + e.Address + ")"
	}
	label = p.Paint(display.Cyan, label)
	if e.Stats == nil {
		result := p.Paint(display.Red, e.Error)
		if e.RTT != nil {
			shade := display.Green
			if e.Slow {
				shade = display.Yellow
			}
			result = p.Paint(shade, fmt.Sprintf("%.3f ms", *e.RTT))
		}
		return fmt.Sprintf("%s  seq=%d  %s", label, e.Seq, result)
	}
	if e.Error != "" {
		return label + "  " + p.Paint(display.Red, e.Error)
	}
	s := e.Stats
	if s.Attempts == 0 {
		return label + "  no completed probes"
	}
	shade := display.Green
	if s.Loss > 0 {
		shade = display.Red
	}
	line := fmt.Sprintf("%s  %d/%d succeeded  %s", label, s.Success, s.Attempts, p.Paint(shade, fmt.Sprintf("%.2f%% loss", s.Loss)))
	if s.Success > 0 {
		line += fmt.Sprintf("  min/avg/max/stddev %.3f/%.3f/%.3f/%.3f ms  jitter %.3f ms  p50/p95/p99 %.3f/%.3f/%.3f ms", s.Min, s.Mean, s.Max, s.StdDev, s.Jitter, s.P50, s.P95, s.P99)
	}
	return line
}

func healthText(e monitor.Event, p display.Palette) string {
	var b strings.Builder
	switch {
	case e.Transition == "recovered":
		b.WriteString(p.Paint(display.Green, fmt.Sprintf("  RECOVERED after %.3f ms", e.IncidentMS)))
	case e.Down:
		b.WriteString(p.Paint(display.Red, "  DOWN"))
	}
	if h := e.Health; h != nil {
		fmt.Fprintf(&b, "  outages=%d down=%.3f ms longest=%.3f ms max-failures=%d", h.Outages, h.TotalMS, h.LongestMS, h.LongestRun)
	}
	if len(e.Violations) > 0 {
		b.WriteString(p.Paint(display.Red, "  FAILED "+strings.Join(e.Violations, ", ")))
	}
	return b.String()
}
