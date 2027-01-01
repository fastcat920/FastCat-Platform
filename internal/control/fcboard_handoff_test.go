package control_test

import (
	"errors"
	"testing"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
)

// All values are synthetic. Keep these counts independent of the importer.
func handoffSnapshot(t *testing.T, f *fixture) (control.FCBoardSnapshot, string) {
	t.Helper()
	x, auth := communitySnapshot(t)
	dg := dgSnapshot(t, f)
	x.Traffic = dg.Traffic
	x.Traffic.Barriers[0].Cut = x.Captured
	x.Traffic.Barriers[1].Cut = x.Captured
	x.Gateway = dg.Gateway
	for i := range x.Gateway.Devices {
		d := &x.Gateway.Devices[i]
		d.Created += x.Captured - dg.Captured
		d.Seen += x.Captured - dg.Captured
		if d.Removed > 0 {
			d.Removed += x.Captured - dg.Captured
		}
	}
	x.Handoff = &control.FCBoardHandoff{Source: x.Source, Captured: x.Captured, Control: map[string]int64{
		"users": 3, "deleted": 0, "suspended": 0, "sessions": 1, "groups": 2, "plans": 1,
		"quota_bytes": 8000, "up_bytes": 3000, "down_bytes": 4111, "balance_cents": 1250, "commission_cents": 200,
		"orders": 3, "paid_orders": 1, "credited_orders": 1, "cancelled_orders": 1, "channel_cents": 1511,
		"balance_entries": 3, "commission_entries": 3, "nodes": 2, "enabled_nodes": 2, "days": 1, "daily_up": 200,
		"daily_down": 10, "barriers": 2, "receipts": 1, "gateway_users": 1, "devices": 2, "device_sessions": 2,
		"terms": 3, "codes": 3, "shares": 2, "settled_cents": 150, "rewards": 1, "coupons": 2, "cards": 2, "redemptions": 1,
		"articles": 3, "tickets": 2, "messages": 3,
	}, Groups: []control.FCBoardLineGroup{
		{Group: 7, Old: []control.FCBoardOldRate{{ID: 72, Rate: 12500}}, Lines: []control.FCBoardLineRate{{ID: "other", Rate: 10000}}, Decision: "demo-approval-7"},
		{Group: 8, Old: []control.FCBoardOldRate{{ID: 71, Rate: 12500}}, Lines: []control.FCBoardLineRate{{ID: "direct", Rate: 12500}}},
	}}
	return x, auth
}

func prepareHandoffLines(t *testing.T, f *fixture) {
	t.Helper()
	if f.line.ID == "" {
		f.publish(t, "127.0.0.1:33501")
	}
	must(t, f.admin.Do(t.Context(), "POST", "/v1/admin/lines", api.Provision{
		Line:  api.Line{ID: "other", Name: "另一组", ServerName: "example.com", Address: "127.0.0.1:33502"},
		Agent: "exit", Plan: "test"}, nil))
	_, e := f.db.Exec(t.Context(), "UPDATE lines SET rate_bp=12500 WHERE id='direct'")
	must(t, e)
}

