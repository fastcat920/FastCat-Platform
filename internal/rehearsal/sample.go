// Package rehearsal exercises migration only on generated data and disposable
// loopback schemas. It is never linked into the API service or user clients.
package rehearsal

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/cutover"
	"fastcat.local/platform/internal/testenv"
	"golang.org/x/crypto/bcrypt"
)

func Example(n int) (cutover.Export, string, error) {
	if n < 20 || n > 10000 || n%20 != 0 {
		return cutover.Export{}, "", fmt.Errorf("choose a multiple of 20 between 20 and 10000")
	}
	now := time.Now().Unix()
	pass := testenv.Random(24)
	hash, e := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost)
	if e != nil {
		return cutover.Export{}, "", e
	}
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	img.Set(2, 1, color.NRGBA{R: 18, G: 100, B: 250, A: 255})
	var file bytes.Buffer
	if e = png.Encode(&file, img); e != nil {
		return cutover.Export{}, "", e
	}
	product := api.Product{Plan: "silver", Description: "演练套餐", Visible: true, Renewable: true, Advance: true, Prices: []api.Price{{Months: 1, Amount: 1900}, {Months: 12, Amount: 15960}, {Months: 0, Amount: 1200}}}
	x := cutover.Export{Format: cutover.Format, Batch: "exercise-" + testenv.Random(6), AsOf: now, Currency: "CNY",
		Plans:     []cutover.Plan{{Old: "previous-1", Item: api.CatalogItem{Product: product, Name: "白银", Devices: 2, Quota: 50 << 30}, Lines: []cutover.Line{{Old: "entry-1", Target: "pair"}}}},
		Articles:  []api.Article{{ID: "welcome", Kind: "guide", Title: "迁移后登录", Body: "安装新客户端并验证当前设备。", Published: true, Revision: 2, Updated: now - 1200}},
		Resources: []api.ResourceSpec{{Kind: "host", Provider: "manual", Account: "lab", Name: "local-exit", Value: "192.0.2.15", External: "example-host-1", Region: "local", Monthly: 6300, Expires: now + 40*86400}},
		Unmapped:  []string{}}
	for i := 0; i < n; i++ {
		key := fmt.Sprintf("u%05d", i)
		wave := 1
		if i >= n/10 {
			wave = 2
		}
		if i >= n/2 {
			wave = 3
		}
		a := cutover.Member{ID: key, SourceLines: &[]string{"entry-1"}, Email: key + "@example.invalid", Wave: wave, Credential: string(hash), Plan: "silver",
			Suspended: i == n-1, Expires: now + 60*86400, ResetAt: now + 2*86400, Period: 3,
			Used: 100000 + int64(i), Balance: 3200 + int64(i), Commission: 820, MemberBP: 100, ReferralBP: 500, AllOrders: true, InviteCode: "invite" + key,
			Devices: []cutover.Device{{Old: "d" + key, Label: "旧设备", Revoked: i%3 == 0}},
		}
		if i%2 == 1 {
			a.Inviter = fmt.Sprintf("u%05d", i-1)
		}
		if i == n-2 {
			a.Expires = now - 3600
			a.ResetAt = 0
		}
		gift := api.Hash([]byte(testenv.Random(24)))
		a.Ledger = []api.Entry{
			{Pocket: "balance", Change: a.Balance - 500, After: a.Balance - 500, Event: "opening", Reference: "base", Created: now - 900},
			{Pocket: "commission", Change: 920, After: 920, Event: "opening", Reference: "base", Created: now - 900},
			{Pocket: "balance", Change: 500, After: a.Balance, Event: "gift", Reference: gift, Created: now - 400},
			{Pocket: "commission", Change: -100, After: 820, Event: "withdraw", Reference: "w" + key, Created: now - 200},
		}
		a.Gifts = []cutover.Gift{{Hash: gift, Amount: 500, Expires: now + 300, Redeemed: true}}
		a.Withdrawals = []api.Withdrawal{{ID: "w" + key, Amount: 100, Method: "bank", State: "approved", Created: now - 200}}
		a.Coupons = []cutover.Coupon{
			{Data: api.Coupon{ID: "first" + key, Title: "首单", Plan: "silver", FirstOnly: true, From: now - 1600, Until: now + 86400, Discount: api.Discount{Type: "amount", Value: 200}}, Used: "paid" + key},
			{Data: api.Coupon{ID: "more" + key, Title: "续费", Plan: "silver", From: now - 300, Until: now + 86400, Discount: api.Discount{Type: "amount", Value: 100}}},
		}
		a.Orders = []api.Order{{ID: "paid" + key, State: "paid", Created: now - 540, Expires: now - 300, Paid: now - 480,
			Quote: api.Quote{Action: "purchase", Plan: "silver", Months: 1, Original: 1900, CouponID: "first" + key, Coupon: 200, Final: 1700, Payable: 1700, Monthly: 1700}}}
		if i%5 == 0 || i == n/10 {
			a.History = []cutover.Event{{ID: "ask" + key, At: now - 80, Text: "换手机后怎么登录？", Photo: file.Bytes(), SHA256: api.Hash(file.Bytes())}, {ID: "reply" + key, Staff: true, At: now - 60, Text: "请先登录再绑定新手机。"}}
		}
		x.Accounts = append(x.Accounts, a)
	}
	return x, pass, nil
}
