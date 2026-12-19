"""Verify concurrent Peep sessions against replies on the isolated client link."""
import collections
import json
import math
import pathlib
import socket
import statistics
import struct
import subprocess
import sys
import tempfile
import threading

count = 256  # Reuse every slot in the 128-entry reply cache.
hosts = [f"{prefix}{i}" for i in range(1, 65)
         for prefix in ("198.18.1.", "2001:db8:4::")]
timestamps = {host: [] for host in hosts}
received = {host: [] for host in hosts}
rss = []
done = threading.Event()


def observe(sock):
    sock.settimeout(.1)
    while True:
        try:
            pkt, ancillary, _, addr = sock.recvmsg(2048, 128)
        except TimeoutError:
            if done.is_set():
                return
            continue
        if addr[2] != socket.PACKET_HOST or len(pkt) < 48:
            continue
        if pkt[0] == 0x45 and pkt[9] == 1 and pkt[20] == 0:
            host, offset = socket.inet_ntop(socket.AF_INET, pkt[12:16]), 26
        elif pkt[0] >> 4 == 6 and pkt[6] == 58 and pkt[40] == 129:
            host, offset = socket.inet_ntop(socket.AF_INET6, pkt[8:24]), 46
        else:
            continue
        if host in received:
            sec, ns = struct.unpack("qq", ancillary[0][2])
            timestamps[host].append(sec * 10**9 + ns)
            received[host].append(int.from_bytes(pkt[offset:offset + 2], "big"))


def measure(pid):
    status = pathlib.Path(f"/proc/{pid}/status")
    while not done.wait(.1):
        try:
            for row in status.read_text().splitlines():
                if row.startswith("VmRSS:"):
                    rss.append(int(row.split()[1]))
        except (FileNotFoundError, ProcessLookupError):
            return


def exercise():
    cmd = [peep, "-json", "-c", str(count), "-i", "15ms", "-W", "55ms",
           "-linger", "250ms", *hosts]
    if mode == "datagram":
        cmd = ["setpriv", "--bounding-set=-net_raw", *cmd]
    with socket.socket(socket.AF_PACKET, socket.SOCK_DGRAM, socket.htons(3)) as sock:
        sock.setsockopt(socket.SOL_SOCKET, 64, 1)  # Linux SO_TIMESTAMPNS_NEW
        sock.bind(("client0", 0))
        sock.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 4 << 20)
        capture = threading.Thread(target=observe, args=(sock,), daemon=True)
        capture.start()
        with (tempfile.TemporaryFile(mode="w+") as trace,
              subprocess.Popen(cmd, stdout=subprocess.PIPE, stderr=trace, text=True) as proc):
            sampler = threading.Thread(target=measure, args=(proc.pid,), daemon=True)
            sampler.start()
            try:
                stdout, _ = proc.communicate(timeout=35)
            except subprocess.TimeoutExpired:
                proc.kill()
                raise
            finally:
                done.set()
                capture.join(2)
                sampler.join(2)
            trace.seek(0)
            assert proc.returncode == 0, trace.read()[:500]
            delivered = {}
            for line in trace:
                record = json.loads(line)
                assert len(record) == 1 and delivered.keys().isdisjoint(record)
                delivered.update(record)
            assert set(delivered) == set(hosts)
        # SOL_PACKET / PACKET_STATISTICS: reject a run if observation dropped frames.
        _, drops = struct.unpack("II", sock.getsockopt(263, 6, 8))
        assert drops == 0 and not capture.is_alive(), drops
    return stdout, delivered


def first_arrivals(seqs):
    """Map each first copy to the cumulative reorder count at that read."""
    counts = {}
    high = reordered = 0
    for seq in seqs:
        if seq not in counts:
            reordered += seq < high
            high = max(high, seq)
            counts[seq] = reordered
    return counts


def check_delivery(host, tap, reads, times, reported):
    # AF_PACKET sees packets before the ICMP queue. The two queues must
    # agree on every sequence and its multiplicity, but may serialize
    # simultaneous arrivals differently. Only socket order drives Peep.
    assert collections.Counter(tap) == collections.Counter(reads), host
    counts = first_arrivals(reads)
    expected = next(reversed(counts.values()), 0)
    if tap != reads:
        i = next(i for i, pair in enumerate(zip(tap, reads)) if pair[0] != pair[1])
        region = slice(max(0, i - 2), i + 4)
        print("ORDER", host, "tap", tap[region], "socket", reads[region],
              "tap offsets (ns)", [t - times[i] for t in times[region]],
              "tap count", next(reversed(first_arrivals(tap).values()), 0),
              "socket count", expected, "reported", reported, flush=True)
    assert reported == expected, (host, reported, expected)
    return counts


def verify(stdout, delivered):
    events = collections.defaultdict(list)
    for line in stdout.splitlines():
        event = json.loads(line)
        events[event["host"]].append(event)
    assert set(events) == set(hosts)
    totals = collections.Counter()
    mismatches = []
    for host, rows in events.items():
        summary = rows.pop()
        stats = summary["stats"]
        assert stats["attempts"] == len(rows) == count
        assert [e["seq"] for e in rows] == list(range(1, count + 1))
        assert all(e.get("error", "timeout") == "timeout" for e in rows)
        samples = [e["rtt_ms"] for e in rows if "rtt_ms" in e]
        assert stats["success"] == len(samples)
        assert math.isclose(stats["loss_pct"], 100 * (count - len(samples)) / count)
        assert math.isclose(stats["mean_ms"], statistics.mean(samples))
        jitter = statistics.mean(abs(a - b) for a, b in zip(samples, samples[1:]))
        assert math.isclose(stats["jitter_ms"], jitter, abs_tol=1e-8)
        assert math.isclose(stats["stddev_ms"], statistics.pstdev(samples))
        ordered = sorted(samples)
        for p in (50, 95, 99):
            assert stats[f"p{p}_ms"] == ordered[(p * len(ordered) - 1) // 100]
        seqs = received[host]
        actual = tuple(summary.get(k, 0) for k in ("duplicates", "late", "out_of_order"))
        counts = check_delivery(host, seqs, delivered[host] or [], timestamps[host], actual[2])
        for event in rows:
            if "rtt_ms" in event:
                # A successful attempt returns immediately at its first copy.
                assert event.get("out_of_order", 0) == counts[event["seq"]], event
        unique = set(seqs)
        expected = (len(seqs) - len(unique), len(unique) - len(samples))
        if actual[:2] != expected:
            mismatches.append((host, actual[:2], expected))
        totals.update(success=len(samples), lost=count - len(unique),
                      duplicates=actual[0], late=actual[1], reordered=actual[2])
    print(mode, len(events), "hosts", count * len(events), "attempts", dict(totals),
          "peak sampled RSS KiB", max(rss), "mismatches", len(mismatches), flush=True)
    assert not mismatches, mismatches[:5]
    assert min(totals.values()) > 0


if __name__ == "__main__":
    peep, mode = sys.argv[1:]
    verify(*exercise())
