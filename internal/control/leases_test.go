package control_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/operations"
)

type heldCloud struct {
	operations.Lab
	created chan struct{}
	finish  chan struct{}
}

func (c heldCloud) Create(ctx context.Context, j api.ResourceJob) (operations.Receipt, error) {
	r, e := c.Lab.Create(ctx, j)
	close(c.created)
	select {
	case <-c.finish:
	case <-ctx.Done():
		return operations.Receipt{}, ctx.Err()
	}
	return r, e
}

type failedDelivery struct{ calls atomic.Int32 }

func (d *failedDelivery) Send(context.Context, api.Notice) error {
	d.calls.Add(1)
	return context.DeadlineExceeded
}
func TestAbandonedLease(t *testing.T) {
	f := newFixture(t, time.Minute)
	f.svc.Simulation = true
	ctx := t.Context()
	now := time.Now().Unix()
	ops, _ := f.staffAccount(t, "reconcile", "ops")
	enqueue := func(name string) api.ResourceJob {
		j := api.ResourceJob{}
		v := api.ResourceRequest{Key: name, Spec: api.ResourceSpec{Provider: "lab", Name: name, Kind: "host", Account: "lab", Value: "198.51.100.42", Region: "lab"}}
		must(t, ops.Do(ctx, "POST", "/v1/admin/cloud/preview", v, &j))
		must(t, ops.Do(ctx, "POST", "/v1/admin/cloud/confirm", api.Confirmation{ID: j.ID, Seal: j.Seal, Monthly: j.Spec.Monthly}, &j))
		return j
	}
	check := func(j api.ResourceJob, want string) {
		var state string
		must(t, f.db.QueryRow(ctx, "SELECT state FROM resource_jobs WHERE id=$1", j.ID).Scan(&state))
		expect(t, want == state, "want %s got %s", want, state)
	}
	p := heldCloud{operations.Lab{DB: f.db}, make(chan struct{}), make(chan struct{})}
	w := operations.Worker{DB: f.db, Cloud: p}
	first := enqueue("first")
	done := make(chan error, 1)
	go func() { _, e := w.RunCloud(ctx, now); done <- e }()
	select {
	case <-p.created:
	case <-time.After(5 * time.Second):
		t.Fatal("create never started")
	}
	ok, e := w.RunCloud(ctx, now+10)
	must(t, e)
	expect(t, !ok, "lease stolen too early")
	ok, e = w.RunCloud(ctx, now+61)
	must(t, e)
	expect(t, ok, "no recovery")
	close(p.finish)
	expect(t, errors.Is(<-done, operations.ErrLease), "stale response changed record")
	check(first, "active")
	second := enqueue("second")
	_, e = f.db.Exec(ctx, "UPDATE resource_jobs SET state='applying',due=$2,lease='gone' WHERE id=$1", second.ID, now+5)
	must(t, e)
	w.Cloud = p.Lab
	for i := 1; i <= 5; i++ {
		_, e = w.RunCloud(ctx, now+int64(i*70))
		must(t, e)
	}
	check(second, "review")
	must(t, ops.Do(ctx, "POST", "/v1/admin/cloud/"+second.ID+"/reconcile", nil, nil))
	_, e = w.RunCloud(ctx, now+400)
	must(t, e)
	check(second, "checking")
	var receipts int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM lab_receipts").Scan(&receipts))
	expect(t, receipts == 1, "recovery placed another order")
	_, e = p.Lab.Create(ctx, second)
	must(t, e)
	_, e = w.RunCloud(ctx, now+450)
	must(t, e)
	check(second, "active")
	third := enqueue("third")
	_, e = w.RunCloud(ctx, now+1000)
	must(t, e)
	check(third, "expired")
	fourth := enqueue("fourth")
	_, e = f.db.Exec(ctx, "UPDATE resource_jobs SET spec=jsonb_set(spec,'{monthly}','1') WHERE id=$1", fourth.ID)
	must(t, e)
	_, e = w.RunCloud(ctx, now+10)
	must(t, e)
	check(fourth, "review")
	t.Log("late response fenced, abandoned create used lookup only, expired quote and altered cost refused")
}
func TestNoticeRecovery(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	now := time.Now().Unix()
	ops, _ := f.staffAccount(t, "notifications", "ops")
	_, e := f.db.Exec(ctx, `INSERT INTO notices(id,topic,ref,audience,created) VALUES ('n1','message','7','customer',$1)`, now)
	must(t, e)
	delivery := &failedDelivery{}
	w := operations.Worker{DB: f.db, Delivery: delivery}
	for i := 0; i < 6; i++ {
		ok, e := w.Notify(ctx, now+int64(i*512))
		must(t, e)
		expect(t, ok, "notice not acquired")
	}
	ok, e := w.Notify(ctx, now+8000)
	must(t, e)
	expect(t, !ok && delivery.calls.Load() == 6, "failed notice retried")
	must(t, w.Observe(ctx, now+8000))
	var v api.CloudOverview
	must(t, ops.Do(ctx, "GET", "/v1/admin/cloud", nil, &v))
	expect(t, v.Failed == 1 && len(v.Backlog) == 1 && v.Backlog[0].ID == "n1" && len(v.Alerts) == 1, "failed notification hidden")
	must(t, ops.Do(ctx, "POST", "/v1/admin/notices/n1/retry", nil, nil))
	expect(t, ops.Do(ctx, "POST", "/v1/admin/notices/n1/retry", nil, nil) != nil, "queued notice requeued")
	box := operations.Mailbox{DB: f.db}
	must(t, box.Send(ctx, v.Backlog[0]))
	_, e = f.db.Exec(ctx, "UPDATE notices SET state='sending',lease='stale' WHERE id='n1'")
	must(t, e)
	w.Delivery = box
	for range 2 {
		ok, e = w.Notify(ctx, now+9000)
		must(t, e)
		expect(t, ok, "lost retry")
	}
	var count int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM mailbox").Scan(&count))
	expect(t, count == 2, "duplicate local delivery")
	must(t, w.Observe(ctx, now+9010))
	must(t, ops.Do(ctx, "GET", "/v1/admin/cloud", nil, &v))
	expect(t, len(v.Alerts) == 0 && v.Failed == 0 && v.Notices == 0, "didn't resolve")
}
