package display

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/term"
)

func Terminal(out io.Writer) bool {
	f, ok := out.(*os.File)
	return ok && os.Getenv("TERM") != "dumb" && term.IsTerminal(int(f.Fd()))
}

// Board owns the lines below the banner. It never hides the cursor or
// switches screens, so even abrupt termination leaves a usable terminal.
type Board struct {
	Dashboard   *Dashboard
	Hosts       []string
	Timelines   map[string]*Timeline
	Rows, Final map[string]string
	previous    int
	last        time.Time
	Pending     <-chan time.Time
}

func NewBoard(hosts []string) *Board {
	return &Board{Hosts: hosts, Rows: map[string]string{}, Final: map[string]string{}}
}
func (b *Board) Draw(out io.Writer, host, line string, summary bool) error {
	if summary {
		b.Final[host] = line
	} else {
		b.Rows[host] = line
	}
	if delay := 80*time.Millisecond - time.Since(b.last); len(b.Final) < len(b.Hosts) && delay > 0 {
		if b.Pending == nil {
			b.Pending = time.After(delay)
		}
		return nil
	}
	return b.Flush(out)
}

// Refresh ages empty time buckets while respecting the event-driven
// frame budget. A timer tick very close to the last draw needs no work.
func (b *Board) Refresh(out io.Writer) error {
	if time.Since(b.last) < 80*time.Millisecond {
		return nil
	}
	return b.Flush(out)
}

func (b *Board) Flush(out io.Writer) error {
	b.Pending = nil
	done := len(b.Final) == len(b.Hosts)
	b.last = time.Now()
	var frame strings.Builder
	if b.previous > 0 {
		fmt.Fprintf(&frame, "\r\x1b[%dA\x1b[J", b.previous)
	}
	if done {
		if d := b.Dashboard; d != nil {
			fmt.Fprintln(&frame, d.Palette.Paint("1;96", "PEEP   "+d.Mode+"   SUMMARY   "+durationLabel(b.last.Sub(d.Start))))
		}
		for i, h := range b.Hosts {
			if i > 0 && b.Dashboard != nil && !b.Dashboard.Compact {
				frame.WriteByte('\n')
			}
			fmt.Fprintln(&frame, b.Final[h])
		}
	} else {
		cols, height := 100, 30
		if f, ok := out.(*os.File); ok {
			if w, h, err := term.GetSize(int(f.Fd())); err == nil && w > 1 && h > 2 {
				cols, height = w, h
			}
		}
		b.previous = 0
		var lines []string
		if b.Dashboard != nil {
			lines = b.Dashboard.Frame(b, cols-1, height-1, b.last)
		} else {
			for _, host := range b.Hosts {
				row := b.Rows[host]
				if line, ok := b.Final[host]; ok {
					row = line
				}
				if row == "" {
					row = host + "  waiting"
				}
				lines = append(lines, strings.Split(row, "\n")...)
			}
		}
		for _, line := range lines {
			if b.previous >= height-1 {
				break
			}
			// Reserve the rightmost column to avoid terminal auto-wrap.
			// Always close a color span that is cut off by a resize.
			pieces := wrap(line, cols-1)
			line = pieces[0]
			if len(pieces) > 1 && strings.Contains(line, "\x1b") {
				line += "\x1b[0m"
			}
			fmt.Fprintln(&frame, line)
			b.previous++
		}
	}
	if !done && strings.Contains(frame.String(), "\x1b[0m") {
		frame.WriteString("\x1b[0m")
	}
	_, err := io.WriteString(out, frame.String())
	return err
}

// Break long results at visible columns without splitting color sequences.
func wrap(line string, width int) []string {
	var rows []string
	escape := false
	start, used := 0, 0
	for i, r := range line {
		if r == 27 {
			escape = true
		}
		if escape {
			if r == 'm' {
				escape = false
			}
			continue
		}
		size := 1
		if r > 127 {
			size = 2
		}
		if used+size > width && used > 0 {
			rows = append(rows, line[start:i])
			start, used = i, 0
		}
		used += size
	}
	return append(rows, line[start:])
}
