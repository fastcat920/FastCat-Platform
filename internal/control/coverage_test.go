package control_test

import (
	"errors"
	"fastcat.local/platform/api"
	"sync"
	"testing"
	"time"
)

func (f *fixture) backupLine(t *testing.T, plan string) {
	t.Helper()
	var exists bool
	must(t, f.db.QueryRow(t.Context(), "SELECT EXISTS(SELECT 1 FROM agents WHERE id='backup-agent')").Scan(&exists))
	if !exists {
		must(t, f.admin.Do(t.Context(), "POST", "/v1/admin/agents", api.Agent{ID: "backup-agent"}, nil))
	}
	must(t, f.admin.Do(t.Context(), "POST", "/v1/admin/lines", api.Provision{Line: api.Line{ID: "backup", Name: "备用", Address: "127.0.0.1:12348", ServerName: "backup.invalid"}, Agent: "backup-agent", Plan: plan}, nil))
}
func (f *fixture) coverage(t *testing.T, plan string) api.PlanCoverage {
	t.Helper()
	var c api.PlanCoverage
	must(t, f.admin.Do(t.Context(), "GET", "/v1/admin/plans/"+plan+"/lines", nil, &c))
	return c
}
func TestCoverageAndDevice(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	c := f.device(t)
	c.Platform = "android"
	_, err := c.Login(ctx, mail, pass, "phone")
	must(t, err)
	n, err := c.Network(ctx)
	must(t, err)
	expect(t, len(n.Lines) == 0 && n.Unavailable == "no_authorized_line", "missing reason %+v", n)
	var devices []api.Device
	must(t, c.Do(ctx, "GET", "/v1/devices", nil, &devices))
	expect(t, len(devices) == 1 && devices[0].Platform == "android" && devices[0].LastSeen > 0 && devices[0].Current, "device %+v", devices)
	const base = "/v1/admin/"
	post := func(path string, v any) error { return f.admin.Do(ctx, "POST", base+path, v, nil) }
	protected := api.Error{Code: "plan_requires_line"}
	prod := api.Product{Plan: "test", Visible: true, Renewable: true, Prices: []api.Price{{Months: 1, Amount: 1500}}}
	must(t, post("products", prod))
	var public []api.PublicPlan
	must(t, c.Do(ctx, "GET", "/v1/public/store", nil, &public))
	expect(t, len(public) == 1 && public[0].Plan == prod.Plan, "missing unbound plan")
	must(t, post("epay", map[string]any{
		"pid": "1024", "url": "https://gateway.invalid/pay/submit.php", "key": "only-in-mock",
		"origin": "https://board.invalid", "type": "wxpay", "enabled": true, "revision": 0,
	}))
	cart := api.Cart{Plan: prod.Plan, Months: 1, Action: "purchase"}
	var quote api.Quote
	must(t, c.Do(ctx, "POST", "/v1/store/quote", cart, &quote))
	var order api.Order
	must(t, c.Do(ctx, "POST", "/v1/orders", api.Checkout{Cart: cart, Key: "unbound-product-0001", Expected: quote.Version, Expires: quote.ValidUntil}, &order))
	expect(t, order.State == "pending" && order.Quote.Payable == 1500, "missing checkout without nodes")
	must(t, c.Do(ctx, "POST", "/v1/orders/"+order.ID+"/cancel", nil, nil))
	if _, err := c.Grant(ctx, "direct"); err == nil {
		t.Fatal("listing a plan granted an unauthorized node")
	}
	prod.Visible = false
	must(t, post("products", prod))
	f.publish(t, "localhost:12346")
	prod.Visible = true
	must(t, post("products", prod))
	g, e := c.Grant(ctx, "direct")
	must(t, e)
	must(t, post("plans", api.Plan{ID: "silver", Name: "Silver", Devices: 2, Quota: 1 << 30}))
	f.backupLine(t, "silver")
	prev := f.coverage(t, "test")
	change := api.PlanLinesChange{Revision: prev.Revision, Remove: []string{"direct"}}
	const path = "plans/test/lines"
	expect(t, errors.Is(post(path, change), protected), "removed only grant")
	expect(t, prev.Revision == f.coverage(t, "test").Revision, "rejected edit committed")
	change.Add = []string{"backup"}
	must(t, post(path, change))
	expect(t, errors.Is(post(path, change), api.Error{Code: "conflict"}), "stale edit")
	next, e := c.Network(ctx)
	must(t, e)
	expect(t, len(next.Lines) == 1 && next.Lines[0].ID == "backup" && next.Unavailable == "" && next.Version != n.Version, "replacement %+v", next)
	_, e = c.Grant(ctx, "direct")
	expect(t, e != nil, "new unregistered grant")
	_, e = c.Grant(ctx, "backup")
	must(t, e)
	var retired, still bool
	must(t, f.db.QueryRow(ctx, "SELECT expires<=extract(epoch FROM now()),EXISTS(SELECT FROM plan_lines WHERE plan_id='silver' AND line_id='backup') FROM grants WHERE id=$1", g.ID).Scan(&retired, &still))
	expect(t, retired && still, "outstanding grant or lost other plan")
	_, e = f.db.Exec(ctx, "UPDATE agents SET enabled=false WHERE id='backup-agent'")
	must(t, e)
	n, e = c.Network(ctx)
	must(t, e)
	expect(t, len(n.Lines) == 0 && n.Unavailable == "temporarily_unavailable", "transient reason %+v", n)
	must(t, post("products", prod))
	_, e = f.db.Exec(ctx, "UPDATE accounts SET used=1073741824")
	must(t, e)
	n, e = c.Network(ctx)
	must(t, e)
	expect(t, n.Unavailable == "quota_exhausted", "quota reason")
}
func TestCoverageSignupRace(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	post := func(path string, v any) error { return f.admin.Do(ctx, "POST", "/v1/admin/"+path, v, nil) }
	must(t, post("plans", api.Plan{ID: "trial", Name: "试用", Devices: 2, Quota: 1 << 30}))
	signup := map[string]any{"enabled": true, "revision": 0, "plan": "trial", "days": 5}
	missing := api.Error{Code: "plan_requires_line"}
	expect(t, errors.Is(post("registration", signup), missing), "empty trial allowed")
	f.backupLine(t, "trial")
	var inv api.NetworkInventory
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/network", nil, &inv))
	cfg := inv.Lines[0].LineSettings
	cfg.Enabled = false
	const path = "lines/backup/settings"
	var a, b error
	var wg sync.WaitGroup
	wg.Go(func() { a = post("registration", signup) })
	wg.Go(func() { b = post(path, cfg) })
	wg.Wait()
	expect(t, (a == nil && errors.Is(b, missing)) || (b == nil && errors.Is(a, missing)), "concurrent signup=%v disable=%v", a, b)
	if b == nil {
		cfg.Enabled = true
		cfg.Revision++
		must(t, post(path, cfg))
		must(t, post("registration", signup))
		cfg.Enabled = false
		cfg.Revision++
	}
	expect(t, errors.Is(post(path, cfg), missing), "gift plan lost last line")
	c := f.device(t)
	must(t, c.Do(ctx, "POST", "/v1/auth/register", api.Signup{Email: "trial@example.invalid", Password: pass}, nil))
	must(t, post("registration", map[string]any{"enabled": false, "revision": 1}))
	expect(t, errors.Is(post(path, cfg), missing), "disabling gift invalidated existing customers")
	_, e := f.db.Exec(ctx, "UPDATE accounts SET expires=0 WHERE plan_id='trial'")
	must(t, e)
	must(t, post(path, cfg))
	signup["revision"] = 2
	expect(t, errors.Is(post("registration", signup), missing), "disabled binding counts as enabled")
}
func TestCoverageConcurrentDisable(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	f.publish(t, "localhost:1234")
	f.backupLine(t, "test")
	var inv api.NetworkInventory
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/network", nil, &inv))
	results := make(chan error, 2)
	for _, l := range inv.Lines {
		go func() {
			l.Enabled = false
			results <- f.admin.Do(ctx, "POST", "/v1/admin/lines/"+l.ID+"/settings", l.LineSettings, nil)
		}()
	}
	a, b := <-results, <-results
	missing := api.Error{Code: "plan_requires_line"}
	expect(t, (a == nil && errors.Is(b, missing)) || (b == nil && errors.Is(a, missing)), "lost last line %v %v", a, b)
}

