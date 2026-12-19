#!/usr/bin/env bash
# All links, routes and sysctls live inside disposable namespaces. When PID 1
# exits, Linux terminates both router processes and releases the topology.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -f "$tmp/trace" "$tmp/peep" "$tmp/resources"; rmdir "$tmp"' EXIT
go build -o "$tmp/peep" .
if [[ ${STRESS:-0} == 1 ]]; then
  go build -tags peepstress -o "$tmp/trace" .
  go test -c -o "$tmp/resources" .
fi
unshare --user --map-root-user --net --mount --pid --fork --kill-child --mount-proc \
  bash -euo pipefail -s -- "$tmp/peep" <<'LAB'
export LC_ALL=C
peep=$1
unshare --net sleep infinity &
gateway=$!
unshare --net sleep infinity &
isp=$!
for pid in "$gateway" "$isp"; do
  for i in {1..100}; do
    kill -0 "$pid"
    if [[ /proc/$pid/ns/net -ef /proc/self/ns/net ]]; then sleep .01; else break; fi
  done
  [[ ! /proc/$pid/ns/net -ef /proc/self/ns/net ]]
done
gw() { nsenter -t "$gateway" -n -- "$@"; }
upstream() { nsenter -t "$isp" -n -- "$@"; }

# client --- gateway --- ISP (no further uplink)
ip link add client0 type veth peer name lan0 netns "$gateway"
ip link add wan0 type veth peer name isp0 netns "$isp"
ip link set wan0 netns "$gateway"
for router in gw upstream; do
  "$router" ip link set lo up
  "$router" sysctl -q -w net.ipv4.ip_forward=1 net.ipv6.conf.all.forwarding=1
done
ip link set lo up
ip addr add 192.0.2.2/24 dev client0
# Separate client addresses keep the kernel's per-source route error
# budget independent for each round of comparisons.
for suffix in 3 4; do ip addr add "192.0.2.$suffix/24" dev client0; done
ip -6 addr add 2001:db8:1::2/64 dev client0 nodad
gw ip addr add 192.0.2.1/24 dev lan0
gw ip -6 addr add 2001:db8:1::1/64 dev lan0 nodad
gw ip addr add 198.51.100.1/24 dev wan0
gw ip -6 addr add 2001:db8:2::1/64 dev wan0 nodad
upstream ip addr add 198.51.100.2/24 dev isp0
upstream ip -6 addr add 2001:db8:2::2/64 dev isp0 nodad
ip link set client0 up
gw ip link set lan0 up
gw ip link set wan0 up
upstream ip link set isp0 up
ip route add default via 192.0.2.1
ip -6 route add default via 2001:db8:1::1
gw ip route add default via 198.51.100.2
gw ip -6 route add default via 2001:db8:2::2
upstream ip route add 192.0.2.0/24 via 198.51.100.1
upstream ip -6 route add 2001:db8:1::/64 via 2001:db8:2::1
# Avoid rate limiting between independent test cases in this lab only.
upstream sysctl -q -w net.ipv4.icmp_ratelimit=0 net.ipv6.icmp.ratelimit=0
upstream ip route add prohibit 203.0.113.2/32
upstream ip -6 route add prohibit 2001:db8:3::2/128
upstream ip route add unreachable 203.0.113.3/32
upstream ip route add blackhole 203.0.113.4/32
stress() {
  if [[ ${STRESS:-0} != 1 ]]; then return; fi
  upstream tc qdisc add dev isp0 root netem delay 65ms 35ms loss 12% duplicate 25% reorder 30% seed 714
  [[ ${TRIALS:-1} =~ ^[1-9][0-9]*$ ]] || { echo "TRIALS must be positive" >&2; exit 2; }
  for ((trial=1; trial<=${TRIALS:-1}; trial++)); do
    python3 -I tests/stress_netem.py "${peep%/*}/trace" "$1"
  done
  STRESS_LAB=1 "${peep%/*}/resources" -test.run '^TestStressResources$' -test.v -test.timeout 60s
  upstream tc qdisc del dev isp0 root
}
if [[ ${STRESS:-0} == 1 ]]; then
  # Bind 64 addresses per family to the upstream router's loopback.
  for n in {1..64}; do
    echo "addr add 198.18.1.$n/32 dev lo"
    echo "addr add 2001:db8:4::$n/128 dev lo nodad"
  done | upstream ip -batch -
fi
# Test the raw fallback before granting access to Linux ping sockets.
python3 -I tests/check_isp.py "$peep" raw
if [[ ${NETEM:-0} == 1 ]]; then python3 -I tests/check_netem.py "$peep" raw "$isp"; fi
stress raw
sysctl -q -w 'net.ipv4.ping_group_range=0 0'
setpriv --bounding-set=-net_raw python3 -I tests/check_isp.py "$peep" datagram
if [[ ${NETEM:-0} == 1 ]]; then python3 -I tests/check_netem.py "$peep" datagram "$isp"; fi
stress datagram
LAB
