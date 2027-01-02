package control_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
)

const legacyGift = "AaBb1234GIFT0999"

func demoFCGift(code string) string {
	return api.Hash([]byte("fcboard/gift/v1\x00" + strings.ToLower(code)))
}

func communitySnapshot(t *testing.T) (control.FCBoardSnapshot, string) {
	t.Helper()
	x, credential := fcLoginSnapshot(t)
	at := x.Captured
	for _, n := range []int64{124, 125} {
		u := migratedUser(n)
		u.Hash = x.Users[0].Hash
		u.Staff = n == 125
		x.Users = append(x.Users, u)
		x.Rights.Members = append(x.Rights.Members, control.FCBoardEntitlement{User: n})
		x.Finance.Wallets = append(x.Finance.Wallets, control.FCBoardWallet{User: n})
	}
	// Two levels. The first is a direct commission. The second is posted to
	// the balance, with a matching memo in the old commission ledger.
	o := &x.Finance.Orders[0]
	o.Inviter = 124
	o.Rebate = 150
	o.Actual = 150
	o.RebateStatus = 2
	x.Finance.Wallets[1].Commission = 100
	x.Finance.Wallets[2].Balance = 50
	zero := int64(0)
	x.Finance.Entries = append(x.Finance.Entries,
		control.FCBoardEntry{ID: 2, User: 124, Order: 1, Number: o.Number, Pocket: "commission", Key: "commission_log:101", Event: "commission_income", Status: "completed", Amount: 100, Created: at - 19},
		control.FCBoardEntry{ID: 3, User: 125, Order: 1, Number: o.Number, Pocket: "commission", Key: "commission_log:102", Event: "commission_income", Status: "completed", Amount: 50, Before: &zero, After: &zero, Created: at - 19},
		control.FCBoardEntry{ID: 3, User: 125, Order: 1, Number: o.Number, Pocket: "balance", Key: "commission_log:102", Event: "referral_reward", Status: "completed", Amount: 50, Created: at - 19})
	one := int64(1)
	x.Community = &control.FCBoardCommunity{
		Terms: []control.FCBoardTerms{{User: 123, Sponsor: 124, Discount: 500, Rate: 1200, All: true}, {User: 124, Sponsor: 125}, {User: 125}},
		Codes: []control.FCBoardInvite{
			{ID: 1, User: 123, Code: "AbcdEf11", Created: at - 20}, {ID: 2, User: 123, Code: "AbcdEf22", Created: at - 10}, {ID: 3, User: 123, Code: "AbcdEf33", Created: at - 5, Status: 1},
		},
		Shares: []control.FCBoardShare{
			{ID: 101, User: 124, Buyer: 123, Number: o.Number, Amount: 100, Basis: o.Amount, Created: at - 19},
			{ID: 102, User: 125, Buyer: 123, Number: o.Number, Amount: 50, Basis: o.Amount, Created: at - 19},
		},
		Rewards: []control.FCBoardReward{{ID: 100, User: 124, Buyer: 123, Order: 1, Kind: "traffic", Key: "reward-101", Value: 10, State: "granted", Created: at - 19, Granted: at - 19}},
		Coupons: []control.FCBoardCoupon{
			{ID: 1, User: 123, Template: 1, Title: "Gift", Discount: "percent", Value: 15, Created: at - 10, From: at - 5, Until: at + 3600, State: "available", Plans: []int64{100}, Periods: []string{"quarter_price"}, Enabled: true},
			{ID: 2, User: 123, Template: 2, Title: "Used", Created: at - 1000, From: at - 1000, Until: at + 20, State: "used", Order: 1, Plans: []int64{}, Periods: []string{}},
		},
		Cards: []control.FCBoardCard{
			{ID: 1, Name: "credit", Kind: 1, Digest: demoFCGift(legacyGift), Suffix: "0999", Value: 300, Remaining: &one, Used: []int64{}, Until: at + 10000, Created: at - 100, Supported: true},
			{ID: 2, Name: "expired", Kind: 4, Digest: demoFCGift("old-expired"), Remaining: &zero, Used: []int64{123}, Created: at - 2000},
		},
		Redemptions: []control.FCBoardUse{{ID: 1, Card: 2, User: 123, Digest: demoFCGift("old-expired"), Kind: 4, At: at - 900}},
		Articles: []control.FCBoardArticle{
			{ID: 8, Kind: "guide", Locale: "zh-CN", Category: "帮助", CategoryEN: "Help", Title: "使用", TitleEN: "Guide", Body: "正文", BodyEN: "Example", Visible: true, Created: at - 5, Updated: at - 3},
			{ID: 9, Kind: "guide", Locale: "zh-CN", Title: "Restricted", Body: "{{subscribeUrl}}", Visible: true, Created: at - 5, Updated: at - 2},
			{ID: 8, Kind: "notice", Title: "公告", Body: "你好", Visible: true, Created: at - 10, Updated: at - 7},
		},
		Tickets: []control.FCBoardTicket{
			{ID: 81, User: 123, Subject: "First", Level: 1, Status: 1, Created: at - 900, Updated: at - 500, Messages: []control.FCBoardMessage{
				{ID: 1, User: 123, Text: "Question", At: at - 900, Updated: at - 900}, {ID: 2, User: 125, Text: "Staff answer", At: at - 600, Updated: at - 600}}},
			{ID: 99, User: 123, Subject: "Latest", Created: at - 15, Updated: at - 10, Messages: []control.FCBoardMessage{{ID: 3, User: 123, Text: "Open issue", At: at - 15, Updated: at - 15}}},
		},
	}
	return x, credential
}
func TestFCBoardCommunity(t *testing.T) {
	f := migrationFixture(t)
	ctx := t.Context()
	x, auth := communitySnapshot(t)
	r, e := f.svc.ImportFCBoard(ctx, &x, true)
	if e != nil {
		t.Fatal(r.Issues, e)
	}
	if r.Bank != 1250 || r.Commission != 200 || r.Invitations != 2 || r.InviteCodes != 1 || r.Shares != 2 || r.Rewards != 1 || r.ActiveCoupons != 1 || r.Coupons != 2 ||
		r.ActiveGifts != 1 || r.GiftCards != 2 || r.Redeemed != 1 || r.Articles != 3 || r.ReviewArticles != 1 || r.Tickets != 2 || r.Messages != 3 {
		t.Fatal(r)
	}
	r, e = f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	if !r.Replay {
		t.Fatal("replayed")
	}
	must(t, f.svc.Migrate(ctx))
	countFC(t, f, "SELECT count(*) FROM notification_events", 0)
	countFC(t, f, "SELECT count(*) FROM notices", 0)
	countFC(t, f, "SELECT count(*) FROM referral_rewards", 0)
	countFC(t, f, "SELECT count(*) FROM support_messages", 3)
	countFC(t, f, "SELECT count(*) FROM support_threads WHERE NOT closed AND member_seen>staff_seen AND round_no=2", 1)
	countFC(t, f, "SELECT count(*) FROM announcement_runs", 0)
	countFC(t, f, "SELECT count(*) FROM articles WHERE published", 0)
	countFC(t, f, "SELECT count(*) FROM accounts WHERE invite_code='AbcdEf22' AND member_bp=500 AND referral_bp=1200 AND all_orders", 1)
	countFC(t, f, `SELECT count(*) FROM coupons WHERE data->'discount'->>'value'='1500' AND data->'periods'->>0='3'`, 1)
	for _, v := range []struct{ path, part string }{
		{"invite/fetch", "AbcdEf22"}, {"knowledge/fetch?id=8&lang=en", "Example"}, {"notice/fetch", "你好"}, {"ticket/fetch?id=81", "Staff answer"}, {"ticket/fetch", "Latest"},
	} {
		st, b := fcRequest(t, f, "GET", "user/"+v.path, auth, "")
		if st != 200 || !bytes.Contains(b, []byte(v.part)) {
			t.Fatal(v.path, st)
		}
	}
	for _, url := range []string{"knowledge/fetch?id=9", "ticket/fetch?id=12"} {
		if st, _ := fcRequest(t, f, "GET", "user/"+url, auth, ""); st != 404 {
			t.Fatal("hidden", st)
		}
	}
	// The wallet API must continue to honor a supported single-use card after
	// the old API is retired. No credit is granted by import alone.
	member := f.device(t)
	_, e = member.Login(ctx, x.Users[0].Email, pass, "new")
	must(t, e)
	var prev api.GiftPreview
	must(t, member.Do(ctx, "POST", "/v1/wallet/gifts/preview", api.Code{Code: legacyGift}, &prev))
	if prev.Offer.Amount != 300 || prev.Mode != "balance" {
		t.Fatal("gift preview")
	}
	req := api.GiftRedeem{Code: legacyGift, Expected: prev.Version, Expires: prev.Expires}
	for range 2 {
		must(t, member.Do(ctx, "POST", "/v1/wallet/redeem", req, nil))
	}
	countFC(t, f, "SELECT count(*) FROM accounts WHERE balance=1500", 1)
	countFC(t, f, "SELECT count(*) FROM money_ledger WHERE event='gift'", 1)
}
func TestFCBoardLatestInviteOnly(t *testing.T) {
	f := migrationFixture(t)
	ctx := t.Context()
	x, _ := communitySnapshot(t)
	_, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	f.svc.SignupPlan = "test"
	register := func(name, invite string) error {
		return f.device(t).Do(ctx, "POST", "/v1/auth/register", api.Signup{Email: name + "@example.invalid", Password: pass, Invite: invite}, nil)
	}
	countFC(t, f, "SELECT count(*) FROM fcboard_invites", 1)
	if e = register("one", "AbcdEf11"); !errors.Is(e, api.Error{Code: "invalid_invite"}) {
		t.Fatal("superseded code", e)
	}
	must(t, register("two", "AbcdEf22"))
	if e = register("three", "AbcdEf33"); !errors.Is(e, api.Error{Code: "invalid_invite"}) {
		t.Fatal("disabled code", e)
	}
	countFC(t, f, "SELECT count(*) FROM accounts a JOIN accounts b ON b.id=a.inviter WHERE b.invite_code='AbcdEf22'", 1)
	_, e = f.db.Exec(ctx, "UPDATE accounts SET invite_code=DEFAULT WHERE invite_code='AbcdEf22'")
	must(t, e)
	if e = register("four", "AbcdEf22"); !errors.Is(e, api.Error{Code: "invalid_invite"}) {
		t.Fatal("stale link", e)
	}
}
func TestFCBoardCommunityConflicts(t *testing.T) {
	f := migrationFixture(t)
	for i, change := range []func(*control.FCBoardSnapshot){
		func(x *control.FCBoardSnapshot) { x.Community.Terms[2].Sponsor = 123 },
		func(x *control.FCBoardSnapshot) { x.Community.Codes[0].Code = x.Community.Codes[1].Code },
		func(x *control.FCBoardSnapshot) { x.Finance.Orders[0].RebateStatus = 0 },
		func(x *control.FCBoardSnapshot) { x.Finance.Orders[0].RebateStatus = 1 },
		func(x *control.FCBoardSnapshot) { x.Community.Shares[0].Amount++ },
		func(x *control.FCBoardSnapshot) { x.Finance.Entries[3].Key = "unlinked-receipt" },
		func(x *control.FCBoardSnapshot) { x.Finance.Entries[3].Event = "transfer_out" },
		func(x *control.FCBoardSnapshot) { x.Community.Rewards[0].State = "pending" },
		func(x *control.FCBoardSnapshot) { x.Finance.Entries[4].After = nil },
		func(x *control.FCBoardSnapshot) { x.Community.Coupons[0].State = "locked" },
		func(x *control.FCBoardSnapshot) { x.Community.Cards[0].Kind = 4 },
		func(x *control.FCBoardSnapshot) { x.Community.Cards[0].Remaining = nil },
		func(x *control.FCBoardSnapshot) { x.Community.Cards[0].From = x.Captured + 10 },
		func(x *control.FCBoardSnapshot) { x.Community.Redemptions = []control.FCBoardUse{} },
		func(x *control.FCBoardSnapshot) { x.Community.Tickets[0].Status = 0 },
		func(x *control.FCBoardSnapshot) { x.Community.Tickets[0].Messages[1].User = 124 },
	} {
		x, _ := communitySnapshot(t)
		change(&x)
		r, e := f.svc.ImportFCBoard(t.Context(), &x, true)
		if !errors.Is(e, control.ErrFCBoardConflict) || len(r.Issues) == 0 {
			t.Fatal(i, e)
		}
		countFC(t, f, "SELECT count(*) FROM fcboard_users", 0)
	}
}