func TestFCBoardHandoffMaps(t *testing.T) {
	ctx := t.Context()
	f := migrationFixture(t)
	prepareHandoffLines(t, f)
	for _, tc := range []struct {
		code string
		bad  func(*control.FCBoardHandoff)
	}{
		{"incomplete_handoff", func(h *control.FCBoardHandoff) { h.Captured-- }},
		{"source_totals_mismatch", func(h *control.FCBoardHandoff) { h.Control["balance_cents"]++ }},
		{"source_totals_mismatch", func(h *control.FCBoardHandoff) { delete(h.Control, "deleted") }},
		{"missing_native_group_map", func(h *control.FCBoardHandoff) { h.Groups = h.Groups[:1] }},
		{"invalid_or_empty_line_map", func(h *control.FCBoardHandoff) { h.Groups[1].Lines = nil }},
		{"legacy_access_or_rate_changed", func(h *control.FCBoardHandoff) { h.Groups[0].Old[0].ID = 71 }},
		{"legacy_access_or_rate_changed", func(h *control.FCBoardHandoff) { h.Groups[0].Old[0].Rate = 10000 }},
		{"access_or_rate_change_unreviewed", func(h *control.FCBoardHandoff) { h.Groups[0].Decision = "" }},
		{"invalid_or_duplicate_native_line", func(h *control.FCBoardHandoff) { h.Groups[0].Lines = append(h.Groups[0].Lines, h.Groups[0].Lines[0]) }},
		{"native_line_unavailable_or_rate_changed", func(h *control.FCBoardHandoff) { h.Groups[0].Lines[0].ID = "missing" }},
		{"native_line_unavailable_or_rate_changed", func(h *control.FCBoardHandoff) { h.Groups[0].Lines[0].Rate = 12500 }},
	} {
		t.Run(tc.code, func(t *testing.T) {
			x, _ := handoffSnapshot(t, f)
			tc.bad(x.Handoff)
			r, e := f.svc.ImportFCBoard(ctx, &x, true)
			if !errors.Is(e, control.ErrFCBoardConflict) || len(r.Issues) == 0 || r.Issues[0].Code != tc.code {
				t.Fatalf("failed to block %s: %v %v", tc.code, e, r.Issues)
			}
			countFC(t, f, "SELECT count(*) FROM fcboard_import", 0)
			countFC(t, f, "SELECT count(*) FROM accounts", 1)
			countFC(t, f, "SELECT count(*) FROM orders", 0)
			countFC(t, f, "SELECT count(*) FROM imported_reward_history", 0)
		})
	}
	x, _ := handoffSnapshot(t, f)
	_, e := f.db.Exec(ctx, "UPDATE lines SET enabled=false WHERE id='other'")
	must(t, e)
	if _, e = f.svc.ImportFCBoard(ctx, &x, true); !errors.Is(e, control.ErrFCBoardConflict) {
		t.Fatal("disabled line accepted", e)
	}
	_, e = f.db.Exec(ctx, "UPDATE lines SET enabled=true WHERE id='other'")
	must(t, e)
	for _, commit := range []bool{false, true, true} {
		r, e := f.svc.ImportFCBoard(ctx, &x, commit)
		if e != nil || r.NativeBindings != 2 || r.ChangedGroups != 1 {
			t.Fatal("group decision", e, r.Issues)
		}
	}
	countFC(t, f, "SELECT count(*) FROM authorized_account_lines b JOIN fcboard_users u USING(account_id) WHERE u.legacy_id=123 AND b.line_id='direct'", 1)
	countFC(t, f, "SELECT count(*) FROM authorized_account_lines b JOIN fcboard_users u USING(account_id) WHERE b.line_id='other'", 0)
	countFC(t, f, "SELECT count(*) FROM fcboard_line_decisions", 2)
}

func TestFCBoardHandoffDirectGroups(t *testing.T) {
	f := migrationFixture(t)
	x, _ := handoffSnapshot(t, f)
	ctx := t.Context()
	x.Handoff.Direct = true
	if _, e := f.svc.ImportFCBoard(ctx, &x, true); !errors.Is(e, control.ErrFCBoardConflict) {
		t.Fatal("mixed modes", e)
	}
	x.Handoff.Groups = nil
	r, e := f.svc.ImportFCBoard(ctx, &x, true)
	if e != nil || r.PendingFCP != 2 {
		t.Fatal(e, r.Issues)
	}
	var rows []struct {
		ID     string `json:"id"`
		Legacy int    `json:"legacy_id"`
		Name   string `json:"name"`
		Plans  int    `json:"plans"`
		Old    []int  `json:"old_rates"`
		Rates  []int  `json:"rates"`
		Ready  int    `json:"ready"`
	}
	read := func() { must(t, f.admin.Do(ctx, "GET", "/v1/admin/migration/groups", nil, &rows)) }
	read()
	if len(rows) != 2 || len(rows[0].Old) != 1 || rows[0].Ready != 0 {
		t.Fatal(rows)
	}
	prepareHandoffLines(t, f)
	_, e = f.db.Exec(ctx, "INSERT INTO access_lines(group_id,line_id) SELECT group_id,'direct' FROM fcboard_groups WHERE legacy_id=8")
	must(t, e)
	read()
	if rows[0].Ready+rows[1].Ready != 1 {
		t.Fatal(rows)
	}
	countFC(t, f, "SELECT count(*) FROM authorized_account_lines b JOIN fcboard_users u USING(account_id) WHERE u.legacy_id=123 AND b.line_id='direct'", 1)
}
