package control_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func TestAdminReviewAndRollback(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	type M = map[string]any
	manager, _ := f.staffAccount(t, "review", "manager")
	const settings = "/v1/admin/settings"
	state := func() (int, map[string]string, map[string]string) {
		var st struct {
			Config struct {
				Revision int
				URLs     map[string]string
			}
			Previous map[string]string
		}
		must(t, manager.Do(ctx, "GET", settings, nil, &st))
		return st.Config.Revision, st.Config.URLs, st.Previous
	}
	rev, _, prev := state()
	expect(t, rev == 1 && prev == nil, "unexpected initial state")
	save := func(rev int, urls map[string]string) error {
		return manager.Do(ctx, "POST", settings, M{"revision": rev, "urls": urls}, nil)
	}
	const blocked = "test-credential-invalid"
	expect(t, save(1, map[string]string{"admin": "https://" + blocked + "@example.invalid"}) != nil, "invalid entry accepted")
	const site = "https://admin.example.invalid"
	must(t, save(1, map[string]string{"admin": site}))
	rev, urls, prev := state()
	expect(t, rev == 2 && prev != nil && len(prev) == 0 && urls["admin"] == site, "initial version lost")
	must(t, save(2, map[string]string{"member": "https://user.example.invalid"}))
	expect(t, save(2, prev) != nil, "stale rollback accepted")
	rev, _, prev = state()
	expect(t, rev == 3 && prev["admin"] == site, "last good version lost")
	must(t, save(3, prev))
	rev, urls, prev = state()
	expect(t, rev == 4 && urls["admin"] == site && prev["member"] != "" && urls["member"] == "", "restore failed")
	noticeExec(t, f, `INSERT INTO audit_events(id,actor,role,action,target,outcome) VALUES
 ('mix-test','old-person','operator,finance','POST /v1/admin/site','intro','ok'),
 ('reject-job','old-person','finance','POST /v1/admin/site','intro','denied')`)
	type row struct {
		ID, Outcome, Actor string
		ActorName          string `json:"actor_name"`
		Task               string `json:"task_title"`
		Changes            []struct{ Field, Before, After string }
	}
	search := func(conds ...M) []row {
		var result struct{ Items []row }
		must(t, manager.Do(ctx, "POST", "/v1/admin/audit/search", M{"conditions": conds}, &result))
		b, _ := json.Marshal(result)
		expect(t, !strings.Contains(string(b), blocked), "credential in audit")
		return result.Items
	}
	match := func(field, op, val string) M { return M{"field": field, "op": op, "value": val} }
	rows := search(match("action", "=", "POST /v1/admin/settings"))
	expect(t, len(rows) == 5 && len(rows[0].Changes) == 2 && rows[0].Changes[0].Before == "https://user.example.invalid" && rows[0].Changes[1].After == site && rows[0].Task == "", "bad settings history %+v", rows)
	for _, row := range rows {
		expect(t, row.Actor != "" && row.ActorName == "review", "missing audit name or ID %+v", row)
		if row.Outcome != "ok" {
			expect(t, len(row.Changes) == 0, "failed writes have changes")
		}
	}
	rows = search(match("role", "=", "finance"), match("actor", "=", "old-person"))
	expect(t, len(rows) == 2, "multi-role audit missing")
	for _, r := range rows {
		expect(t, r.ActorName == "old-person", "lost historical actor")
		expect(t, (r.Task != "") == (r.ID == "mix-test"), "denied actions should stay in audit")
	}
	rows = search(match("role", "!=", "operator"), match("actor", "=", "old-person"))
	expect(t, len(rows) == 1 && rows[0].ID == "reject-job", "role exclusion wrong")
	var tasks struct{ Total int }
	must(t, manager.Do(ctx, "POST", "/v1/admin/tasks/search", M{"conditions": []M{match("id", "=", "reject-job")}}, &tasks))
	expect(t, tasks.Total == 0, "denial counted as a task")
}

func TestEmployeeAdministrativeBoundary(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	employee, staff := f.staffAccount(t, "normal", "support")
	var nav struct{ Pages []string }
	must(t, employee.Do(ctx, "GET", "/v1/admin/navigation", nil, &nav))
	expect(t, strings.Join(nav.Pages, ",") == "overview,members,plans,desk,replies,knowledge,library", "unexpected navigation %v", nav.Pages)
	forbidden := api.Error{Code: "forbidden"}
	var count int
	for method, subjects := range map[string][]string{
		"GET":  {"settings", "staff", "audit", "network", "cloud-hosts", "orders/sample/history", "alerts/sample", "tasks/sample", "support/ai/impact/model/sample", "notifications", "releases", "content/guides/sample/references"},
		"POST": {"settings", "audit/search", "orders/search", "refunds/search", "ledger", "withdrawals/search", "withdrawals/sample/payment", "campaigns/search", "marketing/trial", "gift-batches/history", "coupon-templates/impact", "members/sample/rights", "plans/switch", "access-groups", "cloud-hosts/sample", "tasks/search", "alerts/search", "egress/sample/simulate", "notifications/channel-summary", "notifications/simulate", "notifications/templates", "notifications/history", "support/ai/usage", "releases/history", "releases/compare", "content/guides/search", "site/history/intro/zh", "cloud-references"},
	} {
		for _, subject := range subjects {
			var body any
			if method == "POST" {
				body = map[string]any{}
			}
			err := employee.Do(ctx, method, "/v1/admin/"+subject, body, nil)
			expect(t, errors.Is(err, forbidden), "expected permission denial for %s %s, got %v", method, subject, err)
			count++
		}
	}
	var n int
	must(t, f.svc.DB.QueryRow(ctx, `SELECT COUNT(*) FROM audit_events WHERE actor=$1 AND outcome='denied' AND changes='[]'`, staff.ID).Scan(&n))
	expect(t, n == count, "employee denials audited=%d want=%d", n, count)
	t.Logf("employee denied and audited at %d manager endpoints", count)
}
