// Package probe opens a single-target session. Calls are sequential.
package probe

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

type Config struct {
	Family, Device, Source string
	TTL                    int
	DF                     bool
	Port, Size             int
}

// Keep full sequence numbers to distinguish reordering from 16-bit wire wrap.
type sentProbe struct {
	seq, size int
	token     [16]byte
	received  bool
}

type Session struct {
	trace                     receiveTrace
	Address                   string
	conn                      net.PacketConn
	fd                        syscall.RawConn
	ip                        netip.Addr
	v4                        *ipv4.PacketConn
	v6                        *ipv6.PacketConn
	id                        int
	TTL, Duplicates           int
	recent                    [128]sentProbe
	Late, OutOfOrder, highest int
	buf                       []byte
	dest                      net.Addr
	request, reply            icmp.Type
	raw                       bool
	data                      []byte
}

func Open(ctx context.Context, host string, c Config) (*Session, error) {
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip"+c.Family, host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("no matching address")
	}
	ip := ips[0].Unmap()
	if ip.IsUnspecified() || ip.IsMulticast() {
		return nil, fmt.Errorf("expected a unicast address")
	}
	if ip.Is6() && ip.IsLinkLocalUnicast() && ip.Zone() == "" && c.Device != "" {
		ip = ip.WithZone(c.Device)
	}
	s := &Session{Address: ip.String(), ip: ip}
	if c.Port != 0 {
		s.Address = net.JoinHostPort(s.Address, strconv.Itoa(c.Port))
		return s, nil
	}
	udp, raw, bind := "udp4", "ip4:icmp", "0.0.0.0"
	s.request, s.reply = ipv4.ICMPTypeEcho, ipv4.ICMPTypeEchoReply
	if ip.Is6() {
		udp, raw, bind = "udp6", "ip6:ipv6-icmp", "::"
		s.request, s.reply = ipv6.ICMPTypeEchoRequest, ipv6.ICMPTypeEchoReply
	}
	if c.Source != "" {
		bind = c.Source
	}
	if c.Size < 16 || c.Size > 65507 {
		return nil, fmt.Errorf("invalid payload size")
	}
	s.Resize(c.Size)
	if err = s.listen(c, bind, udp, raw); err != nil {
		s.Close()
		return nil, err
	}
	var id [2]byte
	rand.Read(id[:])
	s.id = int(binary.BigEndian.Uint16(id[:]))
	if s.raw {
		s.dest = &net.IPAddr{IP: ip.AsSlice(), Zone: ip.Zone()}
	} else {
		s.dest = net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, 0))
		if local, ok := s.conn.LocalAddr().(*net.UDPAddr); ok {
			s.id = local.Port
		}
	}
	if ip.Is6() {
		if s.v6 == nil {
			s.v6 = ipv6.NewPacketConn(s.conn)
		}
		err = s.v6.SetControlMessage(ipv6.FlagHopLimit, true)
		if err == nil && c.TTL > 0 {
			err = s.v6.SetHopLimit(c.TTL)
		}
	} else {
		if s.v4 == nil {
			s.v4 = ipv4.NewPacketConn(s.conn)
		}
		err = s.v4.SetControlMessage(ipv4.FlagTTL, true)
		if err == nil && c.TTL > 0 {
			err = s.v4.SetTTL(c.TTL)
		}
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Session) Close() {
	if s.conn != nil {
		s.conn.Close()
		s.trace.finish(s.Address)
	}
}