func TestCoveragePaymentToGrant(t *testing.T) {
	ctx := t.Context()
	x := sale(t)
	_, err := x.user.Grant(ctx, "backup")
	expect(t, err != nil, "unpaid access")
	_, req := x.prepare("silver", 1, "pay-grant")
	pending := x.place(req)
	_, err = x.user.Grant(ctx, "backup")
	expect(t, err != nil, "pending access")
	order := x.pay(pending)
	n, err := x.user.Network(ctx)
	must(t, err)
	expect(t, len(n.Lines) == 1 && n.Lines[0].ID == "backup", "missing purchased line")
	g, err := x.user.Grant(ctx, "backup")
	must(t, err)
	expect(t, g.Expires <= order.ServiceUntil && len(g.Token) > 0, "grant outside subscription")
	clone := x.device(t)
	clone.Token = x.user.Token
	_, err = clone.Grant(ctx, "backup")
	expect(t, err != nil, "copied session authorized")
	must(t, x.svc.Migrate(ctx))
	again, err := x.user.Network(ctx)
	must(t, err)
	expect(t, again.Version == n.Version, "repeated migration changed access")
}

func TestCoveragePaidLineAndLateChange(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "test-exit")
	f.svc.PaymentKey = secureRandom(32)
	x := saleFixture{fixture: f, t: t, user: f.device(t), key: f.svc.PaymentKey}
	_, err := x.user.Login(ctx, mail, pass, "paid")
	must(t, err)
	x.adminPost("plans", api.Plan{ID: "individual", Name: "个人", Devices: 2, Quota: 1 << 30})
	in := api.RouteInput{Key: "coverage-00000001", Mode: "direct", Name: "独享", Exit: "test-exit", Rate: 10000, Plans: []string{"individual"}}
	p := previewRoute(t, f, in)
	stage(t, f, p)
	activation(t, f, hosts, p)
	x.adminPost("products", api.Product{Plan: "individual", Visible: true, Renewable: true, Prices: []api.Price{{Months: 1, Amount: 1900}}})
	_, err = x.user.Grant(ctx, p.Line)
	expect(t, err != nil, "other plan access")
	o := x.purchase("individual", 1, "line-check")
	expect(t, o.Quote.Final == 1900, "wrong amount")
	echoLine(t, x.user, p.Line)
	in.Key = "coverage-00000002"
	in.Revision = 1
	in.Line = p.Line
	in.Plans = []string{"test"}
	expect(t, errors.Is(f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", in, nil), api.Error{Code: "plan_requires_line"}), "path edit bypassed guard")
	f.backupLine(t, "individual")
	next := previewRoute(t, f, in)
	stage(t, f, next)
	// The pending route cannot be the only substitute for a committed line.
	cover := f.coverage(t, "individual")
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/plans/individual/lines", api.PlanLinesChange{Revision: cover.Revision, Remove: []string{"backup"}}, nil))
	must(t, hosts[0].Sync(ctx))
	waitService(t, f, next.Nodes[0].ID)
	must(t, f.svc.ReconcileRoutes(ctx))
	assertJob(t, f, next.Input.Key, "failed")
	assertJob(t, f, p.Input.Key, "active")
	echoLine(t, x.user, p.Line)
}
