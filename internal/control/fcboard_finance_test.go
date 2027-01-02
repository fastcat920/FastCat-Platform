package control_test

import (
	"crypto/md5"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/checkout"
	"fastcat.local/platform/internal/control"
	"fmt"
	"io"
	"net/url"
	"strings"
	"testing"
	"time"
)

const fcExampleOrder = "2026121512000012345610123"

func fcMoney(t *testing.T) control.FCBoardSnapshot {
	x := fcRights(t)
	o := control.FCBoardOrder{ID: 1, User: 123, Plan: 100, Type: 1, Number: fcExampleOrder, Reference: "demo_tx_1", Payment: 99, Status: 4,
		Period: "month_price", Amount: 1500, Fee: 11, Balance: 500, Coupon: 100, Flash: 150, Discount: 300, Created: x.Captured - 400, Paid: x.Captured - 300, Updated: x.Captured - 100, Sources: []int64{}}
	o2 := control.FCBoardOrder{ID: 2, User: 123, Plan: 100, Type: 3, Number: "2026122000000012345610111", Status: 3,
		Period: "quarter_price", Credit: 2100, Returned: 500, Created: x.Captured - 200, Paid: x.Captured - 100, Updated: x.Captured - 100, Sources: []int64{1}}
	o3 := control.FCBoardOrder{ID: 3, User: 123, Plan: 0, Type: 9, Number: "cancelled1", Status: 2, Amount: 600, Period: "deposit", Created: x.Captured - 20, Updated: x.Captured - 2, Sources: []int64{}}
	before, after := int64(1200), int64(700)
	x.Finance = &control.FCBoardFinance{Currency: "CNY", Orders: []control.FCBoardOrder{o, o2, o3}, Wallets: []control.FCBoardWallet{
		{User: 123, InitialBalance: 1200, Balance: 1200, Commission: 100}},
		Entries: []control.FCBoardEntry{
			{ID: 1, User: 123, Order: 1, Number: fcExampleOrder, Pocket: "balance", Event: "pay", Key: "order:1", Amount: -500, Created: x.Captured - 400, Before: &before, After: &after, Status: "completed"},
			{ID: 2, User: 123, Order: 2, Pocket: "balance", Event: "change_return", Key: "return:2", Amount: 500, Created: x.Captured - 100, Status: "completed"},
			{ID: 1, User: 123, Pocket: "commission", Event: "credit", Key: "invite:3", Amount: 100, Created: x.Captured - 100, Status: "completed"}}}
	return x
}
func TestFCBoardFinance(t *testing.T) {
	f := migrationFixture(t)
	x := fcMoney(t)
	ctx := t.Context()
	r, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	if r.Orders != 3 || r.Credited != 1 || r.Bank != 1200 || r.Commission != 100 || r.Paid != 1511 || r.Ledger != 3 {
		t.Fatal(r)
	}
	_, e = f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	must(t, f.svc.Migrate(ctx))
	countFC(t, f, "SELECT count(*) FROM fcboard_orders", 3)
	countFC(t, f, "SELECT count(*) FROM accounts WHERE commission=100 AND balance=1200 AND used=7111", 1)
	countFC(t, f, "SELECT count(*) FROM money_ledger WHERE event LIKE 'history_%'", 4)
	countFC(t, f, "SELECT sum(delta) FROM money_ledger WHERE event LIKE 'history_%' AND pocket='balance'", 1200)
	countFC(t, f, "SELECT count(*) FROM refunds", 0)
	c := f.device(t)
	_, e = c.Login(ctx, x.Users[0].Email, pass, "old-wallet")
	must(t, e)
	var orders []api.Order
	must(t, c.Do(ctx, "GET", "/v1/orders", nil, &orders))
	if len(orders) != 3 || orders[2].Number != fcExampleOrder || orders[2].Quote.Original != 2300 || orders[2].Quote.Member != 50 ||
		orders[1].Quote.Returned != 500 || orders[1].Refunded != 0 || orders[0].State != "cancelled" {
		t.Fatal("receipt mismatch", orders)
	}
}
func TestFCBoardFinanceBlocks(t *testing.T) {
	f := migrationFixture(t)
	for _, edit := range []func(*control.FCBoardFinance){
		func(v *control.FCBoardFinance) { v.Orders[0].Status = 0 },
		func(v *control.FCBoardFinance) { v.Orders[1].Status = 1 },
		func(v *control.FCBoardFinance) { v.Orders[0].Number = v.Orders[2].Number },
		func(v *control.FCBoardFinance) { v.Orders[1].Sources = []int64{3} },
		func(v *control.FCBoardFinance) { v.Orders[1].Payment = 99; v.Orders[1].Reference = "demo_tx_1" },
		func(v *control.FCBoardFinance) { v.Wallets[0].Balance++ },
		func(v *control.FCBoardFinance) { v.Entries[0].Amount = -501 },
		func(v *control.FCBoardFinance) { v.Entries[0].Status = "pending" },
		func(v *control.FCBoardFinance) { v.Entries = append(v.Entries, v.Entries[1]) },
		func(v *control.FCBoardFinance) { v.Currency = "USD" },
	} {
		x := fcMoney(t)
		edit(x.Finance)
		r, e := f.svc.ImportFCBoard(t.Context(), &x, true)
		if !errors.Is(e, control.ErrFCBoardConflict) || len(r.Issues) == 0 {
			t.Fatal(r, e)
		}
		countFC(t, f, "SELECT count(*) FROM fcboard_import", 0)
		countFC(t, f, "SELECT count(*) FROM fcboard_orders", 0)
		countFC(t, f, "SELECT count(*) FROM money_ledger WHERE event LIKE 'history_%'", 0)
	}
}
func TestFCBoardEPayReplay(t *testing.T) {
	f := migrationFixture(t)
	x := fcMoney(t)
	_, e := f.svc.ImportFCBoard(t.Context(), &x, true)
	must(t, e)
	const secret = "lab-only-credential"
	f.svc.FCBoard.Payments = map[string]control.FCBoardEPay{"channel": {Source: x.Source, ID: 99, Channel: checkout.EPay{PID: "1024", Key: secret, URL: "https://pay.invalid", Origin: "https://merchant.invalid", Type: "wxpay"}}}
	call := func(amount, number, reference, key string, post bool) string {
		v := url.Values{"pid": {"1024"}, "trade_status": {"TRADE_SUCCESS"}, "money": {amount}, "out_trade_no": {number}, "trade_no": {reference}, "type": {"wxpay"}}
		v.Set("sign", fmt.Sprintf("%x", md5.Sum([]byte(v.Encode()+key))))
		v.Set("sign_type", "MD5")
		addr := f.server.URL + "/api/v1/guest/payment/notify/EPay/channel"
		var rc io.ReadCloser
		if post {
			resp, err := f.server.Client().Post(addr, "application/x-www-form-urlencoded", strings.NewReader(v.Encode()))
			must(t, err)
			rc = resp.Body
		} else {
			resp, err := f.server.Client().Get(addr + "?" + v.Encode())
			must(t, err)
			rc = resp.Body
		}
		defer rc.Close()
		b, e := io.ReadAll(rc)
		must(t, e)
		return string(b)
	}
	for _, post := range []bool{true, false} {
		if call("15.11", fcExampleOrder, "demo_tx_1", secret, post) != "success" ||
			call("15.10", fcExampleOrder, "demo_tx_1", secret, post) != "fail" ||
			call("15.11", fcExampleOrder, "demo_tx_1", "invalid", post) != "fail" ||
			call("15.11", fcExampleOrder, "other_tx", secret, post) != "fail" {
			t.Fatal("replay response")
		}
	}
	countFC(t, f, "SELECT count(*) FROM fcboard_payment_checks WHERE outcome='verified_duplicate'", 1)
	countFC(t, f, "SELECT count(*) FROM fcboard_payment_checks WHERE outcome='manual_review'", 2)
	countFC(t, f, "SELECT count(*) FROM money_ledger WHERE event LIKE 'history_%'", 4)
	countFC(t, f, "SELECT count(*) FROM accounts WHERE used=7111 AND balance=1200 AND commission=100", 1)
}

