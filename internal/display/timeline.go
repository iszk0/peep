package display

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// A timeline uses elapsed time for its horizontal axis. All hosts share the
// same origin, bucket width and ceiling, even when their probes finish at
// different rates. The event loop is the sole reader and writer.
type Timeline struct {
	Height  int
	origin  time.Time
	step    time.Duration
	ceiling float64
	cells   []bucket
	palette Palette
}

type bucket struct {
	tick             int64
	peak             float64
	success, failure bool
}

func NewTimeline(origin time.Time, span, ceiling time.Duration, width int, p Palette) *Timeline {
	// Round up to whole nanoseconds without adding to a potentially huge span.
	step := 1 + (span-1)/time.Duration(width)
	return &Timeline{origin: origin, step: step, ceiling: float64(ceiling) / 1e6, cells: make([]bucket, width), palette: p}
}

// The tick stored in each slot is its generation. Even after a long stall,
// we can discard expired history in O(1) without walking the missing ticks.
func (t *Timeline) Add(at time.Time, ms *float64) {
	tick := int64(at.Sub(t.origin) / t.step)
	if tick < 0 {
		return
	}
	slot := &t.cells[tick%int64(len(t.cells))]
	if slot.tick > tick {
		return
	}
	if slot.tick != tick {
		*slot = bucket{tick: tick}
	}
	if ms == nil {
		slot.failure = true
		return
	}
	// Peaks preserve brief spikes when many probes fit into a single column.
	slot.success = true
	slot.peak = max(slot.peak, *ms)
}

// Empty time, explicit failures and mixed outcomes have distinct symbols.
// The scale saturates at the ceiling, while the numeric peak stays exact.
func (t *Timeline) Render(now time.Time) string {
	end := int64(now.Sub(t.origin) / t.step)
	if t.Height > 1 {
		return t.plot(end)
	}
	width := int64(len(t.cells))
	var b strings.Builder
	b.WriteByte('[')
	peak := -1.0
	for tick := end - width + 1; tick <= end; tick++ {
		if tick < 0 {
			b.WriteByte(' ')
			continue
		}
		c := t.cells[tick%width]
		if c.tick != tick || (!c.success && !c.failure) {
			b.WriteByte(' ')
			continue
		}
		if c.success {
			peak = max(peak, c.peak)
		}
		switch {
		case c.success && c.failure:
			b.WriteString(t.palette.Paint(Yellow, "!"))
		case c.failure:
			b.WriteString(t.palette.Scale("X"))
		default:
			i := int(math.Floor(min(c.peak/t.ceiling, 1) * float64(len(levels)-1)))
			b.WriteString(t.palette.Scale(levels[i : i+1]))
		}
	}
	b.WriteByte(']')
	if peak >= 0 {
		fmt.Fprintf(&b, " peak %.3f ms", peak)
	}
	return b.String()
}

// plot uses the same buckets as the compact graph. Each bar shows the
// highest successful RTT in a time slice. Its base also carries the loss
// marker, so a burst of failures cannot erase a latency spike in that slice.
func (t *Timeline) plot(end int64) string {
	var b strings.Builder
	width := int64(len(t.cells))
	peak := -1.0
	for row := t.Height - 1; row >= 0; row-- {
		if row < t.Height-1 {
			b.WriteString("\n  ")
		}
		// These labels are the lower bounds of the bins. The top row includes
		// everything at or above the ceiling. Show the true peak alongside it.
		threshold := t.ceiling * float64(row) / float64(t.Height-1)
		fmt.Fprintf(&b, "%8.3f |", threshold)
		for column := int64(0); column < width; column++ {
			tick := end - width + 1 + column
			if tick < 0 {
				b.WriteByte(' ')
				continue
			}
			c := t.cells[tick%width]
			if c.tick != tick {
				b.WriteByte(' ')
				continue
			}
			if c.success {
				peak = max(peak, c.peak)
			}
			if c.failure && row == 0 {
				if c.success {
					b.WriteString(t.palette.Paint(Yellow, "!"))
				} else {
					b.WriteString(t.palette.Scale("X"))
				}
			} else if c.success && c.peak >= threshold {
				color := Green
				if row == t.Height-1 {
					color = Yellow
				} else if row > 0 {
					color = Cyan
				}
				b.WriteString(t.palette.Paint(color, "#"))
			} else {
				b.WriteByte(' ')
			}
		}
		b.WriteByte('|')
		if row == t.Height-1 && peak >= 0 {
			fmt.Fprintf(&b, " peak %.3f ms", peak)
		}
		if row == 0 {
			b.WriteString(" ms")
		}
	}
	return b.String()
}

// Re-bin the full time span on a narrow display. Keep the highest RTT and
// both outcome flags so neither a spike nor a lost probe disappears.
func (t *Timeline) fitted(now time.Time, width, height int) string {
	view := *t
	view.Height = height
	overhead := 21
	if height > 1 {
		overhead = 33
	}
	columns := max(1, width-overhead)
	if columns >= len(t.cells) {
		return view.Render(now)
	}
	view.cells = make([]bucket, columns)
	end := int64(now.Sub(t.origin) / t.step)
	for i := range t.cells {
		tick := end - int64(len(t.cells)-1-i)
		if tick < 0 {
			continue
		}
		src := t.cells[tick%int64(len(t.cells))]
		if src.tick != tick {
			continue
		}
		j := i * columns / len(t.cells)
		dst := &view.cells[j]
		dst.tick = int64(j)
		dst.peak = max(dst.peak, src.peak)
		dst.success = dst.success || src.success
		dst.failure = dst.failure || src.failure
	}
	view.step = time.Second
	return view.Render(view.origin.Add(time.Duration(columns-1) * time.Second))
}
