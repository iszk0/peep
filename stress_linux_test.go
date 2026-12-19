package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"testing"
	"time"
)

// Invoked only in the detached client namespace by tests/isp-netns.sh.
// Reuse a single process so process exit cannot mask leaked resources.
func TestStressResources(t *testing.T) {
	if os.Getenv("STRESS_LAB") != "1" {
		t.Skip("run STRESS=1 ./tests/isp-netns.sh")
	}
	var hosts []string
	for n := 1; n <= 64; n++ {
		hosts = append(hosts, fmt.Sprintf("198.18.1.%d", n), fmt.Sprintf("2001:db8:4::%d", n))
	}
	type snapshot struct {
		fds, workers    int
		heap, allocated uint64
	}
	measure := func() snapshot {
		runtime.GC()
		runtime.GC()
		entries, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Fatal(err)
		}
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return snapshot{len(entries), runtime.NumGoroutine(), m.HeapAlloc, m.TotalAlloc}
	}
	var baseline snapshot
	for round := 0; round <= 12; round++ {
		args := []string{"-json", "-outage", "2", "-report", "100ms", "-max-loss", "10", "-i", "20ms", "-W", "55ms", "-linger", "120ms", "-c", "4"}
		ctx := t.Context()
		cancel := func() {}
		if round%2 == 1 {
			args = []string{"-live", "-window", "1s", "-height", "5", "-outage", "2", "-color", "always", "-i", "20ms", "-W", "55ms"}
			ctx, cancel = context.WithTimeout(ctx, 150*time.Millisecond)
		}
		code := run(ctx, append(args, hosts...), io.Discard, os.Stderr)
		cancel()
		// Four attempts can all miss their deadline on an impaired link.
		if code != 0 && code != 1 {
			t.Fatalf("round %d: exit %d", round, code)
		}
		sample := measure()
		if round == 0 {
			baseline = sample
		}
		t.Logf("round %d: fds=%d goroutines=%d live heap=%d KiB allocated since warmup=%d KiB", round, sample.fds, sample.workers, sample.heap/1024, (sample.allocated-baseline.allocated)/1024)
		if sample.fds > baseline.fds || sample.workers > baseline.workers+2 || sample.heap > baseline.heap+2<<20 {
			t.Fatalf("retained resources after round %d: baseline %+v current %+v", round, baseline, sample)
		}
	}
}
