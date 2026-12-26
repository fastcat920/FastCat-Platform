package control_test

import (
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/maintenance"
	"fastcat.local/platform/internal/release"
	"fastcat.local/platform/network/service"
)

func TestMaintenanceQueue(t *testing.T) {
	f := machineLab(t)
	ctx := t.Context()
	ops, owner := f.staffAccount(t, "rolloutops", "ops")
	support, _ := f.staffAccount(t, "helpdeskops", "support")
	const base = "/v1/admin/maintenance"
	expect(t, support.Do(ctx, "GET", base, nil, nil) != nil, "support accessed maintenance")
	a, b := machineHost(t, f, "managed-a"), machineHost(t, f, "managed-b")
	first := api.AgentReceipt{Current: "1.0.0+1", Highest: 1}
	second := first
	heartbeat := func(h *service.Machine, r api.AgentReceipt) *api.AgentCommand {
		t.Helper()
		var out api.MachineLease
		must(t, h.Host.Remote.Do(ctx, "POST", "/v1/agent/heartbeat", api.MachineInfo{OS: "linux", Arch: "amd64", Build: r.Current, Receipt: &r}, &out))
		if out.Command != nil {
			pin := api.CommandPin{Host: h.Host.Remote.Agent, Key: h.Host.Public}
			expect(t, maintenance.Verify(pin, *out.Command, r.Seq, time.Now()), "incorrect approval")
		}
		return out.Command
	}
	preview := func(action, key string, h ...string) (api.MaintenancePlan, error) {
		var p api.MaintenancePlan
		e := ops.Do(ctx, "POST", base+"/preview", api.MaintenanceInput{Key: "maintenance-lab-" + key, Action: action, Machines: h}, &p)
		return p, e
	}
	submit := func(p api.MaintenancePlan) error {
		return ops.Do(ctx, "POST", base+"/apply", api.MaintenanceApproval{Input: p.Input, Digest: p.Digest}, nil)
	}
	records := func(key string, expected ...string) {
		t.Helper()
		var rows []api.MaintenanceRecord
		must(t, ops.Do(ctx, "GET", base, nil, &rows))
		var scoped []api.MaintenanceRecord
		must(t, ops.Do(ctx, "GET", base+"/batch/"+key, nil, &scoped))
		expect(t, len(scoped) == len(expected), "wrong batch size")
		for _, item := range scoped {
			expect(t, item.Batch == key, "mixed batches")
		}
		var result []string
		for _, r := range rows {
			if r.Batch == key {
				result = append(result, r.State)
			}
		}
		if strings.Join(result, ",") != strings.Join(expected, ",") {
			t.Fatalf("%s got %v want %v", key, result, expected)
		}
	}
	const x = "managed-a"
	const y = "managed-b"
	_, e := preview("check", "no-worker", x)
	expect(t, e != nil, "worker unavailable")
	heartbeat(a, first)
	heartbeat(b, second)
	for _, action := range []string{"upgrade", "rollback", "unknown"} {
		_, e := preview(action, action, x)
		expect(t, e != nil, "unsupported action")
	}
	_, e = preview("check", "duplicates", x, x)
	expect(t, e != nil, "duplicate machine")
	p, e := preview("restart", "rolling", x, y)
	must(t, e)
	altered := p
	altered.Digest = strings.Repeat("0", 64)
	expect(t, submit(altered) != nil, "unapproved plan")
	must(t, submit(p))
	must(t, submit(p))
	records(p.Input.Key, "queued", "queued")
	_, e = preview("check", "busy", y)
	expect(t, e != nil, "concurrent action")
	draft := api.RouteInput{Key: "draft-during-rollout", Mode: "direct", Name: "Rolling", Exit: x, Rate: 10000, Plans: []string{"test"}}
	e = ops.Do(ctx, "POST", "/v1/admin/routes/preview", draft, nil)
	expect(t, e == (api.Error{Code: "machine_busy"}), "busy machine reported as offline")
	expect(t, heartbeat(b, second) == nil, "second machine received command first")
	cmd := heartbeat(a, first)
	expect(t, cmd != nil && cmd.Action == "restart", "restart missing")
	retry := heartbeat(a, first)
	expect(t, retry != nil && retry.Seq == cmd.Seq && retry.ID == cmd.ID, "duplicate command")
	first.ID, first.Seq, first.State = cmd.ID, cmd.Seq, "running"
	expect(t, heartbeat(a, first) == nil && heartbeat(b, second) == nil, "running not respected")
	// Even a healthy old sample after dispatch is not evidence of recovery.
	_, e = f.db.Exec(ctx, `INSERT INTO agents(id,scope,secret_hash) VALUES('rolling-child','front','');
 INSERT INTO machine_services(agent_id,host_id,port,transport) VALUES('rolling-child','managed-a',40501,'udp');
 INSERT INTO agent_status(agent_id,desired,applied,healthy,seen) VALUES('rolling-child',1,1,true,clock_timestamp())`)
	must(t, e)
	first.State = "succeeded"
	expect(t, heartbeat(a, first) == nil, "completed restart repeated")
	records(p.Input.Key, "running", "queued")
	expect(t, heartbeat(b, second) == nil, "old healthy status released second machine")
	_, e = f.db.Exec(ctx, "UPDATE agent_status SET applied=0,seen=clock_timestamp() WHERE agent_id='rolling-child'")
	must(t, e)
	heartbeat(a, first)
	records(p.Input.Key, "running", "queued")
	_, e = f.db.Exec(ctx, "UPDATE agent_status SET applied=desired,seen=clock_timestamp() WHERE agent_id='rolling-child'")
	must(t, e)
	heartbeat(a, first)
	records(p.Input.Key, "succeeded", "queued")
	_, e = f.db.Exec(ctx, "UPDATE machine_services SET enabled=false WHERE agent_id='rolling-child'")
	must(t, e)
	cmd = heartbeat(b, second)
	expect(t, cmd != nil && cmd.Action == "restart", "second machine never released")
	second.ID, second.Seq, second.State = cmd.ID, cmd.Seq, "succeeded"
	heartbeat(b, second)
	records(p.Input.Key, "succeeded", "succeeded")
	p, e = preview("check", "failure", y, x)
	must(t, e)
	must(t, submit(p))
	cmd = heartbeat(b, second)
	expect(t, cmd != nil, "self-test not issued")
	second.ID, second.Seq, second.State, second.Reason = cmd.ID, cmd.Seq, "failed", "self_test"
	heartbeat(b, second)
	expect(t, heartbeat(a, first) == nil, "continued after failure")
	records(p.Input.Key, "failed", "cancelled")
	p, e = preview("check", "cancel", x, y)
	must(t, e)
	must(t, submit(p))
	cmd = heartbeat(a, first)
	must(t, ops.Do(ctx, "POST", base+"/"+p.Input.Key+"/cancel", struct{}{}, nil))
	records(p.Input.Key, "running", "cancelled")
	first.ID, first.Seq, first.State = cmd.ID, cmd.Seq, "succeeded"
	heartbeat(a, first)
	records(p.Input.Key, "succeeded", "cancelled")
	m, e := release.Sign(f.svc.Key, release.Metadata{Build: 2, OS: "linux", Arch: "amd64", Component: "agent", Version: "1.1.0"}, strings.NewReader("deployment 2"))
	must(t, e)
	f.svc.AgentReleases = map[string]release.Manifest{"amd64": m}
	p, e = preview("upgrade", "new", x)
	must(t, e)
	expect(t, p.Targets[0].SHA == m.SHA && p.Targets[0].To == "1.1.0+2", "release not pinned")
	must(t, submit(p))
	cmd = heartbeat(a, first)
	expect(t, cmd != nil && cmd.SHA == m.SHA, "missing approved hash")
	first = api.AgentReceipt{ID: cmd.ID, Seq: cmd.Seq, State: "succeeded", Current: cmd.To, Previous: cmd.From, Highest: 2}
	heartbeat(a, first)
	records(p.Input.Key, "succeeded")
	p, e = preview("rollback", "restore", x)
	must(t, e)
	must(t, submit(p))
	cmd = heartbeat(a, first)
	expect(t, cmd != nil && cmd.To == "1.0.0+1", "incorrect rollback target")
	first = api.AgentReceipt{ID: cmd.ID, Seq: cmd.Seq, State: "succeeded", Current: cmd.To, Previous: cmd.From, Highest: 2}
	heartbeat(a, first)
	records(p.Input.Key, "succeeded")
	_, e = preview("upgrade", "repeated", x)
	expect(t, e != nil, "replayed release")
	for _, action := range []string{"disable", "enable"} {
		p, e = preview(action, action, x, y)
		must(t, e)
		must(t, submit(p))
		records(p.Input.Key, "succeeded", "succeeded")
		var n int
		must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM machines WHERE enabled=$1", action == "enable").Scan(&n))
		expect(t, n == 2, "incorrect bulk state")
	}
	p, e = preview("check", "permission", x, y)
	must(t, e)
	must(t, submit(p))
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/staff/"+owner.ID+"/roles", api.StaffRoles{Roles: []string{"finance"}, Revision: owner.Revision}, nil))
	var cancelled int
	must(t, f.db.QueryRow(ctx, "SELECT COUNT(*) FROM maintenance_tasks WHERE batch=$1 AND state='cancelled' AND reason='permission_revoked'", p.Input.Key).Scan(&cancelled))
	expect(t, cancelled == 2, "permission change left commands queued")

}

