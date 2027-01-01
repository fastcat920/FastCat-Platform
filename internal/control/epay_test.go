package control_test

import (
	"crypto/md5"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/checkout"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestEPay(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	user := f.device(t)
	_, e := user.Login(ctx, mail, pass, "test")
	must(t, e)
	path := "/v1/admin/epay"
	const secret = "only-in-mock"
	cfg := map[string]any{"pid": "1024", "url": "https://gateway.invalid/pay/submit.php", "key": secret, "origin": "https://board.invalid", "type": "wxpay", "enabled": true, "revision": 0}
	staff, _ := f.staffAccount(t, "support1", "support")
	expect(t, staff.Do(ctx, "POST", path, cfg, nil) != nil, "support changed merchant")
	must(t, f.admin.Do(ctx, "POST", path, cfg, nil))
	var info map[string]any
	must(t, f.admin.Do(ctx, "GET", path, nil, &info))
	expect(t, info["key"] == "" && info["enabled"] == true, "settings read")
	expect(t, f.admin.Do(ctx, "POST", path, cfg, nil) != nil, "stale update")
	c := api.Cart{Action: "deposit", Amount: 1234}
	place := func(key string) api.Order {
		var quote api.Quote
		must(t, user.Do(ctx, "POST", "/v1/store/quote", c, &quote))
		var o api.Order
		must(t, user.Do(ctx, "POST", "/v1/orders", api.Checkout{Cart: c, Key: key, Expected: quote.Version, Expires: quote.ValidUntil}, &o))
		return o
	}
	pay := func(o api.Order) string {
		var result api.Order
		must(t, user.Do(ctx, "POST", "/v1/orders/"+o.ID+"/pay", struct{}{}, &result))
		return result.CheckoutURL
	}
	o := place("topup")
	expect(t, len(o.Number) == 25 && o.Number != o.ID && o.Quote.Kind == "deposit", "public number")
	link := pay(o)
	expect(t, link == pay(o) && !strings.Contains(link, secret), "pay link")
	u, e := url.Parse(link)
	must(t, e)
	v := u.Query()
	num := v.Get("out_trade_no")
	signing := "money=12.34&name=" + num + "&notify_url=https://board.invalid" + checkout.EPayNotify + "&out_trade_no=" + num + "&pid=1024&return_url=https://board.invalid/v1/payments/epay/return&type=wxpay"
	expect(t, u.Host == "gateway.invalid" && u.Path == "/pay/submit.php" && v.Get("sign") == fmt.Sprintf("%x", md5.Sum([]byte(signing+secret))), "merchant signature")
	links := map[string]string{"member": "https://member.example.invalid", "website": "https://site.example.invalid", "admin": "https://private.example.invalid", "agent": "https://agent.example.invalid", "payment": "https://pay.example.invalid"}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/settings", map[string]any{"revision": 1, "urls": links}, nil))
	var customer map[string]string
	must(t, user.Do(ctx, "GET", "/v1/public/entry", nil, &customer))
	expect(t, len(customer) == 3 && customer["member"] == links["member"] && customer["website"] == links["website"] && customer["admin"] == "", "non-customer domains exposed")
	var agent map[string]string
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/enrollment-origin", nil, &agent))
	expect(t, len(agent) == 1 && agent["origin"] == links["agent"], "private panel address in installer")
	expect(t, staff.Do(ctx, "GET", "/v1/admin/enrollment-origin", nil, nil) != nil, "support accessed deployment")
	newLink, e := url.Parse(pay(o))
	must(t, e)
	expect(t, newLink.Query().Get("notify_url") == links["payment"]+checkout.EPayNotify && newLink.Query().Get("return_url") == links["payment"]+"/v1/payments/epay/return", "callback domain ignored")
	browser := *f.server.Client()
	browser.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for query, suffix := range map[string]string{"?out_trade_no=" + num + "&trade_status=TRADE_SUCCESS&sign=forged&next=https://evil.invalid": "&payment=" + num, "?out_trade_no=" + num + "&out_trade_no=duplicate": "", "?out_trade_no=abc%23evil": "", "": ""} {
		res, e := browser.Get(f.server.URL + "/v1/payments/epay/return" + query)
		must(t, e)
		res.Body.Close()
		expect(t, res.StatusCode == 303 && res.Header.Get("Location") == links["member"]+"/#/member?tab=orders"+suffix && res.Header.Get("Referrer-Policy") == "no-referrer", "unsafe payment return: %v", res.Header)
	}
	var returned api.Order
	back := "/v1/web/payment/" + num
	must(t, user.Do(ctx, "GET", back, nil, &returned))
	expect(t, returned.ID == o.ID && returned.State == "pending", "browser return marked order paid")
	stranger := f.device(t)
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/accounts", api.NewAccount{Email: "payment-visitor@example.invalid", Password: pass, Plan: "test", Expires: time.Now().Add(time.Hour).Unix()}, nil))
	_, e = stranger.Login(ctx, "payment-visitor@example.invalid", pass, "other")
	must(t, e)
	expect(t, stranger.Do(ctx, "GET", back, nil, nil) != nil, "foreign payment visible")
	post := func(raw string, form bool) string {
		url := f.server.URL + checkout.EPayNotify
		var resp *http.Response
		var e error
		if form {
			resp, e = f.server.Client().Post(url, "application/x-www-form-urlencoded", strings.NewReader(raw))
		} else {
			resp, e = f.server.Client().Get(url + "?" + raw)
		}
		must(t, e)
		defer resp.Body.Close()
		b, e := io.ReadAll(resp.Body)
		must(t, e)
		return string(b)
	}
	msg := func(v url.Values) string {
		v.Del("sign")
		v.Del("sign_type")
		v.Set("sign", fmt.Sprintf("%x", md5.Sum([]byte(v.Encode()+secret))))
		v.Set("sign_type", "MD5")
		return v.Encode()
	}
	values := url.Values{"out_trade_no": {num}, "pid": {"1024"}, "type": {"wxpay"}, "money": {"12.34"}, "trade_no": {"bank_1"}, "trade_status": {"TRADE_SUCCESS"}}
	good := msg(values)
	for key, wrong := range map[string]string{"money": "12.35", "pid": "1025", "type": "alipay", "trade_status": "PENDING", "trade_no": "internal-xxx", "out_trade_no": "unknown"} {
		orig := values.Get(key)
		values.Set(key, wrong)
		expect(t, post(msg(values), false) == "fail", "accepted wrong %s", key)
		values.Set(key, orig)
	}
	expect(t, post(good+"&pid=1024", false) == "fail" && post(strings.Replace(good, "sign=", "sign=00", 1), false) == "fail", "invalid signature")

	cfg["revision"] = 1
	cfg["key"] = ""
	cfg["url"] = info["url"]
	cfg["enabled"] = false
	must(t, f.admin.Do(ctx, "POST", path, cfg, nil))
	expect(t, post(good, true) == "success" && post(good, false) == "success", "notify or retry")
	cfg["revision"] = 2
	cfg["enabled"] = true
	must(t, f.admin.Do(ctx, "POST", path, cfg, nil))
	must(t, user.Do(ctx, "GET", back, nil, &returned))
	expect(t, returned.ID == o.ID && returned.State == "paid", "verified payment missing")
	manual := place("another")
	other, err := url.Parse(pay(manual))
	must(t, err)
	values.Set("out_trade_no", other.Query().Get("out_trade_no"))
	expect(t, post(msg(values), false) == "fail", "reused reference")
	var w api.Wallet
	must(t, user.Do(ctx, "GET", "/v1/wallet", nil, &w))
	expect(t, w.Balance == 1234, "wallet %d", w.Balance)
	const search = "/v1/admin/orders/search"
	var page struct {
		Items []struct {
			api.Order
			Email, Reference, Merchant string
		}
		More bool
	}
	finance, _ := f.staffAccount(t, "orderfinance", "finance")
	expect(t, staff.Do(ctx, "POST", search, map[string]string{}, nil) != nil, "support saw all orders")
	for _, term := range []string{num, "bank_1", mail, o.Number, o.Number[3:15]} {
		must(t, finance.Do(ctx, "POST", search, map[string]string{"state": "paid", "search": term, "action": "deposit"}, &page))
		expect(t, len(page.Items) == 1 && page.Items[0].Email == mail && page.Items[0].Reference == "bank_1" && page.Items[0].Merchant == num && page.Items[0].Quote.Payable == 1234, "order lookup")
	}
	must(t, f.admin.Do(ctx, "POST", search, map[string]any{"before": page.Items[0].Created, "beforeID": page.Items[0].ID, "state": "paid"}, &page))
	expect(t, len(page.Items) == 0, "cursor repeated order")
	var totals struct{ Total, Paid int64 }
	must(t, finance.Do(ctx, "POST", search, map[string]any{"conditions": []map[string]string{
		{"field": "number", "op": "contains", "value": o.Number[3:]},
		{"field": "payable", "op": "=", "value": "12.34"},
		{"field": "state", "op": "=", "value": "paid"},
	}}, &totals))
	expect(t, totals.Total == 1 && totals.Paid == 1234, "filtered totals %+v", totals)
	base := "/v1/admin/orders/" + manual.ID
	data := map[string]int{"payable": 1234}
	expect(t, staff.Do(ctx, "POST", base+"/complete", data, nil) != nil, "support completed order")
	must(t, finance.Do(ctx, "POST", base+"/complete", data, nil))
	for _, action := range []string{"/complete", "/cancel"} {
		expect(t, finance.Do(ctx, "POST", base+action, data, nil) != nil, "changed completed order")
	}
	base = "/v1/admin/orders/" + place("cancelme").ID
	must(t, f.admin.Do(ctx, "POST", base+"/cancel", data, nil))
	expect(t, finance.Do(ctx, "POST", base+"/complete", data, nil) != nil, "completed cancelled order")
	must(t, user.Do(ctx, "GET", "/v1/wallet", nil, &w))
	expect(t, w.Balance == 2468, "manual payment balance %d", w.Balance)
	cfg["channel"] = "new"
	cfg["name"] = "Second"
	cfg["pid"] = "2048"
	cfg["key"] = "second-mock-key"
	cfg["revision"] = 0
	must(t, f.admin.Do(ctx, "POST", path, cfg, nil))
	expect(t, f.admin.Do(ctx, "POST", path, cfg, nil) != nil, "duplicate name")
	var listing struct {
		Methods []struct {
			Channel, Name, Key string
			Revision           int64
		}
	}
	must(t, f.admin.Do(ctx, "GET", path, nil, &listing))
	expect(t, len(listing.Methods) == 2 && listing.Methods[0].Key == "" && listing.Methods[1].Key == "", "methods or key leak")
	second := listing.Methods[1]
	otherOrder := place("secondorder")
	endpoint := "/v1/orders/" + otherOrder.ID
	var choices []map[string]any
	must(t, user.Do(ctx, "GET", endpoint+"/methods", nil, &choices))
	expect(t, len(choices) == 2 && len(choices[1]) == 3 && choices[1]["name"] == "Second", "public choices")
	sortPath := path + "/sort"
	orderIDs := []string{listing.Methods[0].Channel, second.Channel}
	reverse := []string{second.Channel, orderIDs[0]}
	move := func(before, after []string) error {
		return f.admin.Do(ctx, "POST", sortPath, map[string]any{"before": before, "after": after}, nil)
	}
	expect(t, move(orderIDs, []string{orderIDs[0], orderIDs[0]}) != nil, "duplicate channel")
	must(t, move(orderIDs, reverse))
	expect(t, move(orderIDs, reverse) != nil, "stale reorder")
	must(t, user.Do(ctx, "GET", endpoint+"/methods", nil, &choices))
	expect(t, len(choices) == 2 && choices[0]["name"] == "Second" && choices[0]["revision"] == float64(second.Revision), "sort must preserve channel versions")
	expect(t, user.Do(ctx, "POST", endpoint+"/pay", struct{}{}, nil) != nil, "multiple channels require selection")
	must(t, move(reverse, orderIDs))
	var selected api.Order
	cfg["channel"], cfg["revision"], cfg["priority"], cfg["key"] = second.Channel, second.Revision, 0, ""
	must(t, f.admin.Do(ctx, "POST", path, cfg, nil))
	must(t, f.admin.Do(ctx, "GET", path, nil, &listing))
	expect(t, listing.Methods[0].Channel == second.Channel, "sort order ignored")
	second = listing.Methods[0]
	must(t, user.Do(ctx, "GET", endpoint+"/methods", nil, &choices))
	expect(t, len(choices) == 2 && choices[0]["name"] == "Second", "order priority ignored")
	selectSecond := map[string]any{"channel": second.Channel, "revision": second.Revision}
	must(t, user.Do(ctx, "POST", endpoint+"/pay", selectSecond, &selected))
	must(t, move(reverse, orderIDs))
	expect(t, strings.Contains(selected.CheckoutURL, "pid=2048") && pay(otherOrder) == selected.CheckoutURL, "wrong merchant")
	expect(t, user.Do(ctx, "POST", endpoint+"/pay", map[string]string{"channel": "default"}, nil) != nil, "switched bound channel")
	must(t, user.Do(ctx, "GET", endpoint+"/methods", nil, &choices))
	expect(t, len(choices) == 1 && choices[0]["name"] == "Second", "bound options")
	cfg["channel"] = second.Channel
	cfg["revision"] = second.Revision
	cfg["enabled"] = false
	cfg["key"] = ""
	must(t, f.admin.Do(ctx, "POST", path, cfg, nil))
	secondURL, err := url.Parse(selected.CheckoutURL)
	must(t, err)
	values.Set("out_trade_no", secondURL.Query().Get("out_trade_no"))
	values.Set("pid", "2048")
	values.Set("trade_no", "second_1")
	expect(t, post(msg(values), true) == "fail", "wrong merchant key")
	values.Del("sign")
	values.Del("sign_type")
	values.Set("sign", fmt.Sprintf("%x", md5.Sum([]byte(values.Encode()+"second-mock-key"))))
	values.Set("sign_type", "MD5")
	expect(t, post(values.Encode(), true) == "success" && post(values.Encode(), true) == "success", "historical callback")
	must(t, user.Do(ctx, "GET", "/v1/wallet", nil, &w))
	expect(t, w.Balance == 3702, "multi merchant duplicate payment")
	var check struct {
		Valid   bool
		Pending int
		Last    int64 `json:"last_paid"`
		Failure struct{ Reason string }
	}
	healthPath := path + "/" + second.Channel + "/health"
	must(t, f.admin.Do(ctx, "GET", healthPath, nil, &check))
	expect(t, check.Valid && check.Pending == 0 && check.Last > 0 && check.Failure.Reason != "", "channel diagnostics %+v", check)
	expect(t, staff.Do(ctx, "GET", healthPath, nil, &check) != nil, "staff read payment diagnostics")
	fresh := place("defaultonly")
	expect(t, user.Do(ctx, "POST", "/v1/orders/"+fresh.ID+"/pay", selectSecond, nil) != nil, "disabled accepted")
	expect(t, strings.Contains(pay(fresh), "pid=1024"), "disabled another merchant")

}
