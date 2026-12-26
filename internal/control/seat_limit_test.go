package control_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func TestSeatCapabilitiesAreLive(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	c, who := f.staffAccount(t, "restricted", "support")
	must(t, c.Do(ctx, "GET", "/v1/admin/navigation", nil, nil))
	noticeExec(t, f, "INSERT INTO notification_duty(staff_id,capabilities) VALUES($1,'{}') ON CONFLICT (staff_id) DO UPDATE SET capabilities='{}'", who.ID)
	for _, path := range []string{"ai/draft", "draft", "test/diagnose", "test/refresh"} {
		err := c.Do(ctx, "POST", "/v1/admin/support/"+path, nil, nil)
		if !errors.Is(err, api.Error{Code: "forbidden"}) {
			t.Errorf("%s not denied: %v", path, err)
		}
	}
	must(t, c.Do(ctx, "GET", "/v1/admin/support", nil, nil))
}

func TestSeatManualClaimCapacity(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	seat, who := f.staffAccount(t, "manual-limit", "support")
	must(t, seat.Do(ctx, "POST", "/v1/admin/support/duty", map[string]any{"mode": "on", "capacity": 1, "revision": 0}, nil))
	var ids [2]string
	for i := range ids {
		g := f.guestClient(t)
		var th api.Thread
		must(t, g.Do(ctx, "POST", "/v1/support/open", nil, &th))
		must(t, g.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: "hello", Text: "help"}, nil))
		ids[i] = th.ID
	}
	claim := func(id string) error { return seat.Do(ctx, "POST", "/v1/admin/support/"+id+"/claim", nil, nil) }
	var wg sync.WaitGroup
	var errs [2]error
	for i := range ids {
		wg.Go(func() { errs[i] = claim(ids[i]) })
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("expected a single owner slot: %v", errs)
	}
	if errs[0] != nil {
		ids[0], ids[1] = ids[1], ids[0]
	}
	must(t, claim(ids[0])) // retry at capacity is idempotent
	noticeCount(t, f, "SELECT count(*) FROM support_threads WHERE assigned=$1", 1, who.ID)
	must(t, seat.Do(ctx, "POST", "/v1/admin/support/"+ids[0]+"/close", nil, nil))
	must(t, claim(ids[1]))
	noticeExec(t, f, "UPDATE notification_duty SET seat_enabled=false WHERE staff_id=$1", who.ID)
	expect(t, seat.Do(ctx, "GET", "/v1/admin/support", nil, nil) != nil, "disabled employee retained queue")
	must(t, seat.Do(ctx, "GET", "/v1/admin/navigation", nil, nil))
}
