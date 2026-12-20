# Peep

[![CI](https://github.com/iszk0/peep/actions/workflows/ci.yml/badge.svg)](https://github.com/iszk0/peep/actions/workflows/ci.yml)
[![Go version](https://img.shields.io/github/go-mod/go-version/iszk0/peep)](go.mod)
[![Go Reference](https://pkg.go.dev/badge/github.com/iszk0/peep.svg)](https://pkg.go.dev/github.com/iszk0/peep)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Measure ICMP echo latency or TCP connection time for up to 128 hosts concurrently.

![Peep plotting live ICMP latency to 1.1.1.1 and 8.8.8.8 over a shared 14-second window](docs/assets/demo.gif)

## Install with Go

With [Go](https://go.dev/dl/) installed, run this from any directory to install the latest published version.

```sh
go install github.com/iszk0/peep@latest
```

Run the same command to update. To install from a local checkout, run `go install .` in the repository root.

If your shell can't find `peep`, add Go's default binary directory to your `PATH`. For Bash or Zsh, add this line to `~/.bashrc` or `~/.zshrc` and open a new terminal.

```sh
export PATH="$(go env GOPATH)/bin:$PATH"
```

If `go env GOBIN` prints a directory, use that directory instead.

## Quick start

```sh
peep --version
peep -c 5 127.0.0.1 ::1
peep -4 -i 250ms -W 800ms -w 10s example.org
peep -tcp 443 -c 5 -json example.org
peep -q -c 20 -s 1200 192.0.2.1
peep -h
```

Put flags before hosts. Use bare IPv6 addresses. By default Peep runs until
Ctrl+C, with one second between starts, a four-second ICMP timeout (two seconds for TCP),
and 56 bytes of ICMP data. Each host uses the first matching address from
one initial lookup, also limited by -W. Shorter deadlines can expire before Linux finishes IPv4 or IPv6 neighbor discovery and reports an unreachable destination. Select a family with -4 or -6.
Each host has one probe in flight at a time. A slow attempt delays the next.
The overall deadline (-w) includes lookup time. Interrupts and overall
deadlines exclude unfinished attempts from loss.

ICMP tries a datagram socket first and then a raw socket. Availability depends
on OS permissions. TCP mode opens and closes a connection without sending
application data. Refused connections and timeouts both count as failures.
A TCP success only establishes that the port accepted a connection.

Use -D for timestamps or -json for one JSON object per line. Events from
different hosts can interleave. Each host ends with a summary. Use -q to
omit individual probes. Loss is the percentage of completed attempts that
failed. Latency statistics use successful attempts only. Standard deviation
is population-based. Jitter is the mean absolute difference between successive
successful measurements. Percentiles use nearest ranks over the latest 4096
successes. Other metrics cover the entire run. Ignore latency fields when
success is zero and loss when attempts is zero.

## Screenshots

These captures show real ICMP sessions. Latency and loss depend on your connection.

### Compact dashboard

Sort six hosts by their latest round-trip time, highest first.

```sh
peep -compact -sort rtt -i 500ms 1.1.1.1 8.8.8.8 9.9.9.9 1.0.0.1 8.8.4.4 127.0.0.1
```

![Six hosts sorted by RTT with packet loss, average latency, probe count and TTL](docs/assets/compact.png)

### Session summary

Run for 15 seconds to see latency percentiles, jitter and a histogram of successful replies.

```sh
peep -w 15s -i 250ms -width 56 8.8.8.8
```

![Peep summary with 60 successful replies, 6.746 ms jitter and a two-bin latency histogram](docs/assets/summary.png)

## Compare links over time

Recreate the animated demo with two hosts on the same time axis.

```sh
peep -i 250ms -window 14s -width 56 -height 5 -scale 60ms 1.1.1.1 8.8.8.8
```

```sh
./peep -window 30s -width 60 -height 5 -scale 100ms -i 250ms 127.0.0.1 ::1
```

Each column covers the same half-second for both hosts in the live dashboard.
The rightmost column is still filling. A slow host leaves gaps while Peep
waits for a reply. A blank means no completed samples, `X` means every
attempt failed, and `!` means the column includes both replies and failures.

Use `-height 1` for a compact timeline or 2–12 for vertical bars. Each bar
reaches the highest successful RTT in its column. The row labels are lower
bounds in milliseconds. A mixed column uses `!` at the base. The shared
ceiling defaults to 100 ms. A higher RTT fills the chart and remains visible
in the numeric peak. The elapsed-time axis uses the same monotonic clock for
every host. A fixed ring of 5–120 buckets per host bounds memory even when
the requested window spans hours.

Use `-window` with text graphs. The default chart without this option still
shows the most recent attempts scaled to each host's own peak.

## Detect outages and recoveries

```sh
./peep -changes -outage 3 -recover 2 -i 1s -W 750ms example.org
./peep -json -outage 3 -recover 2 -tcp 443 example.org
```

By default, a failed probe is just one failed observation. Set `-outage N`
to open an incident after N consecutive failures. Peep measures from the
first failed completion in the streak until the last success required by
`-recover` (default 2). A lone success during recovery leaves the incident
open. These are observed durations. The exact start of a network fault
between probes is unknown. The final duplicate wait is excluded.

`-changes` enables this detector with three failures by default and prints
only the down and recovery transitions plus final summaries. It uses
scrolling output so the next refresh cannot erase the log. A normal JSON
probe may include `transition` (`down` or `recovered`), `down` and
`incident_ms`. The final `health` object includes outage count, longest
failure streak, total and longest observed downtime, and any open incident.
An open outage at exit fails the check even if the host replied earlier.

## Periodic reports and automated checks

```sh
./peep -q -json -report 10s -w 1m -i 500ms example.org
./peep -c 100 -max-loss 2 -max-p95 120ms -max-jitter 20ms example.org
```

`-report` prints per-host, non-overlapping batches of completed probes.
The minimum interval is 100 ms. Each nonempty batch has its own statistics
and resets the jitter baseline. Empty periods are skipped. A final partial
batch precedes the lifetime summary. JSON records have type `interval` with
`since`, `time` and `stats`. Add `-q` to suppress individual probes.
Intervals use the output loop's observation time, so a blocked output stream
can delay a report. Reports use scrolling output and are separate from
`-changes` and time-window graphs.

Limits apply independently to each host's final summary. Equality passes.
Loss uses all completed attempts. P95 uses the last 4,096 successes and
jitter uses all successive successful RTTs. Latency limits require at least
one success for p95 and two for jitter. Set `-max-loss 0` to reject any
misses. A zero duration disables a latency limit. JSON lists failed checks
in `violations`. Use `-slow` instead for a limit on every individual reply.
Detection, periodic reports and summary limits are unavailable during MTU
search because intentionally oversized probes are part of that procedure.

## Terminal graphs and latency alerts

```sh
./peep -width 40 -i 250ms -c 60 127.0.0.1 ::1
./peep -slow 100ms -tcp 443 -c 10 example.org
./peep -no-banner -graph=false -c 3 localhost
```

Each host has its own rolling graph. Read left to right, with the latest
probe on the right. The scale runs from zero (.) to the displayed window
peak (@). X marks a failed attempt. The peak updates as probes leave the
window. Use -width to show 5–120 attempts (default 24). The final histogram
counts all successful probes by latency, with inclusive lower bounds and
exclusive upper bounds. Empty buckets are hidden. Both -json and -q suppress
the banner and charts, including when output is redirected.

Use -slow to mark successful probes above a duration with SLOW and count
them in each summary. JSON adds slow and slow_count only when set.
Exit status is 0 when every host has a success and all configured checks
pass. Status 1 means a host had no successes, a limit was exceeded, an
enabled outage detector ended down, or MTU discovery was inconclusive.
Status 2 takes precedence for invalid arguments, setup failures and detected
output errors.

## Development

The root command handles flags, signals and event delivery. options.go
validates monitoring policies and render.go formats text. internal/display
renders charts, internal/monitor owns scheduling, health and reports,
internal/probe owns sockets and reply validation, and internal/stats
tracks measurements. Run `go test -race ./...` and
`go vet ./...`. Integration tests require TCP loopback access.

## Color

Peep detects interactive terminals automatically. Successful probes are green,
slow probes are yellow and failures are red. Graph colors show relative latency
within the current window. Use `-color never` to disable ANSI styling or
`-color always` to force it. Auto mode respects `NO_COLOR` and `TERM=dumb`.
JSON always stays free of ANSI styling.

## Live dashboard and ICMP diagnostics

```sh
./peep -live -i 250ms 127.0.0.1 ::1
./peep -t 32 -I lo -S 127.0.0.1 -c 4 127.0.0.1
./peep -df -s 1472 -c 3 127.0.0.1
./peep -mtu -mtu-max 9000 ::1
./peep -f -c 20 127.0.0.1
```

Interactive terminals refresh in place. Use `-live=false` for scrolling
logs. Pipes default to scrolling output. Quiet and JSON modes bypass the
dashboard.

```sh
./peep -compact -sort loss 127.0.0.1 ::1 localhost
./peep -sort rtt -window 20s -width 48 -height 4 -scale 80ms example.org example.net
```

The live table shows state, host, latest RTT and cumulative loss. Wider
terminals add the running mean, attempts and ICMP TTL. `WAIT` means no
completed probe yet. `MISS` means the last attempt failed. `DOWN` means
the outage detector confirmed a failure streak. `SLOW` flags a successful
reply over the configured `-slow` threshold. Setup errors have their own
`ERROR` state. The detail line shows an error when a host needs attention.

* `-compact` hides the logo and graphs for a denser live table and shorter
  summaries. `-graph=false` keeps the full summary without graphs.
* `-sort loss` or `-sort rtt` places the highest values first. Ties keep
  command-line order. The default is `-sort input`. Final summaries always
  follow the original host order. Explicit sorting and compact mode select
  live output, even if the output is redirected.
* If the table overflows, pages advance every five seconds. Each page
  reflects the latest measurements. No keystrokes are required. Narrow
  terminals abbreviate long names in the middle, preserve the newest
  attempts and combine adjacent timeline columns to retain spikes.
* Ctrl+C leaves a summary in scrollback. The dashboard does not change
  terminal input settings or switch to an alternate screen.

* `-t 1..255` sets the outgoing TTL or IPv6 hop limit. The displayed TTL is
  the value received on the return trip, which can differ.
* `-S` binds a local IP and selects its address family. On Linux, `-I` binds
  an interface by name. For a link-local IPv6 source, supply its interface via
  `-I` or a `%zone` suffix. If both are supplied, they must agree. These options apply to ICMP probes, excluding DNS.
* Linux supports `-df` to prevent fragmentation and `-mtu` to probe the
  largest working IP packet, including headers. The default ceiling is 9000
  bytes. A successful ceiling probe gives a lower bound. Size errors narrow
  the search, using the reported MTU when available. A timeout or unrelated
  failure is inconclusive (exit 1). Expected size rejections appear separately as `size_rejections` and are excluded from attempts and loss in MTU mode.
  MTU mode controls its own count and payload size.
* `-f` selects bounded fast sampling for one ICMP target, with at least 10 ms
  between starts and a single outstanding probe. Combine with `-c` or `-w`.
* Matching ICMP errors include destination unreachable, time exceeded,
  parameter problems and packet-too-big reports. Routers can suppress errors,
  in which case Peep may still time out. Linux uses the ping socket error
  queue or checks quoted packets on raw sockets.
* Peep remembers the last 128 ICMP sequence slots. A first reply observed
  after its attempt closed increments `late`. If a newer reply arrived first,
  it also increments `out_of_order`. Further copies increment `duplicates`.
  Counters are cumulative per host and omitted from JSON when zero. Late
  replies remain deadline misses. Neither late nor duplicate replies affect
  latency or jitter statistics.
* Peep checks for these replies during subsequent probes and for 10 ms after
  the final probe. Increase that window with `-linger 200ms`, or disable the
  final wait with `-linger 0`. Ctrl+C and the overall deadline end the wait.
  Replies outside the observation window cannot be counted.

## Linux ISP regression lab

Run `./tests/isp-netns.sh` from the checkout. It builds a temporary Peep
binary, then creates an isolated client, gateway and upstream router using
Linux namespaces and two veth pairs. There is no Internet uplink. The router
processes and virtual links disappear when the lab exits.

The test requires unprivileged user namespaces, IPv6, veth support, Bash,
Go, Python 3, iproute2, iputils ping, sysctl and util-linux (unshare,
nsenter and setpriv). It expects new namespaces to start with ping sockets
disabled. It tests raw sockets first, then enables ping sockets in the client
namespace and drops raw socket privileges.

The suite checks the reporting router, ICMP reason and code, loss statistics,
successful replies, a silent drop and an IPv6 probe with a 2,000-byte payload.
It also compares the upstream reporter with system ping. The test exits
nonzero if any assertion fails.

### Network impairment tests

Run `NETEM=1 ./tests/isp-netns.sh` to include Linux `tc netem` tests. This
requires the netem scheduler, a version of tc supporting seeded netem, and
packet sockets in the disposable client namespace. The reordering test uses the prio scheduler and flower classifier to keep
neighbor discovery separate from echo replies. The suite applies partial
and total loss, 250 ms delay, jitter, duplication, reordering and delayed
duplication on the simulated ISP's return link. It compares Peep's results
with echo reply sequences captured on the client and recalculates mean RTT
and jitter from individual probe events.

Peep waits for each attempt to finish before sending the next. The reordering
case delays alternate replies past a 100 ms timeout so that the next reply
arrives first. The test checks both deadline misses and eventual arrival order. A separate
recovery test cuts and restores the simulated return link, checks that only
one outage opens, and reconciles interval counts with the final summary.

### Concurrent stress and resource checks

Run `STRESS=1 ./tests/isp-netns.sh` for the combined workload. Set both
`STRESS=1` and `NETEM=1` to include the individual impairment tests as well.
The stress lab uses the same dependencies as the impairment tests.

The upstream namespace hosts 64 IPv4 and 64 IPv6 addresses on loopback.
One netem queue on its return link applies 65 ms delay with 35 ms jitter,
12% loss, 25% duplication and 30% reordering simultaneously. These are
configured probabilities. The observed rates can differ. The final hop has no
added delay. The 55 ms probe deadline deliberately causes late arrivals.
Peep waits another 250 ms at
the end of each host's run to collect delayed replies.

For each socket mode, the harness sends 256 probes per address, samples
resident memory every 100 ms and checks each host's sequence numbers against
an independent packet socket on the client. A capture drop fails the test.
The harness recalculates latency statistics from the JSON probe events.

The stress-only Go build (`peepstress`) also records echo sequences in
socket read order before classification. Linux can deliver closely spaced
replies in different orders at the packet tap and the ICMP socket. The
test requires identical per-host sequence multiplicities at both points.
It prints `ORDER` diagnostics with relative tap timestamps for differences
and checks Peep's reorder count against socket order at every successful
probe and at completion. Normal builds do not record these traces.
Use `STRESS=1 TRIALS=3 ./tests/isp-netns.sh` to repeat the workload three
times per mode. Timing differences are intermittent. Run
`python3 -B -m unittest discover -s tests` to replay recorded sequence pairs
and check that a wrong count or missing duplicate still fails validation.

The test output's `lost` count covers sequences absent from the capture,
while Peep's deadline-based loss also includes late first replies.

A separate Go test reuses one process for a warmup and 12 more rounds,
alternating completed JSON runs and cancelled live dashboards. It measures
open descriptors, goroutines and live heap after garbage collection.
Cumulative allocation includes memory already reclaimed by the runtime.

## License

Peep is distributed under the [MIT License](LICENSE).
