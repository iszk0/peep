package display

import (
	"strings"
	"testing"
)

func TestTrend(t *testing.T) {
	c := New(3)
	c.Add(nil)
	if c.Trend() != "[  X]" || c.Histogram() != "" {
		t.Fatal(c.Trend())
	}
	for _, x := range []float64{0, 5, 10} {
		c.Add(&x)
	}
	if c.Trend() != "[.+@] peak 10.000 ms" {
		t.Fatal(c.Trend())
	}
	c.Add(nil)
	if c.Trend() != "[+@X] peak 10.000 ms" {
		t.Fatal(c.Trend())
	}
	h := c.Histogram()
	if strings.Count(h, "|") != 3 || !strings.Contains(h, "<1") || !strings.Contains(h, "10-25") {
		t.Fatal(h)
	}
}