func TestFCBoardCreditPeriods(t *testing.T) {
	f := migrationFixture(t)
	x := fcMoney(t)
	x.Source = "fcboard-data-credit"
	start := time.Unix(x.Finance.Orders[1].Paid, 0).In(time.FixedZone("Shanghai", 28800))
	expiry := start.AddDate(0, 3, 0).Unix()
	x.Rights.Members[0].Expires = &expiry
	ctx := t.Context()
	_, err := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, err)
	check := func() {
		countFC(t, f, `SELECT count(*) FROM order_periods p JOIN fcboard_orders f USING(order_id) WHERE f.legacy_id=2 AND p.starts>=$1 AND p.ends<=$2`, 3, start.Unix(), expiry)
		countFC(t, f, "SELECT count(*) FROM order_periods p JOIN fcboard_orders f USING(order_id) WHERE f.legacy_id=1", 0)
	}
	check()
	_, err = f.db.Exec(ctx, "DELETE FROM order_periods; UPDATE fcboard_import SET periods_checked=false")
	must(t, err)
	must(t, f.svc.Migrate(ctx))
	must(t, f.svc.Migrate(ctx))
	check()

	f.svc.PaymentKey = secureRandom(32)
	sale := saleFixture{fixture: f, t: t, user: f.device(t)}
	_, err = sale.user.Login(ctx, x.Users[0].Email, pass, "old-credit")
	must(t, err)
	sale.adminPost("plans", api.Plan{ID: "gold", Name: "gold", Devices: 3, Quota: 20000})
	sale.adminPost("products", api.Product{Plan: "gold", Level: 2, Visible: true, Prices: []api.Price{{Months: 1, Amount: 5000}}})
	quote, req := sale.prepare("gold", 1, "verified-credit-001")
	if quote.Change == nil || quote.Change.Method == "unverified" || quote.Credit <= 0 || quote.Credit > 1600 || quote.Change.FutureMonths != 2 {
		t.Fatal("invalid credit", quote)
	}
	order := sale.place(req)
	countFC(t, f, "SELECT count(*) FROM order_periods WHERE reserved_by=$1", 3, order.ID)
}
