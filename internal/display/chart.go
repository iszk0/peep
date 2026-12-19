// Package display renders ASCII charts with optional ANSI styling.
package display

import (
	"fmt"
	"math"
	"strings"
)

const Banner = `
  ____  _____ _____ ____
 |  _ \| ____| ____|  _ \
 | |_) |  _| |  _| | |_) |
 |  __/| |___| |___|  __/
 |_|   |_____|_____|_|
`

// Chart keeps the last width attempts and a lifetime latency histogram.
type Chart struct {
	Palette Palette
	samples []float64
	next    int
	counts  [8]int
}

var limits = [...]float64{1, 5, 10, 25, 50, 100, 250}

func New(width int) *Chart {
	return &Chart{samples: make([]float64, 0, width)}
}

func (c *Chart) Add(ms *float64) {
	v := -1.0
	if ms != nil {
		v = *ms
		i := 0
		for i < len(limits) && v >= limits[i] {
			i++
		}
		c.counts[i]++
	}
	if len(c.samples) < cap(c.samples) {
		c.samples = append(c.samples, v)
	} else {
		c.samples[c.next] = v
		c.next = (c.next + 1) % len(c.samples)
	}
}

func (c *Chart) Trend() string {
	peak := -1.0
	for _, v := range c.samples {
		peak = max(peak, v)
	}
	var b strings.Builder
	b.WriteString("[")
	b.WriteString(strings.Repeat(" ", cap(c.samples)-len(c.samples)))
	for i := range c.samples {
		v := c.samples[(i+c.next)%len(c.samples)]
		if v < 0 {
			b.WriteString(c.Palette.Scale("X"))
			continue
		}
		level := 0
		if peak > 0 {
			level = int(math.Round(v / peak * float64(len(levels)-1)))
		}
		b.WriteString(c.Palette.Scale(levels[level : level+1]))
	}
	b.WriteString("]")
	if peak >= 0 {
		fmt.Fprintf(&b, " peak %.3f ms", peak)
	}
	return b.String()
}

func (c *Chart) Histogram() string { return c.HistogramWidth(60) }

// Keep the count visible even when the user has only a narrow pane.
func (c *Chart) HistogramWidth(cols int) string {
	labels := [...]string{"<1", "1-5", "5-10", "10-25", "25-50", "50-100", "100-250", "250+"}
	largest := 0
	for _, n := range c.counts {
		largest = max(largest, n)
	}
	if largest == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n  Latency (ms)   Successful probes")
	for i, n := range c.counts {
		if n == 0 {
			continue
		}
		space := max(1, min(32, cols-18-len(fmt.Sprint(largest))))
		width := int(math.Ceil(float64(n) / float64(largest) * float64(space)))
		color := [...]string{Green, Green, Cyan, Cyan, Blue, Yellow, Yellow, Pink}[i]
		fmt.Fprintf(&b, "\n  %10s   | %s %d", labels[i], c.Palette.Paint(color, fmt.Sprintf("%-*s", space, strings.Repeat("#", width))), n)
	}
	return b.String()
}

// A narrower terminal shows the most recent attempts. The original ring
// remains intact, so expanding the window restores the older history.
func (c *Chart) fitted(width int) string {
	n := max(1, width-21)
	if cap(c.samples) <= n {
		return c.Trend()
	}
	small := New(n)
	small.Palette = c.Palette
	for i := max(0, len(c.samples)-n); i < len(c.samples); i++ {
		small.samples = append(small.samples, c.samples[(c.next+i)%len(c.samples)])
	}
	return small.Trend()
}
