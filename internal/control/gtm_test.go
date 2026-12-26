package control_test

import (
	"context"
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"golang.org/x/net/dns/dnsmessage"
	"net"
	"strings"
	"testing"
	"time"
)

func TestGTMCommonListener(t *testing.T) {
	ctx := t.Context()
	f, _ := routeFixture(t, "exit-1", "front-a", "front-b")
	_, err := f.db.Exec(ctx, `UPDATE machines SET info='{"ports":["udp/40501"]}' WHERE id='front-b'`)
	must(t, err)
	pool := savePool(t, f, api.FrontPool{Name: "调度组", Strategy: "least", Members: []api.FrontMember{{Machine: "front-a", Weight: 3}, {Machine: "front-b", Weight: 1}}})
	in := api.RouteInput{Key: "gtm-common-port-01", Mode: "forward", Pool: pool.ID, Exit: "exit-1", Name: "统一入口", Rate: 10000, Plans: []string{"test"}, Delivery: "hybrid", GTMDomain: "My.Example.invalid."}
	p := previewRoute(t, f, in)
	expect(t, p.Nodes[0].Port == 40502 && p.Nodes[1].Port == 40502 && p.Input.GTMDomain == "my.example.invalid", "port mismatch %+v", p)
	for _, host := range []string{"", "192.0.2.1", "https://sg.example.invalid", "corp.example.invalid:443", "a..b", "*.example.invalid"} {
		bad := in
		bad.GTMDomain = host
		expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", bad, nil) != nil, "invalid GTM %s", host)
	}
	in.ManagedDNS = true
	in.GTMDomain = ""
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", in, nil) != nil, "managed DNS enabled without zone")
	f.svc.GTMZone = "edge.example.invalid"
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", in, nil) != nil, "nonpublic GTM targets")
	_, err = f.db.Exec(ctx, `UPDATE machines SET address=CASE id WHEN 'front-a' THEN '192.0.2.1' ELSE '192.0.2.2' END WHERE id LIKE 'front-%'`)
	must(t, err)
	managed := previewRoute(t, f, in)
	expect(t, managed.Input.GTMDomain == managed.Line+".edge.example.invalid", "bad automatic hostname")
}

func TestGTMDelivery(t *testing.T) {
	for _, mode := range []string{"gtm", "hybrid"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			f, hosts := routeFixture(t, "front-a", "exit-1")
			in := api.RouteInput{Key: "gtm-dispatch-0001", Mode: "forward", Front: "front-a", Exit: "exit-1", Name: "域名下发", Rate: 10000, Plans: []string{"test"}, Delivery: mode, GTMDomain: "unit.example.invalid"}
			p := previewRoute(t, f, in)
			stage(t, f, p)
			// Use the local hosts file for this isolated DNS/QUIC check only.
			_, err := f.db.Exec(ctx, `UPDATE route_jobs SET plan=jsonb_set(plan,'{input,gtm_domain}','"localhost"') WHERE id=$1`, p.Input.Key)
			must(t, err)
			activation(t, f, hosts, p)
			user := f.device(t)
			_, err = user.Login(ctx, mail, pass, "gtm")
			must(t, err)
			n, err := user.Network(ctx)
			must(t, err)
			var l api.Line
			for _, line := range n.Lines {
				if line.ID == p.Line {
					l = line
				}
			}
			expect(t, strings.HasPrefix(l.Address, "localhost:"), "bad public endpoint %+v", l)
			g, err := user.Grant(ctx, p.Line)
			must(t, err)
			if mode == "gtm" {
				expect(t, l.Entrances == nil && len(g.Via) == 0, "revealed private ingress list")
			} else {
				expect(t, l.Entrances != nil && !l.Entrances.Race && len(l.Entrances.Fallback) == 1 && l.Entrances.Fallback[0] == p.Nodes[0].Address && len(g.Via) == 1, "missing fallback %+v", l)
			}
			echoLine(t, user, p.Line)
			if mode == "hybrid" {
				roots, err := client.Trust(n.Trust).Pool()
				must(t, err)
				l.Address = "127.0.0.1:0"
				conn, err := user.Connect(ctx, l, roots)
				must(t, err)
				target, _ := echo(t)
				roundtrip(t, conn, target, false)
				conn.CloseWithError(0, "done")
				eventually(t, 8*time.Second, func() bool {
					var ok bool
					must(t, f.db.QueryRow(ctx, `SELECT EXISTS(SELECT FROM usage_batches WHERE entrance=$1 AND billed>0)`, p.Nodes[0].ID).Scan(&ok))
					return ok
				})
			}
			var report api.RouteReport
			must(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/"+p.Input.Key+"/diagnose", struct{}{}, &report))
			expect(t, report.Domain != nil && report.Domain.State == "ok" && report.Domain.Checks[3].State == "ok", "missing DNS report %+v", report.Domain)
			eventually(t, 5*time.Second, func() bool {
				var ok bool
				must(t, f.db.QueryRow(ctx, `SELECT EXISTS(SELECT FROM usage_batches u JOIN grants g ON g.id=u.grant_id WHERE g.line_id=$1 AND u.billed=4 AND u.entrance='')`, p.Line).Scan(&ok))
				return ok
			})
		})
	}
}

