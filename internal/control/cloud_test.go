package control_test

import (
	"context"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/operations"
	"sync/atomic"
	"testing"
	"time"
)

type ambiguousCloud struct {
	operations.Lab
	creates atomic.Int32
	checks  atomic.Int32
}

func (c *ambiguousCloud) Create(ctx context.Context, j api.ResourceJob) (operations.Receipt, error) {
	c.creates.Add(1)
	if _, e := c.Lab.Create(ctx, j); e != nil {
		return operations.Receipt{}, e
	}
	return operations.Receipt{}, context.DeadlineExceeded
}
func (c *ambiguousCloud) Lookup(ctx context.Context, id string) (operations.Receipt, error) {
	c.checks.Add(1)
	return c.Lab.Lookup(ctx, id)
}
func TestResourceLifecycle(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	o, _ := f.staffAccount(t, "resource", "ops")
	wrong, _ := f.staffAccount(t, "wrong", "support")
	co := func() api.CloudOverview {
		var r api.CloudOverview
		must(t, o.Do(ctx, "GET", "/v1/admin/cloud", nil, &r))
		return r
	}
	now := time.Now().Unix()
	save := func(body api.ResourceRequest) (api.ResourceJob, error) {
		var v api.ResourceJob
		e := o.Do(ctx, "POST", "/v1/admin/cloud/preview", body, &v)
		return v, e
	}
	confirm := func(j api.ResourceJob) (api.ResourceJob, error) {
		var v api.ResourceJob
		e := o.Do(ctx, "POST", "/v1/admin/cloud/confirm", api.Confirmation{ID: j.ID, Seal: j.Seal, Monthly: j.Spec.Monthly}, &v)
		return v, e
	}
	in := api.ResourceRequest{Key: "first", Spec: api.ResourceSpec{Provider: "manual", Account: "ops", Kind: "host", Name: "lab-01", Value: "192.0.2.8", Region: "lab", Monthly: 2000, External: "cloud-101", Expires: now + 3600}}
	expect(t, errors.Is(wrong.Do(ctx, "GET", "/v1/admin/cloud", nil, nil), api.Error{Code: "forbidden"}), "wrong role")
	a, e := save(in)
	must(t, e)
	expect(t, a.State == "preview" && a.Deadline > now && len(a.Seal) == 64 && len(co().Items) == 0, "preview changed active resources")
	b, e := save(in)
	must(t, e)
	expect(t, a == b, "preview lost idempotency")
	in.Spec.Value = "192.0.2.9"
	_, e = save(in)
	expect(t, errors.Is(e, api.Error{Code: "conflict"}), "key reused with different intent")
	b.Spec.Monthly = 0
	_, e = confirm(b)
	expect(t, e != nil, "accepted another price")
	e = f.admin.Do(ctx, "POST", "/v1/admin/cloud/confirm", api.Confirmation{ID: a.ID, Seal: a.Seal, Monthly: a.Spec.Monthly}, nil)
	expect(t, errors.Is(e, api.Error{Code: "forbidden"}), "different actor confirmed")
	a, e = confirm(a)
	must(t, e)
	expect(t, a.State == "active" && a.External == "cloud-101", "manual status")
	link := api.ResourceLink{ID: a.ID, Agent: "exit", Revision: a.Revision}
	must(t, o.Do(ctx, "POST", "/v1/admin/cloud/link", link, &a))
	expect(t, a.Agent == "exit" && o.Do(ctx, "POST", "/v1/admin/cloud/link", link, nil) != nil, "stale assignment")
	in.Key = "other"
	in.Spec.Name = "dup"
	b, e = save(in)
	must(t, e)
	_, e = confirm(b)
	expect(t, errors.Is(e, api.Error{Code: "conflict"}), "same resource twice")
	in.Key = "lab"
	in.Spec.Provider = "lab"
	in.Spec.External = ""
	in.Spec.Monthly = 1
	in.Spec.Expires = 0
	_, e = save(in)
	expect(t, e != nil, "simulation on normal server")
	f.svc.Simulation = true
	f.svc.MonthlyBudget = 5000
	b, e = save(in)
	must(t, e)
	expect(t, b.Spec.Monthly == 6800, "trusted client price")
	errs := make(chan error, 10)
	for range cap(errs) {
		go func() {
			v, e := confirm(b)
			if e == nil && v.State != "queued" {
				e = errors.New("bad state")
			}
			errs <- e
		}()
	}
	for range cap(errs) {
		must(t, <-errs)
	}
	view := co()
	expect(t, len(view.Items) == 2 && view.Pending == 6800 && view.Monthly == 2000 && view.Budget == 5000, "preview totals")
	p := &ambiguousCloud{Lab: operations.Lab{DB: f.db}}
	w := operations.Worker{DB: f.db, Cloud: p, MonthlyBudget: 5000, Delivery: operations.Mailbox{DB: f.db}}
	parallel := func(at int64) {
		for range cap(errs) {
			go func() { _, e := w.RunCloud(ctx, at); errs <- e }()
		}
		for range cap(errs) {
			must(t, <-errs)
		}
	}
	parallel(now + 5)
	expect(t, p.creates.Load() == 1 && p.checks.Load() == 0 && co().Pending == 6800, "duplicate provider request")
	parallel(now + 20)
	expect(t, p.creates.Load() == 1 && p.checks.Load() == 1 && co().Monthly == 8800 && co().Pending == 0, "missed receipt or duplicate charge")
	for range 3 {
		must(t, w.Observe(ctx, now+20))
	}
	view = co()
	expect(t, len(view.Alerts) == 2 && view.Notices == 2, "duplicate alerts %+v", view.Alerts)
	for _, alert := range view.Alerts {
		expect(t, alert.Level == "warning", "unexpected alarm")
		must(t, o.Do(ctx, "POST", "/v1/admin/alerts/"+alert.ID+"/ack", nil, nil))
	}
	must(t, w.Observe(ctx, now+3700))
	view = co()
	expect(t, view.Notices == 3 && len(view.Alerts) == 2, "escalation")
	for _, alert := range view.Alerts {
		if alert.Kind == "expiry" {
			expect(t, alert.Acknowledged == 0 && alert.Level == "critical", "expired alarm hidden")
		}
	}
	for range 3 {
		ok, e := w.Notify(ctx, now+4000)
		must(t, e)
		expect(t, ok, "message lost")
	}
	ok, e := w.Notify(ctx, now+4000)
	must(t, e)
	expect(t, !ok && co().Notices == 0, "queue not drained")
	w.MonthlyBudget = 10000
	must(t, w.Observe(ctx, now+3800))
	expect(t, len(co().Alerts) == 1, "budget did not resolve")
	t.Log("manual link CAS, ten confirms, one lost receipt, one reconciliation, 8800 cents, warning escalation once")
}

