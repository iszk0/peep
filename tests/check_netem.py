"""Measure the isolated ISP's return path independently of Peep."""
import json
import math
import socket
import statistics
import subprocess
import sys

peep, mode, isp = sys.argv[1:]
tc = ["nsenter", "-t", isp, "-n", "--", "tc", "qdisc"]
hosts = ("198.51.100.2", "2001:db8:2::2")


def arrivals(sock, v6):
    # This disposable link carries plain IPv4/IPv6 without extension headers.
    seqs = []
    sock.setblocking(False)
    while True:
        try:
            pkt, addr = sock.recvfrom(2048)
        except BlockingIOError:
            return seqs
        if addr[2] != socket.PACKET_HOST or len(pkt) < 48:
            continue
        if v6 and pkt[0] >> 4 == 6 and pkt[6] == 58 and pkt[40] == 129:
            seqs.append(int.from_bytes(pkt[46:48], "big"))
        if not v6 and pkt[0] == 0x45 and pkt[9] == 1 and pkt[20] == 0:
            seqs.append(int.from_bytes(pkt[26:28], "big"))


def run(name, settings, count, timeout, v6=False):
    host = hosts[int(v6)]
    cmd = [peep, "-json", "-i", "10ms", "-c", str(count), "-W", timeout, host]
    if name in ("reorder", "late-duplicate"):
        cmd[1:1] = ["-linger", "200ms"]
    if mode == "datagram":
        cmd = ["setpriv", "--bounding-set=-net_raw", *cmd]
    with socket.socket(socket.AF_PACKET, socket.SOCK_DGRAM, socket.htons(3)) as sock:
        sock.bind(("client0", 0))
        if name == "reorder":
            # Gap counts packets, including neighbor discovery. Send only
            # the test client's IPv6 echo replies through the alternating queue.
            subprocess.run([*tc, "add", "dev", "isp0", "root", "handle", "1:",
                            "prio", "bands", "2", "priomap", *(["0"] * 16)], check=True)
        else:
            subprocess.run([*tc, "add", "dev", "isp0", "root", "netem", *settings.split()], check=True)
        try:
            if name == "reorder":
                subprocess.run([*tc[:-1], "filter", "add", "dev", "isp0", "parent", "1:",
                                "protocol", "ipv6", "flower", "ip_proto", "icmpv6",
                                "type", "129", "dst_ip", "2001:db8:1::2", "flowid", "1:2"], check=True)
                subprocess.run([*tc, "add", "dev", "isp0", "parent", "1:2",
                                "netem", *settings.split()], check=True)
            result = subprocess.run(cmd, capture_output=True, text=True, timeout=12)
            received = arrivals(sock, v6)
        finally:
            subprocess.run([*tc, "del", "dev", "isp0", "root"], check=True)
    *events, summary = map(json.loads, result.stdout.splitlines())
    stats = summary["stats"]
    samples = [e["rtt_ms"] for e in events if "rtt_ms" in e]
    ok = [e["seq"] for e in events if "rtt_ms" in e]
    print(mode, name, "received", received, "success", len(ok),
          "mean %.2f jitter %.2f" % (stats["mean_ms"], stats["jitter_ms"]),
          "duplicates", summary.get("duplicates", 0), "late", summary.get("late", 0),
          "reordered", summary.get("out_of_order", 0), flush=True)
    assert result.returncode == (0 if samples else 1), result
    assert len(events) == stats["attempts"] == count
    assert stats["success"] == len(samples)
    assert math.isclose(stats["loss_pct"], 100 * (count - len(ok)) / count)
    assert all(e.get("error", "timeout") == "timeout" for e in events)
    assert summary.get("duplicates", 0) == len(received) - len(set(received))
    if samples:
        assert math.isclose(statistics.mean(samples), stats["mean_ms"])
    if len(samples) > 1:
        jitter = statistics.mean(abs(a - b) for a, b in zip(samples, samples[1:]))
        assert math.isclose(jitter, stats["jitter_ms"], abs_tol=1e-8)
    assert summary.get("late", 0) == len(set(received)) - len(ok), summary
    assert summary.get("out_of_order", 0) == (4 if name == "reorder" else 0), summary
    if name == "late-duplicate":
        assert not ok and len(received) == 2 * count, events
    elif name == "reorder":
        assert received == [2, 1, 4, 3, 6, 5, 8, 7], received
        assert ok == [2, 4, 6, 8], events
    else:
        assert ok == sorted(set(received)), events
    if name == "partial":
        assert 0 < len(ok) < count
    elif name == "outage":
        assert not ok
    elif name == "delay":
        assert len(ok) == count and min(samples) >= 240
    elif name == "jitter":
        assert len(ok) == count and stats["jitter_ms"] > 2
    elif name == "duplicate":
        assert len(received) == 2 * count and len(ok) == count


run("partial", "loss 35% seed 42", 20, "75ms")
run("outage", "loss 100%", 3, "75ms", True)
run("delay", "delay 250ms", 3, "1s")
run("jitter", "delay 50ms 30ms seed 42", 12, "500ms", True)
run("duplicate", "duplicate 100%", 8, "500ms")
run("reorder", "delay 170ms reorder 100% gap 2", 8, "100ms", True)
run("late-duplicate", "delay 135ms duplicate 100%", 6, "100ms")


def check_recovery():
    # Change the return path only after observing a successful probe. Waiting
    # for the down event before restoring traffic keeps this deterministic on
    # slow builders, without depending on sleep-based process coordination.
    cmd = [peep, "-json", "-c", "12", "-W", "80ms", "-i", "120ms",
           "-report", "300ms", "-outage", "2", "-recover", "2",
           "-max-loss", "0", hosts[0]]
    if mode == "datagram":
        cmd = ["setpriv", "--bounding-set=-net_raw", *cmd]
    dropped = False
    transitions = []
    intervals = []
    probes = []
    with subprocess.Popen(cmd, stdout=subprocess.PIPE, text=True) as proc:
        try:
            for line in proc.stdout:
                event = json.loads(line)
                if event["type"] == "interval":
                    intervals.append(event["stats"])
                    continue
                if event["type"] == "summary":
                    summary = event
                    continue
                probes.append(event)
                if event["seq"] == 1:
                    assert "rtt_ms" in event, event
                    subprocess.run([*tc, "add", "dev", "isp0", "root",
                                    "netem", "loss", "100%"], check=True)
                    dropped = True
                if "transition" in event:
                    transitions.append(event["transition"])
                    if event["transition"] == "down":
                        subprocess.run([*tc, "del", "dev", "isp0", "root"], check=True)
                        dropped = False
            assert proc.wait(timeout=4) == 1
        finally:
            if dropped:
                subprocess.run([*tc, "del", "dev", "isp0", "root"], check=True)
    assert transitions == ["down", "recovered"], transitions
    assert summary["violations"] == ["loss"], summary
    assert summary["health"]["outages"] == 1 and not summary["health"]["down"]
    assert summary["health"]["total_down_ms"] > 0
    assert sum(s["attempts"] for s in intervals) == len(probes) == 12
    assert sum(s["success"] for s in intervals) == summary["stats"]["success"]
    print(mode, "recovery", transitions, summary["health"], len(intervals), "intervals")


check_recovery()
