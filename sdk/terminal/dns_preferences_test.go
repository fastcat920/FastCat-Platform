package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/network/protocol"
	"golang.org/x/net/dns/dnsmessage"
)

func TestDNSProfilesAndUndo(t *testing.T) {
	m := new(Engine)
	initial := m.sess.Tools.dnsPreferences(false)
	if initial["dnsMode"] != "fake-ip" || initial["dnsDisabled"] != true || initial["proxyDNS"] == "" || m.sess.Tools.DNS != "" {
		t.Fatal(initial)
	}
	if m.sess.Tools.realLookup(nil) != nil || m.sess.Tools.entryLookup() != nil {
		t.Fatal("opening editor changed defaults")
	}
	apply := func(body string, ok bool) {
		t.Helper()
		before := m.sess.Tools
		_, err := m.changeTools([]byte(body))
		if ok != (err == nil) || !ok && !m.sess.Tools.sameDNS(before) {
			t.Fatal(body, err)
		}
	}
	apply(`{"action":"dns","dns":"8.8.8.8","proxyDNS":"1.1.1.1","dnsMode":"redir-host","bootstrap":"9.9.9.9"}`, true)
	active := m.sess.Tools
	if m.c.EntryDNS == nil || active.realLookup(nil) == nil {
		t.Fatal("override inactive")
	}
	apply(`{"action":"dns","dns":"8.8.8.8","dnsMode":"unknown"}`, false)
	apply(`{"action":"dns","dns":"8.8.8.8","proxyDNS":"https://127.0.0.1/dns-query"}`, false)
	apply(`{"action":"dns","dns":"8.8.8.8","proxyDNS":"100.69.0.2"}`, false)
	apply(`{"action":"dns","proxyDNS":"1.1.1.1"}`, false)
	check, e := checkResolvers([]byte(`{"dns":"8.8.8.8","proxyDNS":"1.1.1.1,bad"}`))
	if e != nil || check.(map[string]any)["index"] != 2 || check.(map[string]any)["field"] != "proxyDNS" {
		t.Fatal(check, e)
	}
	initial["action"] = "dns"
	payload, _ := json.Marshal(initial)
	apply(string(payload), true)
	if m.c.EntryDNS != nil || m.sess.Tools.realLookup(nil) != nil {
		t.Fatal("disabled override still routed traffic")
	}
	m.installTools(*m.previousTools)
	if !m.sess.Tools.sameDNS(active) || m.c.EntryDNS == nil {
		t.Fatal("undo lost entry resolver")
	}
	apply(`{"action":"dns","dns":"1.1.1.1"}`, true)
	if m.sess.Tools.dnsPreferences(false)["proxyDNS"] != "" || m.c.EntryDNS != nil || m.sess.Tools.realLookup(nil) != nil {
		t.Fatal("changed a legacy DNS preference")
	}
}

func TestDNSFamilyFallbackAndTunnel(t *testing.T) {
	var failed, good atomic.Int32
	dial := func(ctx context.Context, network, target string) (net.Conn, error) {
		if target == "192.0.2.1:53" {
			failed.Add(1)
			return nil, errors.New("first endpoint unavailable")
		}
		if network != "tcp" || target != "192.0.2.2:53" {
			t.Errorf("unexpected endpoint %s %s", network, target)
			return nil, invalid
		}
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			var data [2048]byte
			n, e := protocol.ReadPacket(b, data[:])
			var q dnsmessage.Message
			if e != nil || q.Unpack(data[:n]) != nil || len(q.Questions) != 1 {
				return
			}
			question := q.Questions[0]
			if question.Name.String() != "member.example." {
				return
			}
			q.Response = true
			q.Additionals = nil
			var body dnsmessage.ResourceBody
			if question.Type == dnsmessage.TypeA {
				body = &dnsmessage.AResource{A: [4]byte{203, 0, 113, 7}}
			} else {
				body = &dnsmessage.AAAAResource{AAAA: netip.MustParseAddr("2001:db8::1").As16()}
			}
			q.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: question.Name, Class: question.Class, Type: question.Type, TTL: 30}, Body: body}}
			answer, err := q.Pack()
			if err == nil {
				good.Add(1)
				_ = protocol.WritePacket(b, answer)
			}
		}()
		return a, nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	settings := toolSettings{DNS: "192.0.2.1", Fallback: "192.0.2.2", ProxyDNS: "198.51.100.7", DNSMode: "redir-host"}
	for family, want := range map[string]string{"ip4": "203.0.113.7", "ip6": "2001:db8::1"} {
		ips, err := settings.resolveIPs(ctx, dial, "member.example", family)
		if err != nil || len(ips) != 1 || ips[0].String() != want {
			t.Fatal(family, ips, err)
		}
	}
	if failed.Load() < 2 || good.Load() != 2 {
		t.Fatal(failed.Load(), good.Load())
	}
	// An unavailable tunnel must not fall through to the entry resolver.
	if _, err := settings.realLookup(nil)(ctx, "member.example", false); err == nil {
		t.Fatal("missing transport accepted")
	}
}
