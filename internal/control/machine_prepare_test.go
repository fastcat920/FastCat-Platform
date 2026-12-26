package control_test

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/service"
	"fastcat.local/platform/sdk/client"
	"testing"
)

func TestPrepareMachine(t *testing.T) {
	f := machineLab(t)
	ctx := t.Context()
	var pool api.FrontPool
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/front-pools/save", api.FrontPool{Name: "east", Strategy: "auto"}, &pool))
	in := map[string]any{"name": "edge", "address": "edge.example.invalid", "pool": pool.ID, "disabled": true}
	var draft map[string]any
	const path = "/v1/admin/machines/"
	must(t, f.admin.Do(ctx, "POST", path+"prepare", in, &draft))
	expect(t, f.admin.Do(ctx, "POST", path+"prepare", in, nil) != nil, "duplicate draft")
	var list []api.Machine
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/machines", nil, &list))
	var m api.Machine
	for _, h := range list {
		if h.ID == draft["id"] {
			m = h
		}
	}
	expect(t, m.Prepared && m.InitiallyDisabled && m.InitialPool == pool.ID, "lost options")
	var ticket api.MachineTicket
	invite := func() { must(t, f.admin.Do(ctx, "POST", path+"invite", m.MachineInput, &ticket)) }
	invite()
	m.PendingUntil = ticket.Expires
	in["previous"] = m
	in["address"] = "replacement.example.invalid"
	must(t, f.admin.Do(ctx, "POST", path+"prepare", in, nil))
	remote := client.Client{HTTP: f.admin.HTTP, Base: f.admin.Base}
	expect(t, service.Bind(ctx, remote, t.TempDir(), ticket.Token) != nil, "old token used after edit")
	m.Address = "replacement.example.invalid"
	invite()
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/enrollments/"+m.ID+"/cancel", map[string]string{"code": ticket.Token}, nil))
	invite()
	must(t, service.Bind(ctx, client.Client{HTTP: f.admin.HTTP, Base: f.admin.Base}, t.TempDir(), ticket.Token))
	var groups []api.FrontPool
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/front-pools", nil, &groups))
	expect(t, len(groups) == 1 && len(groups[0].Members) == 1 && groups[0].Members[0].Machine == m.ID, "group missing")
	list = nil
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/machines", nil, &list))
	for _, h := range list {
		if h.ID == m.ID {
			expect(t, !h.Enabled && !h.Prepared, "initial state")
			return
		}
	}
	t.Fatal("missing machine")
}
