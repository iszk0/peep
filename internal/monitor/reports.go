package monitor

import (
	"time"

	"github.com/iszk0/peep/internal/stats"
)

// Report accumulates one non-overlapping batch for a host. The UI owns
// these independently of the worker's lifetime tracker, so taking a report
// never blocks network reads on a shared statistics lock.
type Report struct {
	start   time.Time
	last    Event
	tracker stats.Tracker
}

func NewReport(start time.Time) *Report { return &Report{start: start} }

func (r *Report) Add(e Event) {
	r.last = e
	if e.RTT == nil {
		r.tracker.Observe(0, false)
		return
	}
	r.tracker.Observe(*e.RTT, true)
}

// Emit a partial batch at shutdown as well. Empty intervals mean that no
// probe completed, which cannot be interpreted as 0% loss or 100% loss.
func (r *Report) Flush(now time.Time) (Event, bool) {
	start := r.start
	r.start = now
	if r.last.Host == "" {
		return Event{}, false
	}
	last := r.last
	summary := r.tracker.Snapshot()
	r.tracker.Reset()
	r.last = Event{}
	return Event{Time: now, Since: &start, Host: last.Host, Mode: last.Mode, Address: last.Address,
		Type: "interval", Stats: &summary}, true
}