func TestRevokedCloudQueue(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	f.svc.Simulation = true
	op, staff := f.staffAccount(t, "revokecloud", "ops")
	var job api.ResourceJob
	in := api.ResourceRequest{Key: "permission", Spec: api.ResourceSpec{Provider: "lab", Account: "ops", Kind: "host", Name: "lab-01", Value: "192.0.2.8", Region: "lab", Monthly: 1}}
	must(t, op.Do(ctx, "POST", "/v1/admin/cloud/preview", in, &job))
	must(t, op.Do(ctx, "POST", "/v1/admin/cloud/confirm", api.Confirmation{ID: job.ID, Seal: job.Seal, Monthly: job.Spec.Monthly}, &job))
	expect(t, job.State == "queued", "not queued")
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/staff/"+staff.ID+"/disable", struct{}{}, nil))
	var state string
	must(t, f.db.QueryRow(ctx, "SELECT state||':'||reason FROM resource_jobs WHERE id=$1", job.ID).Scan(&state))
	expect(t, state == "expired:permission_revoked", "stale permission %s", state)
	var cloud ambiguousCloud
	w := operations.Worker{DB: f.db, Cloud: &cloud}
	issued, e := w.RunCloud(ctx, time.Now().Unix())
	must(t, e)
	expect(t, !issued && cloud.creates.Load() == 0, "dispatched after revocation")
}