func TestGTMHealthPublication(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f, hosts := routeFixture(t, "exit-1", "front-a", "front-b")
	_, err := f.db.Exec(ctx, `UPDATE machines SET info='{"ports":["udp/40501"]}' WHERE id='front-b'`)
	must(t, err)
	p := previewRoute(t, f, api.RouteInput{Key: "managed-health-01", Mode: "forward", Exit: "exit-1", Name: "健康入口", Rate: 10000, Plans: []string{"test"}, Fronts: []api.FrontMember{{Machine: "front-a", Weight: 2}, {Machine: "front-b", Weight: 1}}, FrontStrategy: "least"})
	stage(t, f, p)
	activation(t, f, hosts, p)
	user := f.device(t)
	_, err = user.Login(ctx, mail, pass, "health")
	must(t, err)
	_, err = f.db.Exec(ctx, `UPDATE agent_status SET runtime=jsonb_set(coalesce(runtime,'{}'),'{active}',to_jsonb((CASE WHEN agent_id=$1 THEN 3 ELSE 2 END)::int)) WHERE agent_id IN ($1,$2)`, p.Nodes[0].ID, p.Nodes[1].ID)
	must(t, err)
	first, err := user.Network(ctx)
	must(t, err)
	for _, line := range first.Lines {
		if line.ID == p.Line {
			expect(t, line.Address == p.Nodes[0].Address, "ignores load divided by weight")
		}
	}
	_, err = f.db.Exec(ctx, `UPDATE agent_status SET runtime=jsonb_set(runtime,'{active}','20') WHERE agent_id=$1`, p.Nodes[0].ID)
	must(t, err)
	next, changed, err := user.NetworkIfChanged(ctx, first.Version)
	must(t, err)
	expect(t, changed, "load change did not update ordering")
	for _, line := range next.Lines {
		if line.ID == p.Line {
			expect(t, line.Address == p.Nodes[1].Address, "did not favor underloaded server")
		}
	}
	// Use documentation-only addresses after the real loopback handshake.
	// The DNS fixture must never send QUIC packets to these records.
	zone := "node.example.invalid"
	domain := p.Line + "." + zone
	// Simulate an inventory edit that has not passed deployment checks.
	// Only the activated plan may supply addresses to DNS.
	_, err = f.db.Exec(ctx, `UPDATE machines SET address='192.0.2.77' WHERE id='front-a'`)
	must(t, err)
	_, err = f.db.Exec(ctx, `UPDATE route_jobs SET plan=jsonb_set(jsonb_set(jsonb_set(plan,'{input}',
		(plan->'input')||jsonb_build_object('delivery','gtm','managed_dns',true,'gtm_domain',$2::text)),
		'{nodes,0,address}',to_jsonb('192.0.2.1:40501'::text)),
		'{nodes,1,address}',to_jsonb('192.0.2.2:40501'::text)) WHERE id=$1`, p.Input.Key, domain)
	must(t, err)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	addr := listener.Addr().String()
	listener.Close()
	must(t, f.svc.StartGTM(ctx, addr, zone, "ns.example.invalid"))
	query := func() (string, bool) {
		c, err := net.DialTimeout("udp", addr, time.Second)
		if err != nil {
			return "", false
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(time.Second))
		q := dnsmessage.Message{Header: dnsmessage.Header{ID: 45}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(domain + "."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
		req, err := q.Pack()
		must(t, err)
		if _, err = c.Write(req); err != nil {
			return "", false
		}
		buf := make([]byte, 512)
		n, err := c.Read(buf)
		if err != nil {
			return "", false
		}
		var res dnsmessage.Message
		must(t, res.Unpack(buf[:n]))
		if res.RCode == dnsmessage.RCodeNameError {
			return "", true
		}
		if len(res.Answers) != 1 {
			return "", false
		}
		ip := res.Answers[0].Body.(*dnsmessage.AResource).A
		return net.IP(ip[:]).String(), true
	}
	for i, want := range []string{"192.0.2.2", "192.0.2.1", ""} {
		if i > 0 {
			_, err = f.db.Exec(ctx, "UPDATE machines SET seen=now()-interval '1 hour' WHERE id=$1", p.Nodes[2-i].Machine)
			must(t, err)
		}
		eventually(t, 8*time.Second, func() bool { ip, ok := query(); return ok && ip == want })
	}
}
