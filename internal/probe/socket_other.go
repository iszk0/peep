//go:build !linux

package probe

import (
	"fmt"
	"golang.org/x/net/icmp"
)

func (s *Session) listen(c Config, bind, udp, raw string) error {
	if c.Device != "" || c.DF {
		return fmt.Errorf("-I, -df and -mtu require Linux")
	}
	conn, err := icmp.ListenPacket(raw, bind)
	if err == nil {
		s.raw = true
	} else {
		conn, err = icmp.ListenPacket(udp, bind)
	}
	if err != nil {
		return err
	}
	s.conn = conn
	s.v4 = conn.IPv4PacketConn()
	s.v6 = conn.IPv6PacketConn()
	return nil
}
func (s *Session) queued([]byte, bool) (error, bool) { return nil, false }
