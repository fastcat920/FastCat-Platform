package control_test

import (
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

func TestNodeDirectoryPublication(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "dir-exit")
	create := func(key, name string) string {
		p := previewRoute(t, f, api.RouteInput{Key: key, Mode: "direct", Name: name, Exit: "dir-exit", Plans: []string{"test"}, Rate: 12500})
		stage(t, f, p)
		activation(t, f, hosts, p)
		return p.Line
	}
	a, b := create("dir-first-node-01", "A"), create("dir-second-node-02", "B")
	c := f.device(t)
	_, e := c.Login(ctx, mail, pass, "dir")
	must(t, e)
	read := func() api.Network { v, e := c.Network(ctx); must(t, e); return v }
	initial := read()
	const path = "/v1/admin/line-groups"
	op, _ := f.staffAccount(t, "dirops", "ops")
	save := func(g api.LineGroup) api.LineGroup {
		t.Helper()
		var result api.LineGroup
		must(t, op.Do(ctx, "POST", path+"/save", g, &result))
		return result
	}
	load := func() []api.LineGroup {
		var groups []api.LineGroup
		must(t, op.Do(ctx, "GET", path, nil, &groups))
		return groups
	}
	refs := func() []api.GroupChange {
		var out []api.GroupChange
		for _, g := range load() {
			out = append(out, api.GroupChange{ID: g.ID, Version: g.Version})
		}
		return out
	}
	preview := func() api.GroupReview {
		t.Helper()
		var p api.GroupBatchPreview
		in := api.GroupReview{Changes: refs()}
		must(t, op.Do(ctx, "POST", path+"/batch/preview", in, &p))
		expect(t, len(p.Changes) == 2 && len(p.Token) == 64, "invalid batch preview")
		in.Token = p.Token
		return in
	}
	publish := func(v api.GroupReview) error { return op.Do(ctx, "POST", path+"/batch/publish", v, nil) }
	layout := func(v api.GroupLayout) error { return op.Do(ctx, "POST", path+"/layout", v, nil) }
	x := save(api.LineGroup{Name: "后台别名", Icon: "🇭🇰", Description: "港区", ClientName: "香港", Position: 1, Lines: []string{b, a}})
	y := save(api.LineGroup{Name: "专线", ClientName: "手动", Position: 2, ManualOnly: true, Lines: []string{a}})
	expect(t, initial.Version == read().Version, "draft leaked")
	stale := preview()
	before := refs()
	pin := api.GroupLayout{Action: "primary", Groups: before, Lines: []string{a}, Target: y.ID}
	must(t, layout(pin))
	expect(t, layout(pin) != nil && publish(stale) != nil, "stale input accepted")
	expect(t, initial.Version == read().Version && load()[0].Published == nil, "partial write")
	commit := preview()
	must(t, publish(commit))
	expect(t, publish(commit) != nil, "replay succeeded")
	view := read()
	expect(t, len(view.Groups) == 2 && view.Groups[0].Icon == "🇭🇰" && view.Groups[0].Description == "港区" && view.Groups[1].ManualOnly, "missing published metadata: %+v", view.Groups)
	expect(t, slices.Equal(view.Groups[0].Lines, []string{b, a}) && slices.Equal(view.Groups[0].Primary, []string{b}) && slices.Equal(view.Groups[1].Primary, []string{a}), "incorrect order or duplicate main: %+v", view.Groups)
	expect(t, client.SelectionError(view, a, "") == nil && client.SelectionError(view, "", y.ID) != nil, "manual mode")
	expect(t, len(view.Lines) == 2 && view.Lines[0].RateBP == 12500, "billing rate missing")
	// Exercise the active connection through a rename and a reorder.
	// There is only one automatic candidate: b. A also belongs to x but its
	// main group only permits explicit selections.
	connected := &client.Connection{API: c, Group: x.ID}
	defer connected.Close()
	target, _ := echo(t)
	stream, err := connected.Open(ctx, "tcp", target)
	must(t, err)
	defer stream.Close()
	connected.StartRecovery()
	checkStream := func() {
		t.Helper()
		must(t, connected.PollNetwork(ctx, true))
		got, err := connected.Health(ctx)
		must(t, err)
		expect(t, got.ID == b, "group escaped to %s", got.ID)
		must(t, stream.SetDeadline(time.Now().Add(4*time.Second)))
		_, err = stream.Write([]byte("ok"))
		must(t, err)
		var reply [2]byte
		_, err = io.ReadFull(stream, reply[:])
		must(t, err)
		expect(t, string(reply[:]) == "ok", "directory change broke existing stream")
		must(t, stream.SetDeadline(time.Time{}))
	}
	checkStream()
	// A batch may swap two published names. A partial publish must not
	// duplicate a live name or give the same node two explicit owners.
	drafts := load()
	drafts[0].ClientName = drafts[1].ClientName
	drafts[0] = save(drafts[0])
	one := func(g api.LineGroup) error {
		return op.Do(ctx, "POST", path+"/"+g.ID+"/preview", api.GroupReview{Version: g.Version}, nil)
	}
	expect(t, one(drafts[0]) != nil, "duplicate published name")
	expect(t, op.Do(ctx, "POST", path+"/batch/preview", api.GroupReview{Changes: refs()}, nil) != nil, "duplicate draft names")
	drafts[1].ClientName = "香港"
	save(drafts[1])
	must(t, publish(preview()))
	view = read()
	expect(t, view.Groups[0].Name == "手动" && view.Groups[1].Name == "香港", "name exchange failed")
	must(t, layout(api.GroupLayout{Action: "primary", Groups: refs(), Lines: []string{a}, Target: x.ID}))
	expect(t, one(load()[0]) != nil, "duplicate published owner")
	must(t, layout(api.GroupLayout{Action: "primary", Groups: refs(), Lines: []string{a}, Target: y.ID}))
	// Reordering is also a draft, with an optimistic lock across both groups.
	order := refs()
	slices.Reverse(order)
	must(t, layout(api.GroupLayout{Action: "sort", Groups: order}))
	expect(t, view.Version == read().Version, "premature reorder")
	must(t, publish(preview()))
	expect(t, read().Groups[0].ID == y.ID, "stale group order")
	checkStream()
	must(t, layout(api.GroupLayout{Action: "move", Groups: refs(), Target: y.ID, Lines: []string{b}}))
	next := load()
	expect(t, len(next[0].Lines) == 2 && slices.Equal(next[1].Lines, []string{a}), "move lost secondary membership")
	must(t, publish(preview()))
	expect(t, client.SelectionError(read(), "", "") != nil, "manual-only lines auto-connected")
	must(t, connected.PollNetwork(ctx, true))
	eventually(t, 5*time.Second, func() bool {
		_, err := connected.Health(ctx)
		return errors.Is(err, api.Error{Code: "group_empty"}) && connected.Stats().Connections == 0
	})
	echoLine(t, c, b)
	expect(t, layout(api.GroupLayout{Action: "move", Groups: refs(), Target: x.ID, Lines: []string{b, b}}) != nil, "duplicate accepted")
	must(t, layout(api.GroupLayout{Action: "move", Groups: refs(), Lines: []string{a, b}}))
	for _, g := range load() {
		expect(t, len(g.Lines) == 0, "failed to ungroup")
	}
	var out api.GroupBatchPreview
	w := api.GroupReview{Changes: refs()}
	for i := range w.Changes {
		w.Changes[i].Withdraw = true
	}
	must(t, op.Do(ctx, "POST", path+"/batch/preview", w, &out))
	w.Token = out.Token
	must(t, publish(w))
	expect(t, read().Version == initial.Version, "unassign should only change labels")
	echoLine(t, c, a)
}
