package gtm

import (
	"context"
	"golang.org/x/net/dns/dnsmessage"
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestDelegation(t *testing.T) {
	fresh := true
	s, e := Listen("127.0.0.1:0", "edge.example.invalid", []string{"ns.example.invalid"}, func(name string, v6 bool, salt uint16) (netip.Addr, bool, bool) {
		if name != "sg.edge.example.invalid" {
			return netip.Addr{}, false, fresh
		}
		if v6 {
			return netip.MustParseAddr("2001:db8::8"), true, fresh
		}
		return netip.MustParseAddr("192.0.2.3"), true, fresh
	})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	ask := func(name string, typ dnsmessage.Type) dnsmessage.Message {
		t.Helper()
		q := dnsmessage.Message{Header: dnsmessage.Header{ID: 42, RecursionDesired: true}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name + "."), Type: typ, Class: dnsmessage.ClassINET}}}
		raw, err := q.Pack()
		if err != nil {
			t.Fatal(err)
		}
		var resp dnsmessage.Message
		if err = resp.Unpack(s.reply(raw, false)); err != nil {
			t.Fatal(err)
		}
		if resp.RecursionAvailable || resp.ID != 42 || !resp.Response {
			t.Fatal("flags")
		}
		return resp
	}
	if m := ask("other.invalid", dnsmessage.TypeA); m.RCode != dnsmessage.RCodeRefused || m.Authoritative {
		t.Fatal("answered unrelated zone")
	}
	if m := ask("none.edge.example.invalid", dnsmessage.TypeA); m.RCode != dnsmessage.RCodeNameError || len(m.Authorities) != 1 {
		t.Fatal("bad negative")
	}
	for _, typ := range []dnsmessage.Type{dnsmessage.TypeNS, dnsmessage.TypeSOA} {
		if m := ask("edge.example.invalid", typ); len(m.Answers) != 1 || !m.Authoritative {
			t.Fatal(m)
		}
	}
	fresh = false
	if m := ask("sg.edge.example.invalid", dnsmessage.TypeA); m.RCode != dnsmessage.RCodeServerFailure {
		t.Fatal("expired data")
	}
	fresh = true
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	for _, proto := range []string{"udp", "tcp"} {
		conn, err := net.DialTimeout(proto, s.Addr(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		conn.SetDeadline(time.Now().Add(time.Second))
		q := dnsmessage.Message{Header: dnsmessage.Header{ID: 43}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("SG.Edge.example.invalid."), Type: dnsmessage.TypeAAAA, Class: dnsmessage.ClassINET}}}
		packet, _ := q.Pack()
		if proto == "tcp" {
			packet = append([]byte{0, byte(len(packet))}, packet...)
		}
		if _, err = conn.Write(packet); err != nil {
			t.Fatal(err)
		}
		var buf [514]byte
		n, err := conn.Read(buf[:])
		if err != nil {
			t.Fatal(err)
		}
		data := buf[:n]
		if proto == "tcp" {
			for n < 2 || n < int(buf[1])+2 {
				read, err := conn.Read(buf[n:])
				if err != nil {
					t.Fatal(err)
				}
				n += read
			}
			data = buf[2:n]
		}
		conn.Close()
		var answer dnsmessage.Message
		if err = answer.Unpack(data); err != nil || len(answer.Answers) != 1 || answer.Answers[0].Header.TTL != TTL {
			t.Fatalf("bad %s response: %v, %+v", proto, err, answer)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func FuzzGTMQuestion(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4})
	s := Server{zone: "edge.example.invalid.", lookup: func(string, bool, uint16) (netip.Addr, bool, bool) { return netip.Addr{}, false, true }, ns: []dnsmessage.Name{dnsmessage.MustNewName("ns.example.invalid.")}}
	f.Fuzz(func(t *testing.T, b []byte) {
		if out := s.reply(b, false); len(out) > 512 {
			t.Fatal("oversize")
		}
	})
}