func TestMaintenanceArchive(t *testing.T) {
	f := machineLab(t)
	ctx := t.Context()
	ops, _ := f.staffAccount(t, "batcharchive", "ops")
	a, b := machineHost(t, f, "retire-a"), machineHost(t, f, "retire-b")
	const path = "/v1/admin/maintenance"
	ids := []string{"retire-a", "retire-b"}
	plan := func(action string) (api.MaintenancePlan, error) {
		var p api.MaintenancePlan
		err := ops.Do(ctx, "POST", path+"/preview", api.MaintenanceInput{Key: "test-archive-batch-" + action, Action: action, Machines: ids}, &p)
		return p, err
	}
	apply := func(p api.MaintenancePlan) error {
		return ops.Do(ctx, "POST", path+"/apply", api.MaintenanceApproval{Input: p.Input, Digest: p.Digest}, nil)
	}
	_, err := plan("archive")
	expect(t, err != nil, "allowed enabled hosts")
	disable, err := plan("disable")
	must(t, err)
	must(t, apply(disable))
	preview, err := plan("archive")
	must(t, err)
	expect(t, len(preview.Targets) == 2 && preview.Targets[0].Address == "retire-a.example.invalid", "missing confirmation address")
	group := savePool(t, f, api.FrontPool{Name: "used", Strategy: "auto", Members: []api.FrontMember{{Machine: ids[1], Weight: 1}}})
	expect(t, apply(preview) == (api.Error{Code: "machine_in_pool"}), "missed new reference")
	var count int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM machines WHERE archived_at IS NOT NULL").Scan(&count))
	expect(t, count == 0, "partial retirement")
	must(t, ops.Do(ctx, "POST", "/v1/admin/front-pools/"+group.ID+"/remove", api.TemplateDelete{Version: group.Version}, nil))
	must(t, apply(preview))
	must(t, apply(preview))
	expect(t, a.Sync(ctx) != nil && b.Sync(ctx) != nil, "retired host still active")
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM maintenance_tasks WHERE batch=$1 AND state='succeeded'", preview.Input.Key).Scan(&count))
	expect(t, count == 2, "retirement record mismatch")
}
