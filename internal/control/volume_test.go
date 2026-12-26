//go:build volume

package control_test

import (
	"testing"
	"time"

	"fastcat.local/platform/api"
)

// Exercise the actual HTTP handlers and database with a large but fully
// synthetic membership. This deliberately uses the isolated schema fixture.
func TestCampaignVolume(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	now := time.Now().Unix()
	const total = 40831
	seed := func(first, last int) {
		t.Helper()
		_, err := f.db.Exec(ctx, `INSERT INTO accounts(id,email,secret,plan_id,expires,rekey,invite_code)
  SELECT 'load-'||i,'test-'||i||'@example.invalid',''::bytea,'test',$1,true,'test-'||i
  FROM generate_series($2::int,$3::int) i`, now+86400, first, last)
		must(t, err)
	}
	seed(2, total)
	b := api.CouponBatch{Key: "one", Scope: "emails", Emails: []string{mail}, Offer: api.Coupon{Title: "volume", From: now, Until: now + 3600, Discount: api.Discount{Type: "percent", Value: 1000}}}
	var review api.BatchReview
	preview := func() error { return f.admin.Do(ctx, "POST", "/v1/admin/campaigns/preview", b, &review) }
	issue := func() error {
		return f.admin.Do(ctx, "POST", "/v1/admin/campaigns/issue", api.BatchApproval{Batch: b, Review: review}, nil)
	}
	verify := func(n int) {
		t.Helper()
		var found, users int
		must(t, f.db.QueryRow(ctx, "SELECT count(*),count(distinct account_id) FROM coupon_recipients WHERE batch_id=$1", b.Key).Scan(&found, &users))
		expect(t, n == found && found == users, "expected %d recipients, got %d vouchers for %d users", n, found, users)
	}
	must(t, preview())
	expect(t, review.Count == 1, "one address expanded to %d recipients", review.Count)
	must(t, issue())
	verify(1)
	b.Key, b.Scope, b.Emails = "many", "all", nil
	must(t, preview())
	expect(t, review.Count == total, "wrong total %d", review.Count)
	start := time.Now()
	must(t, issue())
	elapsed := time.Since(start)
	must(t, issue())
	verify(total)
	t.Logf("single=1 explicit_all=%d first_issue=%s retry_duplicates=0", total, elapsed)
	seed(total+1, 50001)
	b.Key = "blocked"
	expect(t, preview() != nil, "oversize batch was accepted")
	expect(t, issue() != nil, "oversize batch passed with stale preview")
	verify(0)
}
