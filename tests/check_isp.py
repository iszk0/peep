"""Assertions for the isolated network created by isp-netns.sh."""
import json
import socket
import subprocess
import sys

peep, mode = sys.argv[1:]
routers = ["198.51.100.2", "2001:db8:2::2"]
cases = {
    "203.0.113.1": ("network unreachable", 0),
    "203.0.113.2": ("administratively prohibited", 13),
    "203.0.113.3": ("host unreachable", 1),
    "2001:db8:3::1": ("no route", 0),
    "2001:db8:3::2": ("administratively prohibited", 1),
}
silent = "203.0.113.4"


def check():
    for af, proto in [(socket.AF_INET, socket.IPPROTO_ICMP),
                      (socket.AF_INET6, socket.IPPROTO_ICMPV6)]:
        try:
            socket.socket(af, socket.SOCK_DGRAM, proto).close()
        except PermissionError:
            assert mode == "raw"
        else:
            assert mode == "datagram"
    # Wait for IPv6 neighbor discovery and prove both forwarding paths work.
    for router in routers:
        subprocess.run(["ping", "-n", "-c", "1", "-w", "6", router],
                       check=True, stdout=subprocess.PIPE, timeout=8)
    if mode == "raw":
        for host in cases:
            result = subprocess.run(["ping", "-n", "-c", "1", "-W", "2", host],
                                    capture_output=True, text=True, timeout=4)
            reporter = routers[1] if ":" in host else routers[0]
            assert result.returncode == 1 and f"From {reporter} " in result.stdout, result

    hosts = [*routers, *cases, silent]
    source = "192.0.2.3" if mode == "raw" else "192.0.2.4"
    run_cases([h for h in hosts if ":" not in h], ["-S", source])
    run_cases([h for h in hosts if ":" in h], [])
    run_cases(["2001:db8:3::1"], ["-s", "2000"])


def run_cases(hosts, options):
    result = subprocess.run([peep, "-json", "-c", "1", *options,
                             "-W", "500ms", *hosts],
                            capture_output=True, text=True, timeout=6)
    assert result.returncode == 1, result
    events = [json.loads(line) for line in result.stdout.splitlines()]
    assert len(events) == len(hosts) * 2, events
    for host in hosts:
        event, summary = [e for e in events if e["host"] == host]
        assert event["seq"] == 1, event
        if host in routers:
            assert event["ttl"] == 63 and "rtt_ms" in event, event
        elif host == silent:
            assert event["error"] == "timeout", event
        else:
            reason, code = cases[host]
            source = routers[1] if ":" in host else routers[0]
            expected = f"from {source}: destination unreachable: {reason} (code {code})"
            assert event.get("error") == expected, event
        assert summary["stats"]["attempts"] == 1, summary
        assert summary["stats"]["loss_pct"] == (0 if host in routers else 100), summary
        print(mode, *options, host, event.get("error", "reachable"))


if __name__ == "__main__":
    check()
