package probe

import (
	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"testing"
)

func TestMatch(t *testing.T) {
	for _, reply := range []icmp.Type{ipv4.ICMPTypeEchoReply, ipv6.ICMPTypeEchoReply} {
		s := Session{reply: reply, raw: true}
		want := icmp.Echo{ID: 7, Seq: 11, Data: []byte("unique probe")}
		packet, err := (&icmp.Message{Type: reply, Body: &want}).Marshal(nil)
		if err != nil {
			t.Fatal(err)
		}
		if !s.matches(packet, &want) {
			t.Fatal("missing reply")
		}
		for i := range packet {
			if s.matches(packet[:i], &want) {
				t.Fatal("truncated")
			}
		}
		want.ID++
		if s.matches(packet, &want) {
			t.Fatal("wrong raw ID")
		}
		s.raw = false
		if !s.matches(packet, &want) {
			t.Fatal("rewritten ID")
		}
		want.Seq++
		if s.matches(packet, &want) {
			t.Fatal("wrong sequence")
		}
		want.Seq--
		packet[len(packet)-1] ^= 1
		if s.matches(packet, &want) {
			t.Fatal("wrong payload")
		}
	}
}
