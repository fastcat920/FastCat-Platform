package control_test

import (
	"io"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/sdk/client"
)

// Every branch reaches one exit. Only the authorized sessions, successful
// payload bytes and actual dial winner should appear in the panel.
func TestEntranceTelemetry(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-1", "front-a", "front-b")
	_, err := f.db.Exec(ctx, `UPDATE machines SET info='{"ports":["udp/40501"]}' WHERE id='front-b'`)
	must(t, err)
	user := f.device(t)
	_, err = user.Login(ctx, mail, pass, "meter")
	must(t, err)
	pool := savePool(t, f, api.FrontPool{Name: "入口流量", Strategy: "failover", Members: []api.FrontMember{{Machine: "front-a", Weight: 1}, {Machine: "front-b", Weight: 1}}})
	p := previewRoute(t, f, api.RouteInput{Key: "entrance-traffic-0001", Mode: "forward", Name: "双入口", Pool: pool.ID, Exit: "exit-1", Rate: 20000, Plans: []string{"test"}})
	stage(t, f, p)
	activation(t, f, hosts, p)
	path := "/v1/admin/routes/traffic"
	op, _ := f.staffAccount(t, "entryops", "ops")
	desk, _ := f.staffAccount(t, "entrydesk", "support")
	expect(t, desk.Do(ctx, "GET", path, nil, nil) != nil, "customer support could read entrance traffic")
	totals := func() []api.EntryTraffic {
		var rows []api.EntryTraffic
		must(t, op.Do(ctx, "GET", path, nil, &rows))
		return rows
	}
	expect(t, len(totals()) == 0, "deployment self-check counted as traffic")
	nw, err := user.Network(ctx)
	must(t, err)
	roots, err := client.Trust(nw.Trust).Pool()
	must(t, err)
	var line api.Line
	for _, l := range nw.Lines {
		if l.ID == p.Line {
			line = l
		}
	}
	expect(t, line.Entrances != nil, "missing spare")
	target, _ := echo(t)
	for i, s := range []string{"a", "second"} {
		if i == 1 {
			line.Address = "127.0.0.1:1"
		}
		sel, err := user.Choose(ctx, []api.Line{line}, roots, "", 3*time.Second)
		must(t, err)
		defer sel.Close()
		expect(t, sel.Line.Address == p.Nodes[i].Address, "unexpected entry")
		stream, err := protocol.Open(ctx, sel.Conn, "tcp", target)
		must(t, err)
		stream.SetDeadline(time.Now().Add(2 * time.Second))
		_, err = stream.Write([]byte(s))
		must(t, err)
		b := make([]byte, len(s))
		_, err = io.ReadFull(stream, b)
		must(t, err)
		expect(t, string(b) == s, "wrong bytes")
		stream.Close()
	}
	eventually(t, 12*time.Second, func() bool {
		var stats api.ServiceStats
		must(t, f.db.QueryRow(ctx, "SELECT runtime FROM agent_status WHERE agent_id=$1", p.Nodes[2].ID).Scan(&stats))
		if stats.Sessions == nil || len(*stats.Sessions) != 2 || stats.Active != 2 {
			return false
		}
		for i, v := range *stats.Sessions {
			expect(t, v.Active == 1 && v.RTT >= 1 && v.ID == p.Nodes[i].ID, "wrong session %+v", v)
		}
		return len(totals()) == 2
	})
	rows := totals()
	for i, n := range []int64{1, 6} {
		expect(t, rows[i].Machine == p.Nodes[i].Machine && rows[i].Line == p.Line && rows[i].Up == n && rows[i].Down == n, "wrong bytes %+v", rows)
	}
	var raw, billed int64
	must(t, f.db.QueryRow(ctx, "SELECT sum(up+down),sum(billed) FROM usage_batches").Scan(&raw, &billed))
	expect(t, raw == 14 && billed == 28, "bad billing %d %d", raw, billed)
	_, err = f.db.Exec(ctx, "UPDATE usage_batches SET received_at=now()-interval '25 hours'")
	must(t, err)
	expect(t, len(totals()) == 0, "expired batch included")
}