func (s *Session) Ping(ctx context.Context, seq int) (time.Duration, error) {
	s.TTL = 0
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if s.conn == nil {
		start := time.Now()
		conn, err := new(net.Dialer).DialContext(ctx, "tcp", s.Address)
		elapsed := time.Since(start)
		if err == nil {
			conn.Close()
		}
		return elapsed, err
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return 0, fmt.Errorf("missing probe deadline")
	}
	if err := s.conn.SetDeadline(deadline); err != nil {
		return 0, err
	}
	// Wait for any cancellation callback before reusing the socket.
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { s.conn.SetDeadline(time.Now()); close(done) })
	defer func() {
		if !stop() {
			<-done
		}
	}()
	rand.Read(s.data[:16])
	echo := &icmp.Echo{ID: s.id, Seq: seq & 65535, Data: s.data}
	packet, err := (&icmp.Message{Type: s.request, Body: echo}).Marshal(nil)
	if err != nil {
		return 0, err
	}
	buf := s.buf
	start := time.Now()
	// A late error for a previous sequence can prevent the next send.
	// Retry only when the kernel rejected the write and quoted an old probe.
	for retry := false; ; retry = true {
		if _, err = s.conn.WriteTo(packet, s.dest); err == nil {
			s.recent[seq%len(s.recent)] = sentProbe{seq: seq, size: len(s.data), token: [16]byte(s.data[:16])}
			break
		}
		e, stale := s.queued(packet, errors.Is(err, syscall.EMSGSIZE))
		if e != nil {
			return 0, e
		}
		if errors.Is(err, syscall.EMSGSIZE) {
			return 0, &TooBig{}
		}
		if stale && !retry && ctx.Err() == nil {
			continue
		}
		return 0, err
	}
	for {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		n, ttl, peer, err := s.read()
		elapsed := time.Since(start)
		if err != nil {
			e, stale := s.queued(packet, false)
			if e != nil {
				return 0, e
			}
			if stale {
				continue
			}
			return 0, err
		}
		if s.raw {
			if e := quotedError(buf[:n], packet, s.ip); e != nil {
				return 0, fmt.Errorf("from %s: %w", peer, e)
			}
		}
		if !s.samePeer(peer) {
			continue
		}
		s.trace.record(buf[:n])
		if s.matches(buf[:n], echo) {
			s.TTL = ttl
			s.recent[seq%len(s.recent)].received = true
			s.highest = seq
			return elapsed, nil
		}
		s.previousReply(buf[:n])
	}
}

// A raw socket can receive every target's ICMP traffic. Compare binary
// addresses without formatting a pair of strings for every unrelated reply.
func (s *Session) samePeer(peer net.Addr) bool {
	switch from := peer.(type) {
	case *net.IPAddr:
		to, ok := s.dest.(*net.IPAddr)
		return ok && from.Zone == to.Zone && from.IP.Equal(to.IP)
	case *net.UDPAddr:
		to, ok := s.dest.(*net.UDPAddr)
		return ok && from.Port == to.Port && from.Zone == to.Zone && from.IP.Equal(to.IP)
	default:
		return false
	}
}

func (s *Session) read() (int, int, net.Addr, error) {
	ttl := 0
	if s.ip.Is6() {
		n, cm, peer, err := s.v6.ReadFrom(s.buf)
		if cm != nil {
			ttl = cm.HopLimit
		}
		return n, ttl, peer, err
	}
	n, cm, peer, err := s.v4.ReadFrom(s.buf)
	if cm != nil {
		ttl = cm.TTL
	}
	return n, ttl, peer, err
}

func (s *Session) previousReply(packet []byte) {
	if len(packet) < 24 {
		return
	}
	m, err := icmp.ParseMessage(s.reply.Protocol(), packet)
	if err != nil || m.Type != s.reply || m.Code != 0 {
		return
	}
	e, ok := m.Body.(*icmp.Echo)
	if !ok || len(e.Data) < 16 || s.raw && e.ID != s.id {
		return
	}
	i := e.Seq % len(s.recent)
	sent := &s.recent[i]
	if sent.seq == 0 || sent.seq&65535 != e.Seq || sent.size != len(e.Data) || sent.token != [16]byte(e.Data[:16]) {
		return
	}
	if sent.received {
		s.Duplicates++
		return
	}
	// Late replies remain deadline misses. Count the first copy once, then
	// classify any further copies as duplicates, regardless of arrival order.
	sent.received = true
	s.Late++
	if sent.seq < s.highest {
		s.OutOfOrder++
	}
	s.highest = max(s.highest, sent.seq)
}

// Drain observes late replies without extending the overall run deadline.
func (s *Session) Drain(ctx context.Context, linger time.Duration) {
	if s.conn == nil || ctx.Err() != nil || linger <= 0 {
		return
	}
	if s.conn.SetReadDeadline(time.Now().Add(linger)) != nil {
		return
	}
	stop := context.AfterFunc(ctx, func() { s.conn.SetReadDeadline(time.Now()) })
	defer stop()
	for ctx.Err() == nil {
		n, _, peer, err := s.read()
		if err != nil {
			return
		}
		if s.samePeer(peer) {
			s.trace.record(s.buf[:n])
			s.previousReply(s.buf[:n])
		}
	}
}

func (s *Session) matches(packet []byte, want *icmp.Echo) bool {
	m, err := icmp.ParseMessage(s.reply.Protocol(), packet)
	if err != nil || m.Type != s.reply || m.Code != 0 {
		return false
	}
	got, ok := m.Body.(*icmp.Echo)
	// Datagram sockets may rewrite the ID. The random payload identifies this attempt.
	return ok && (!s.raw || got.ID == want.ID) && got.Seq == want.Seq && bytes.Equal(got.Data, want.Data)
}
