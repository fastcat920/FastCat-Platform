package main

import (
	"slices"
	"strings"
	"testing"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

func TestServiceReportCategories(t *testing.T) {
	for code, want := range map[string]string{"ok": "success", "restricted": "warning", "warning": "warning", "uncertain": "warning", "verification": "warning", "originalsOnly": "warning", "skipped": "muted", "timeout": "failure", "certificate": "failure", "offline": "failure"} {
		var p page
		diagnosticRow(&p, client.Result{Service: "Test", Status: code, HTTP: 200, Millis: 23}, true)
		tone, _ := resultTone(code)
		if len(p.rows) != 1 || p.rows[0].record == nil || tone != want || !strings.Contains(p.rows[0].text, "23 ms") {
			t.Errorf("unexpected %s report: %+v", code, p.rows)
		}
	}
	for _, bad := range []string{"one", "127.0.0.1", "-a.org", "example.org/", "www..example", "a-.example", "https://example.org"} {
		if validProbeName(bad) {
			t.Fatal(bad)
		}
	}
	if !validProbeName("a-b.example.net") {
		t.Fatal("valid name rejected")
	}
}

func TestServiceProgressKeepsSidebarAndBadges(t *testing.T) {
	a := &app{page: "tools"}
	a.status.Logged = true
	for id, title := range map[string]string{"tool:runStatus": tr("服务状态"), "tool:runNetwork": tr("网络诊断"), "tool:probeSelected": tr("流媒体与 AI 检测")} {
		v := &scrollTestUI{}
		w := window{ui: v, current: a.toolMenu(), in: make(chan event, 1)}
		w.current.badges = badgeCounts{home: 2, chat: 3}
		w.send(id, map[string]string{"domain": "example.com"})
		p := v.last
		if p.title != title || len(p.tabs) != 4 || p.section != "profile" || p.badges != w.current.badges || !slices.ContainsFunc(p.rows, func(r item) bool { return r.id == "tool:stop" && !r.disabled }) {
			t.Fatalf("progress lost controls or sidebar on %s", id)
		}
	}
}

func TestCustomMediaTargets(t *testing.T) {
	a := app{page: "tools", mediaMenu: mediaMenu{Custom: true, Services: []string{"A", "B", "C"}, Selected: []string{"C", "A"}}}
	a.status.Logged = true
	p := a.checksPage(checkPage{op: "mediaCheck"})
	if !slices.ContainsFunc(p.rows, func(r item) bool { return r.id == "tool:probeSelected" && r.disabled }) {
		t.Fatal("disconnected probe")
	}
	for _, tc := range []struct {
		op   string
		want []string
	}{
		{"mediaCustom", []string{"C", "A"}}, {"mediaToggle:B", []string{"C", "A", "B"}}, {"mediaAll", nil}, {"mediaToggle:B", []string{"B"}}, {"mediaCancel", nil},
	} {
		p, err := a.toolAction(tc.op, nil)
		if err != nil || !slices.Equal(a.mediaMenu.draft, tc.want) || !slices.Equal(a.mediaMenu.targets(), []string{"A", "C"}) {
			t.Fatalf("%s: %v %v", tc.op, err, a.mediaMenu.draft)
		}
		if tc.op != "mediaCancel" && (p.support.id != "tool:mediaSave" || p.support.disabled != (len(tc.want) == 0)) {
			t.Fatal("incorrect draft confirmation")
		}
	}
}
func TestDNSResetKeepsUnsavedFieldsOnCancel(t *testing.T) {
	d := dnsForm{DNS: "1.1.1.1", DNSMode: "fake-ip", DNSDisabled: true}
	a := app{page: "tools", tools: toolPrefs{DNS: d.DNS}, dns: dnsEditor{saved: d, draft: d}}
	a.status.Logged = true
	if _, err := a.toolAction("dnsGroup:proxyDNS", nil); err == nil {
		t.Fatal("disabled editor")
	}
	for _, op := range []string{"dnsToggle:override", "dnsMode:redir-host", "dnsToggle:aaaa"} {
		if _, err := a.toolAction(op, nil); err != nil {
			t.Fatal(err)
		}
	}
	before := a.dns.draft
	confirmation, err := a.toolAction("defaults", nil)
	if err != nil || confirmation.shortcut.id != "tool:dnsBack" {
		t.Fatal("missing DNS confirmation back action")
	}
	p, err := a.toolAction("dnsBack", nil)
	if err != nil || a.dns.confirm != "" || a.tools.DNS != "1.1.1.1" || a.dns.saved != d || a.dns.draft != before || !strings.Contains(pageText(p), "redir-host") {
		t.Fatal("lost or applied draft")
	}
	if _, err := a.toolAction("confirmDNSReset", nil); err == nil {
		t.Fatal("accepted a stale reset")
	}
}
func TestOrderSummaryKeepsAmountAndStatus(t *testing.T) {
	v := api.Order{ID: "1", Number: "voucher123", State: "pending", Created: 1798620000, Quote: api.Quote{Action: "purchase", PlanName: "Family plan", Months: 12, Final: 23900, Payable: 17300, Balance: 6600, PlanQuota: 50 << 30}}
	a := app{page: "orders", orderList: orderFeed{rows: []api.Order{v}, limit: 1, current: v}}
	p := a.orderCards()
	if len(p.rows) != 1 || p.rows[0].id != "receipt:1" {
		t.Fatal(p.rows)
	}
	for _, part := range []string{"Family plan", "voucher123", money(17300), serviceText("待支付"), cycle(12)} {
		if !strings.Contains(pageText(p), part) {
			t.Fatalf("missing %s", part)
		}
	}
	p = a.orderReceipt()
	paydisabled, copyID := false, ""
	for _, r := range p.rows {
		if r.id == "receiptPay" {
			paydisabled = r.disabled
		}
		if r.id == "copy:order" {
			copyID = r.detail
		}
	}
	if !paydisabled || copyID != v.Number || !strings.Contains(pageText(p), "50 GB") {
		t.Fatal(pageText(p))
	}
	v.State = "paid"
	v.Quote.Action = "deposit"
	s := receiptSummary(v)
	if s.plan != serviceText("余额充值") || s.tone != "success" || s.period != serviceText("充值") {
		t.Fatalf("wallet receipt: %+v", s)
	}
}
