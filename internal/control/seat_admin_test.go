package control_test

import (
	"errors"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func TestSeatAdminMemberAndLimits(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	mgr, _ := f.staffAccount(t, "seatmanager", "manager")
	type M = map[string]any
	const base = "/v1/admin/seats/"
	var candidates struct {
		Items []struct {
			ID, Email string
			Revision  int64
		}
	}
	must(t, mgr.Do(ctx, "POST", base+"candidates", M{"q": mail}, &candidates))
	expect(t, len(candidates.Items) == 1 && candidates.Items[0].Email == mail, "wrong candidates")
	member := candidates.Items[0]
	settings := M{"name": "一线客服", "account": member.ID, "mode": "on", "start": 540, "end": 1080,
		"enabled": true, "autoAssign": true, "capacity": 2, "supervisor": false, "revision": member.Revision}
	save := func() error { return mgr.Do(ctx, "POST", base+"settings", settings, nil) }
	must(t, save())
	expect(t, save() != nil, "duplicate membership")
	must(t, mgr.Do(ctx, "POST", base+"candidates", M{"q": mail}, &candidates))
	expect(t, len(candidates.Items) == 0, "assigned member is still offered")
	noticeCount(t, f, "SELECT count(*) FROM accounts WHERE id=$1 AND management_revision=$2 AND plan_id='test'", 1, member.ID, member.Revision+1)
	var list struct {
		Seats []struct {
			ID, Email, Role string
			SeatOnly        bool `json:"seat_only"`
			SeatEnabled     bool `json:"seat_enabled"`
			Max             int  `json:"max_capacity"`
			Revision        int64
		}
	}
	must(t, mgr.Do(ctx, "GET", "/v1/admin/seats", nil, &list))
	var id string
	for _, seat := range list.Seats {
		if seat.Email == mail {
			expect(t, seat.SeatOnly && seat.SeatEnabled && seat.Role == "support" && seat.Max == 2 && seat.Revision == 1, "seat scope or defaults lost")
			id = seat.ID
		}
	}
	expect(t, id != "", "missing seat")
	desk := f.device(t)
	pub, err := desk.Key.PublicKey()
	must(t, err)
	var session api.StaffAuth
	must(t, desk.Do(ctx, "POST", "/v1/staff/login", api.Login{Name: "seat", Email: mail, Password: pass, Public: pub}, &session))
	desk.Token = session.Token
	expect(t, desk.Do(ctx, "POST", "/v1/admin/members/search", api.MemberFilter{}, nil) != nil, "desk has general member access")
	expect(t, desk.Do(ctx, "POST", base+"candidates", M{}, nil) != nil, "desk has candidate access")
	delete(settings, "account")
	settings["id"], settings["revision"], settings["supervisor"] = id, 1, true
	expect(t, desk.Do(ctx, "POST", base+"settings", settings, nil) != nil, "self promotion")
	const duty = "/v1/admin/support/duty"
	var info struct {
		Max                 int `json:"max_capacity"`
		Allowed, Supervisor bool
	}
	must(t, desk.Do(ctx, "GET", duty, nil, &info))
	expect(t, info.Allowed && !info.Supervisor && info.Max == 2, "invalid duty policy")
	own := M{"mode": "on", "revision": 1, "capacity": 3}
	expect(t, desk.Do(ctx, "POST", duty, own, nil) != nil, "overrode capacity")
	own["capacity"] = 1
	must(t, desk.Do(ctx, "POST", duty, own, nil))
	expect(t, save() != nil, "stale admin edit")
	settings["revision"] = 2
	must(t, save())
	must(t, desk.Do(ctx, "GET", duty, nil, &info))
	expect(t, info.Supervisor, "supervisor grant not visible")
	noticeCount(t, f, "SELECT count(*) FROM notification_duty WHERE staff_id=$1 AND max_capacity=2 AND capacity=1", 1, id)
	settings["revision"], settings["enabled"] = 3, false
	guest := f.guestClient(t)
	var th api.Thread
	must(t, guest.Do(ctx, "POST", "/v1/support/open", nil, &th))
	noticeExec(t, f, "UPDATE support_threads SET assigned=$1 WHERE id=$2", id, th.ID)
	expect(t, errors.Is(save(), api.Error{Code: "seat_busy"}), "disabled an occupied seat")
	must(t, mgr.Do(ctx, "POST", base+th.ID+"/return", M{"owner": id}, nil))
	must(t, save())
	noticeCount(t, f, "SELECT count(*) FROM staff_sessions WHERE staff_id=$1", 0, id)
	expect(t, desk.Do(ctx, "GET", duty, nil, nil) != nil, "disabled seat retained access")
	noticeCount(t, f, "SELECT count(*) FROM notification_duty WHERE staff_id=$1 AND NOT seat_enabled AND NOT notification_on_duty(staff_id,$2)", 1, id, time.Now().Unix())
}

func TestSeatAdminManagerOptIn(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	first, self := f.staffAccount(t, "seatself", "manager")
	second, _ := f.staffAccount(t, "seatother", "manager")
	settings := map[string]any{"id": self.ID, "name": "接待主管", "mode": "schedule", "start": 1200, "end": 480, "enabled": true, "autoAssign": false, "capacity": 5, "supervisor": false, "revision": 0}
	const path = "/v1/admin/seats/settings"
	expect(t, second.Do(ctx, "POST", path, settings, nil) != nil, "enrolled another manager")
	settings["end"] = 1200
	expect(t, first.Do(ctx, "POST", path, settings, nil) != nil, "invalid schedule")
	settings["end"] = 480
	must(t, first.Do(ctx, "POST", path, settings, nil))
	noticeCount(t, f, "SELECT count(*) FROM staff WHERE id=$1 AND role='manager' AND employee AND NOT seat_only", 1, self.ID)
	noticeCount(t, f, "SELECT count(*) FROM notification_duty WHERE staff_id=$1 AND mode='schedule' AND start_min=1200 AND end_min=480 AND revision=1", 1, self.ID)
	must(t, first.Do(ctx, "GET", "/v1/admin/seats", nil, nil))
}

func TestSeatAdminCapabilities(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	desk, identity := f.staffAccount(t, "seatpolicy", "support")
	settings := map[string]any{"id": identity.ID, "name": "权限验证", "mode": "auto", "enabled": true,
		"capacity": 5, "revision": 0, "capabilities": []string{"unknown"}}
	save := func() error {
		return f.admin.Do(ctx, "POST", "/v1/admin/seats/settings", settings, nil)
	}
	var info struct{ Capabilities []string }
	read := func() []string {
		t.Helper()
		must(t, desk.Do(ctx, "GET", "/v1/admin/support/duty", nil, &info))
		return info.Capabilities
	}
	expect(t, len(read()) == 5, "existing seats lost capabilities")
	expect(t, save() != nil, "unknown capability accepted")
	settings["capabilities"] = []string{"ai", "ai"}
	expect(t, save() != nil, "duplicate capability accepted")
	settings["capabilities"] = []string{"orders"}
	must(t, save())
	expect(t, len(read()) == 1 && info.Capabilities[0] == "orders", "independent policy lost")
	delete(settings, "capabilities")
	settings["revision"] = 1
	must(t, save())
	expect(t, len(read()) == 1 && info.Capabilities[0] == "orders", "omitted field reset permissions")
	settings["revision"], settings["capabilities"] = 2, []string{}
	must(t, save())
	expect(t, len(read()) == 0 && info.Capabilities != nil, "empty list was not honored")
	own := map[string]any{"mode": "on", "capacity": 2, "revision": 3, "capabilities": []string{"ai"}}
	expect(t, desk.Do(ctx, "POST", "/v1/admin/support/duty", own, nil) != nil, "self-granted capabilities")
	expect(t, len(read()) == 0, "self-grant changed policy")
}
