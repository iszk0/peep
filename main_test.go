package main

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/iszk0/peep/internal/monitor"
	"io"
	"net"
	"strings"
	"testing"
)

func TestValidation(t *testing.T) {
	for _, args := range []string{"", "-4 -6 host", "-tcp 0 host", "-s 15 host", "-tcp 80 -s 56 host", "-i 0 host", "-W 0 host", "-c -1 host", "host host", "host -q", "-t 0 host", "-t 256 host", "-4 -S ::1 host", "-S invalid host", "-f a b", "-tcp 80 -df host", "-mtu -s 123 host", "-mtu-max 1000 host", "-linger -1ms host", "-linger 1s -tcp 80 host"} {
		if run(t.Context(), strings.Fields(args), io.Discard, io.Discard) != 2 {
			t.Fatal(args)
		}
	}
}
func TestTCP(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	args := []string{"-json", "-4", "-tcp", port, "-i", "10ms", "-c", "2", "127.0.0.1", "localhost"}
	var b bytes.Buffer
	if run(t.Context(), args, &b, io.Discard) != 0 {
		t.Fatal(b.String())
	}
	dec := json.NewDecoder(&b)
	var probes, summaries int
	for dec.More() {
		var e monitor.Event
		if err := dec.Decode(&e); err != nil {
			t.Fatal(err)
		}
		if e.Stats != nil && e.Stats.Success == 2 {
			summaries++
		} else if e.RTT != nil {
			probes++
		}
	}
	if summaries != 2 || probes != 4 {
		t.Fatal(summaries, probes)
	}
	ln.Close()
	if run(t.Context(), args, io.Discard, io.Discard) != 1 {
		t.Fatal("expected refusal")
	}
}
func TestCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var b bytes.Buffer
	if run(ctx, []string{"-tcp", "80", "127.0.0.1"}, &b, io.Discard) != 1 || !strings.Contains(b.String(), "no completed") {
		t.Fatal(b.String())
	}
}

func TestDisplayModes(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	for _, mode := range []string{"", "-q", "-json", "-graph=false -no-banner"} {
		var b bytes.Buffer
		args := append(strings.Fields(mode), "-tcp", port, "-c", "1", "-slow", "1ns", "127.0.0.1")
		if run(t.Context(), args, &b, io.Discard) != 1 {
			t.Fatal(b.String())
		}
		for _, marker := range []string{"____", version, "peak", "Successful probes"} {
			if strings.Contains(b.String(), marker) != (mode == "") {
				t.Fatal(b.String())
			}
		}
		if !strings.Contains(b.String(), "slow") {
			t.Fatal(b.String())
		}
	}
}

func TestColors(t *testing.T) {
	for _, mode := range []string{"-color=always", "-color=never", "-color=auto", "-color=always -json"} {
		var b bytes.Buffer
		args := append(strings.Fields(mode), "0.0.0.0")
		run(t.Context(), args, &b, io.Discard)
		if strings.Contains(b.String(), "\x1b[") != (mode == "-color=always") {
			t.Fatal(mode, b.String())
		}
	}
}

func TestVersion(t *testing.T) {
	for _, flag := range []string{"-version", "--version"} {
		var out, diagnostics bytes.Buffer
		if code := run(t.Context(), []string{flag}, &out, &diagnostics); code != 0 || out.String() != "peep "+version+"\n" || diagnostics.Len() != 0 {
			t.Fatalf("%s returned %d, stdout %q, stderr %q", flag, code, out.String(), diagnostics.String())
		}
	}
}
