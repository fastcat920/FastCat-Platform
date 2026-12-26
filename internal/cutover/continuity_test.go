package cutover_test

import (
	"bytes"
	"errors"
	"fastcat.local/platform/internal/cutover"
	"fastcat.local/platform/internal/experience"
	"fastcat.local/platform/internal/rehearsal"
	"os"
	"testing"
)

// Exercise new rows that did not exist in the original snapshot. Use raw
// writes only in a disposable schema to model delayed or inconsistent commits.
func TestSwitchExtensions(t *testing.T) {
	ctx := t.Context()
	dsn := os.Getenv("FCP_TEST_DB")
	if dsn == "" {
		t.Skip("isolated database required")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	expect := func(err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Fatalf("got %v want %v", err, want)
		}
	}
	must(experience.Run(ctx, "127.0.0.1", dsn, true, func(sc experience.Scene) error {
		db := sc.API.DB
		m := cutover.Manager{DB: db}
		x, _, err := rehearsal.Example(20)
		must(err)
		acct := x.Accounts[0]
		s, err := x.Check()
		must(err)
		_, err = m.Stage(ctx, x, s.Digest)
		must(err)
		audit := func() (cutover.Evidence, error) { return m.Audit(ctx, x.Batch, 1) }
		check := func(want error) { t.Helper(); _, e := audit(); expect(e, want) }
		w, err := audit()
		must(err)
		_, err = m.Move(ctx, cutover.Activate, w)
		must(err)
		var uid string
		must(db.QueryRow(ctx, "SELECT account_id FROM handover_members WHERE old_id=$1", acct.ID).Scan(&uid))
		write := func(stmt string, args ...any) {
			t.Helper()
			tag, err := db.Exec(ctx, stmt, args...)
			must(err)
			if tag.RowsAffected() != 1 {
				t.Fatal("expected one row", stmt)
			}
		}
		write("INSERT INTO devices(id,account_id,name,public_key) VALUES('dev',$1,'lab','device-secret')", uid)
		write("INSERT INTO sessions(digest,device_id,expires) VALUES('ss-secret','dev',9999999999)")
		write("INSERT INTO grants(id,session_digest,line_id,agent_id,expires,period,rate_bp) SELECT 'gr-secret','ss-secret',id,agent_id,9999999999,3,12500 FROM lines WHERE id='pair'")
		write("INSERT INTO usage_batches(agent_id,batch_id,grant_id,up,down,billed) SELECT agent_id,'marker',id,1,1,2 FROM grants WHERE id='gr-secret'")
		write("INSERT INTO usage_carry(account_id,period,fraction) VALUES($1,3,5000)", uid)
		write("UPDATE accounts SET used=used+2,avatar=$2 WHERE id=$1", uid, acct.History[0].Photo)
		check(nil)
		write("UPDATE usage_carry SET fraction=5001 WHERE account_id=$1", uid)
		check(cutover.ErrMismatch)
		write("UPDATE usage_carry SET fraction=5000 WHERE account_id=$1", uid)
		write("INSERT INTO usage_carry VALUES($1,2,10)", uid)
		check(cutover.ErrMismatch)
		write("DELETE FROM usage_carry WHERE account_id=$1 AND period=2", uid)
		write("UPDATE usage_batches SET billed=3 WHERE batch_id='marker'")
		write("UPDATE accounts SET used=used+1 WHERE id=$1", uid)
		check(cutover.ErrMismatch)
		write("UPDATE usage_batches SET billed=2 WHERE batch_id='marker'")
		write("UPDATE accounts SET used=used-1 WHERE id=$1", uid)
		check(nil)
		write("UPDATE orders SET payment_ref='private-payment' WHERE account_id=$1", uid)
		write("INSERT INTO refunds(reference,order_id,amount,created,state) SELECT 'case',id,500,1,'review' FROM orders WHERE account_id=$1", uid)
		check(cutover.ErrHold)
		write("UPDATE refunds SET state='preserved',reviewed_at=2,reviewer='private-seat' WHERE reference='case'")
		check(nil)
		write("INSERT INTO refunds(reference,order_id,amount,created,state) SELECT 'extra',id,1201,1,'review' FROM orders WHERE account_id=$1", uid)
		check(cutover.ErrMismatch)
		write("DELETE FROM refunds WHERE reference='extra'")
		write("INSERT INTO coupon_batches(id,author,title,created,approved_digest,request_hash,recipients) VALUES('camp','private-seat','lab',3,'a','b',2)")
		write("INSERT INTO coupon_recipients(batch_id,account_id,coupon_id) SELECT 'camp',account_id,id FROM coupons WHERE account_id=$1 AND used IS NULL", uid)
		check(cutover.ErrMismatch)
		write("UPDATE coupon_batches SET recipients=1 WHERE id='camp'")
		check(nil)
		write("INSERT INTO staff(id,email,name,role,secret) VALUES('private-seat','seat@example.invalid','agent','support','demo-secret')")
		write("INSERT INTO support_tickets(id,thread_id,topic,urgent,opened,opened_by) SELECT 'claim',id,'demo',true,4,'private-seat' FROM support_threads WHERE account_id=$1", uid)
		check(cutover.ErrHold)
		write("UPDATE support_tickets SET resolved=5,resolved_by='private-seat' WHERE id='claim'")
		write("INSERT INTO identity_challenges(account_id,purpose,recipient,nonce,issued,expires,due) VALUES($1,'email','check@example.invalid','challenge-secret',1,9999999999,1)", uid)
		qr := "INSERT INTO qr_sessions(id,name,check_code,expires,public_key,approver) VALUES('qr','test','qr-secret',9999999999,'test','ss-secret')"
		write(qr)
		w, err = audit()
		must(err)
		w, err = m.Move(ctx, cutover.Pause, w)
		must(err)
		var clean bool
		must(db.QueryRow(ctx, `SELECT NOT EXISTS(SELECT 1 FROM qr_sessions WHERE id='qr')
   AND NOT EXISTS(SELECT 1 FROM identity_challenges WHERE account_id=$1)
   AND EXISTS(SELECT 1 FROM sessions WHERE digest='ss-secret' AND revoked)`, uid).Scan(&clean))
		if !clean {
			t.Fatal("access survived pause")
		}
		for _, late := range []string{
			"DELETE FROM usage_batches WHERE batch_id='marker'",
			"UPDATE refunds SET amount=10 WHERE reference='case'",
			"UPDATE coupon_recipients SET batch_id=batch_id WHERE batch_id='camp'",
			"UPDATE support_tickets SET urgent=false WHERE id='claim'",
			"UPDATE usage_carry SET fraction=0 WHERE period=3",
			"DELETE FROM support_images WHERE id IN(SELECT h.file_id FROM support_messages h JOIN support_tickets t ON t.thread_id=h.thread_id WHERE t.id='claim')",
			"UPDATE devices SET account_id=(SELECT id FROM accounts WHERE email='pair@example.invalid') WHERE id='dev'",
			qr,
		} {
			var state interface{ SQLState() string }
			_, e := db.Exec(ctx, late)
			if !errors.As(e, &state) || state.SQLState() != "FC001" {
				t.Fatalf("late write %q: %v", late, e)
			}
		}
		b, err := m.Backfill(ctx, x.Batch, 1)
		must(err)
		must(b.Recheck())
		var returned bytes.Buffer
		for _, r := range b.Rows {
			returned.Write(r.Data)
			returned.WriteByte(10)
		}
		raw := returned.Bytes()
		must(w.VerifyReturn(bytes.NewReader(raw)))
		for _, key := range []string{"avatar", "carry", "refunds", "campaigns", "tickets", "metering"} {
			field := []byte(`"` + key + `"`)
			if !bytes.Contains(raw, field) {
				t.Fatalf("lost %s", key)
			}
			expect(w.VerifyReturn(bytes.NewReader(bytes.Replace(raw, field, []byte(`"dropped"`), 1))), cutover.ErrMismatch)
		}
		for _, key := range []string{"private-seat", "private-payment", "-secret", "@example.invalid"} {
			if bytes.Contains(raw, []byte(key)) {
				t.Fatalf("internal value %s leaked", key)
			}
		}
		bad := b
		bad.Balance++
		expect(bad.Recheck(), cutover.ErrMismatch)
		bad = b
		bad.Owner = "live"
		expect(bad.Recheck(), cutover.ErrState)
		bad = b
		bad.Rows = append([]cutover.Record(nil), b.Rows...)
		// Swap only the external correspondence, preserving every byte and hash.
		bad.Rows[0].ID = bad.Rows[1].ID
		bad.Rows[0].Target = bad.Rows[1].Target
		expect(bad.Recheck(), cutover.ErrMismatch)
		return nil
	}))
}
