package cutover_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"fastcat.local/platform/internal/cutover"
	"fastcat.local/platform/internal/rehearsal"
)

func TestOfflineChecks(t *testing.T) {
	x, _, e := rehearsal.Example(20)
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(x)
	_, s, e := cutover.Parse(raw)
	if e != nil || s.Accounts != 20 || s.Waves != 3 || s.Images != 5 || s.Messages != 10 || s.Coupons != 40 || s.Paid != 34000 {
		t.Fatal(s, e)
	}
	for _, field := range []string{`"token":"a"`, `"uuid":"a"`, `"session":"a"`, `"FORMAT":"fastcat.handoff.v1"`, `"format":"fastcat.handoff.v1"`} {
		extra := bytes.Replace(raw, []byte("{"), []byte("{"+field+","), 1)
		if _, _, e := cutover.Parse(extra); !errors.Is(e, cutover.ErrManifest) {
			t.Fatal("unexpected field accepted")
		}
	}
	for _, test := range []struct {
		name   string
		mutate func(*cutover.Export)
		cause  error
	}{
		{"unmapped", func(v *cutover.Export) { v.Unmapped = []string{"external-egress-1"} }, cutover.ErrHold},
		{"missing_grants", func(v *cutover.Export) { v.Accounts[0].SourceLines = nil }, cutover.ErrHold},
		{"wider_route", func(v *cutover.Export) { v.Accounts[0].SourceLines = &[]string{} }, cutover.ErrHold},
		{"duplicate_grant", func(v *cutover.Export) { v.Accounts[0].SourceLines = &[]string{"entry-1", "entry-1"} }, cutover.ErrManifest},
		{"unsafe_password", func(v *cutover.Export) { v.Accounts[0].Credential = "" }, cutover.ErrHold},
		{"inviter_cycle", func(v *cutover.Export) { v.Accounts[0].Inviter = v.Accounts[1].ID }, cutover.ErrManifest},
		{"wrong_wave", func(v *cutover.Export) { v.Accounts[0].Wave = 2 }, cutover.ErrManifest},
		{"duplicate", func(v *cutover.Export) { v.Accounts[0].Email = v.Accounts[1].Email }, cutover.ErrManifest},
		{"wrong_withdraw", func(v *cutover.Export) { v.Accounts[1].Withdrawals[0].Amount++ }, cutover.ErrMismatch},
		{"missing_refund", func(v *cutover.Export) { v.Accounts[1].Withdrawals[0].State = "declined" }, cutover.ErrMismatch},
		{"missing_order_debit", func(v *cutover.Export) { p := &v.Accounts[2].Orders[0].Quote; p.Payable--; p.Balance++ }, cutover.ErrMismatch},
		{"unmatched_deposit", func(v *cutover.Export) { v.Accounts[1].Ledger[0].Event = "deposit" }, cutover.ErrMismatch},
		{"unmatched_transfer", func(v *cutover.Export) { v.Accounts[1].Ledger[0].Event = "transfer" }, cutover.ErrMismatch},
		{"wrong_invitee", func(v *cutover.Export) {
			l := &v.Accounts[0].Ledger[1]
			l.Event = "referral"
			l.Reference = v.Accounts[3].Orders[0].ID
		}, cutover.ErrMismatch},
		{"wallet", func(v *cutover.Export) { v.Accounts[1].Commission++ }, cutover.ErrMismatch},
		{"order", func(v *cutover.Export) { v.Accounts[2].Orders[0].Quote.Final-- }, cutover.ErrMismatch},
		{"pending", func(v *cutover.Export) { v.Accounts[2].Orders[0].State = "pending" }, cutover.ErrHold},
		{"attachment", func(v *cutover.Export) { v.Accounts[0].History[0].Photo[0]++ }, cutover.ErrMismatch},
		{"voucher", func(v *cutover.Export) { v.Accounts[3].Gifts[0].Redeemed = false }, cutover.ErrHold},
		{"withdrawal", func(v *cutover.Export) { v.Accounts[4].Withdrawals[0].State = "requested" }, cutover.ErrHold},
		{"coupon", func(v *cutover.Export) { v.Accounts[4].Coupons[0].Used = "" }, cutover.ErrMismatch},
	} {
		t.Run(test.name, func(t *testing.T) {
			var v cutover.Export
			if e := json.Unmarshal(raw, &v); e != nil {
				t.Fatal(e)
			}
			test.mutate(&v)
			if _, e := v.Check(); !errors.Is(e, test.cause) {
				t.Fatalf("wanted %v, got %v", test.cause, e)
			}
		})
	}
}