func TestFCBoardOwnedHistory(t *testing.T) {
	f := migrationFixture(t)
	x, auth := communitySnapshot(t)
	auth2 := strings.Repeat("payee", 8)
	x.Sessions = append(x.Sessions, control.FCBoardSession{User: 124, Digest: api.Hash([]byte(auth2)), Expires: x.Sessions[0].Expires})
	ctx := t.Context()
	_, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	must(t, f.svc.Migrate(ctx))
	for _, check := range []struct{ path, auth, fragment string }{
		{"invite/details", auth2, `"get_amount":100`}, {"invite/ledger?type=income", auth2, `"get_amount":100`},
		{"invite/details", auth, `"total":0`}, {"giftcard/redemptions", auth2, `"total":0`},
		{"giftcard/redemptions", auth, `"type":4`}, {"giftcard/redemptions?current=3", auth, `"data":[]`},
	} {
		st, body := fcRequest(t, f, "GET", "user/"+check.path, check.auth, "")
		if st != 200 || !bytes.Contains(body, []byte(check.fragment)) || bytes.Contains(body, []byte("digest")) || bytes.Contains(body, []byte("source_key")) {
			t.Fatal(check.path, st)
		}
	}
	countFC(t, f, "SELECT coalesce(sum(net),0) FROM reward_history", 150)
	countFC(t, f, "SELECT count(*) FROM referral_rewards", 0)
	countFC(t, f, "SELECT count(*) FROM reward_history WHERE settled>0", 2)
	for i, u := range x.Users[:2] {
		m := f.device(t)
		_, e = m.Login(ctx, u.Email, pass, "new")
		must(t, e)
		var g []api.GiftCardRecord
		var rewards []api.RewardRecord
		must(t, m.Do(ctx, "GET", "/v1/wallet/gifts", nil, &g))
		must(t, m.Do(ctx, "GET", "/v1/wallet/rewards", nil, &rewards))
		if i == 0 && (len(rewards) != 0 || len(g) != 1 || g[0].Offer.Kind != "legacy_reset" || g[0].State != "redeemed") ||
			i == 1 && (len(g) != 0 || len(rewards) != 1 || rewards[0].Net != 100 || rewards[0].Email != "" || rewards[0].Order != "") {
			t.Fatal("incorrect owner history", i)
		}
	}
}
