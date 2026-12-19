package display

import (
	"bytes"
	"strings"
	"testing"
)

func TestBoard(t *testing.T) {
	var b bytes.Buffer
	board := NewBoard([]string{"a", "b"})
	board.Draw(&b, "a", "first\ntrend", false)
	board.Draw(&b, "b", "second summary", true)
	board.Draw(&b, "a", "first summary", true)
	if !strings.Contains(b.String(), "\x1b[3A") || !strings.HasSuffix(b.String(), "first summary\nsecond summary\n") {
		t.Fatal(b.String())
	}
	if got := wrap("\x1b[91mabcdef\x1b[0m", 3); len(got) != 2 || got[0] != "\x1b[91mabc" || got[1] != "def\x1b[0m" {
		t.Fatal(got)
	}
}
func TestDelayedFrame(t *testing.T) {
	var b bytes.Buffer
	board := NewBoard([]string{"a", "b"})
	board.Draw(&b, "a", "first", false)
	board.Draw(&b, "b", "second", false)
	if board.Pending != nil {
		<-board.Pending
		board.Flush(&b)
	}
	if !strings.HasSuffix(b.String(), "first\nsecond\n") {
		t.Fatal(b.String())
	}
}

func TestCoalesceConcurrentSummaries(t *testing.T) {
	var b bytes.Buffer
	board := NewBoard([]string{"a", "b", "c"})
	board.Draw(&b, "a", "first", false)
	before := b.Len()
	board.Draw(&b, "a", "a done", true)
	board.Draw(&b, "b", "b done", true)
	if b.Len() != before {
		t.Fatal("unexpected extra frames")
	}
	board.Draw(&b, "c", "c done", true)
	if !strings.HasSuffix(b.String(), "a done\nb done\nc done\n") || board.Pending != nil {
		t.Fatal(b.String())
	}
}
