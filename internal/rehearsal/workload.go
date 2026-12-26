package rehearsal

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/cutover"
	"fastcat.local/platform/internal/experience"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/sdk/client"
	"golang.org/x/crypto/bcrypt"
)

type key struct{ p *ecdsa.PrivateKey }

func (k key) PublicKey() ([]byte, error) { return x509.MarshalPKIXPublicKey(&k.p.PublicKey) }
func (k key) Sign(msg []byte) ([]byte, error) {
	d := sha256.Sum256(msg)
	return ecdsa.SignASN1(rand.Reader, k.p, d[:])
}

func login(ctx context.Context, sc experience.Scene, a cutover.Member, secret string) (client.Client, error) {
	k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		return client.Client{}, e
	}
	c := client.Client{HTTP: sc.Admin.HTTP, Base: sc.Admin.Base, Key: key{k}}
	_, e = c.Login(ctx, a.Email, secret, "native-test")
	return c, e
}
func unauthorized(err error) bool { return errors.Is(err, api.Error{Code: "unauthorized"}) }
func echo(ctx context.Context, sc experience.Scene, c client.Client, a cutover.Member, charge int64) error {
	var nw api.Network
	if e := c.Do(ctx, "GET", "/v1/client/network", nil, &nw); e != nil {
		return e
	}
	if len(nw.Lines) != 1 || nw.Lines[0].ID != "pair" {
		return errors.New("route inventory")
	}
	cert, e := x509.ParseCertificate(sc.Config.DER)
	if e != nil {
		return e
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	conn, e := c.Connect(ctx, nw.Lines[0], roots)
	if e != nil {
		return fmt.Errorf("grant/connect: %w", e)
	}
	defer conn.CloseWithError(0, "done")
	// The fixture caps each TCP echo at 512 bytes. Verify accounting
	// across three distinct streams sharing one grant.
	for range 3 {
		stream, e := protocol.Open(ctx, conn, "tcp", sc.Config.Target)
		if e != nil {
			return fmt.Errorf("accept stream: %w", e)
		}
		stream.SetDeadline(time.Now().Add(5 * time.Second))
		payload := bytes.Repeat([]byte{0x6d}, 512)
		if _, e = stream.Write(payload); e != nil {
			return e
		}
		response := make([]byte, len(payload))
		if _, e = io.ReadFull(stream, response); e != nil {
			return fmt.Errorf("read echo: %w", e)
		}
		if !bytes.Equal(response, payload) {
			return errors.New("echo integrity")
		}
		if e = stream.Close(); e != nil {
			return e
		}
	}
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
		var account api.Account
		if e = c.Do(ctx, "GET", "/v1/account", nil, &account); e != nil {
			return e
		}
		if account.Used == a.Used+charge {
			return nil
		}
		select {
		case <-time.After(80 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return errors.New("meter did not reconcile")
}
func history(ctx context.Context, c client.Client, a cutover.Member) error {
	var thread api.Thread
	if e := c.Do(ctx, "GET", "/v1/support/status", nil, &thread); e != nil {
		return e
	}
	if thread.ID == "" || thread.Unread != 0 || !thread.Closed || thread.Assigned || thread.DiagnoseUntil != 0 || thread.RefreshUntil != 0 {
		return errors.New("inherited seat or permissions")
	}
	var p api.ChatPage
	if e := c.Do(ctx, "POST", "/v1/support/messages", api.ChatCursor{Thread: thread.ID}, &p); e != nil {
		return e
	}
	if len(p.Messages) != 2 || p.Messages[0].Text != a.History[0].Text || !p.Messages[1].Staff || p.Messages[0].File == "" {
		return errors.New("support history missing")
	}
	var f api.ChatPhoto
	if e := c.Do(ctx, "GET", "/v1/support/files/"+p.Messages[0].File, nil, &f); e != nil {
		return fmt.Errorf("load attachment: %w", e)
	}
	if f.Type != "image/png" || len(f.Image) == 0 {
		return errors.New("migrated image invalid")
	}
	if e := c.Do(ctx, "GET", "/v1/admin/support", nil, nil); e == nil {
		return errors.New("member obtained staff access")
	}
	return c.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: thread.ID, Key: "handover-message", Text: "登录成功"}, nil)
}
func work(ctx context.Context, sc experience.Scene, m cutover.Manager, x cutover.Export, a cutover.Member, pass string, charge int64) (client.Client, int64, error) {
	c, e := login(ctx, sc, a, pass)
	if e != nil {
		return c, 0, e
	}
	var changed []byte
	var rekey bool
	if e = sc.API.DB.QueryRow(ctx, "SELECT secret,rekey FROM accounts WHERE email=$1", a.Email).Scan(&changed, &rekey); e != nil {
		return c, 0, e
	}
	if rekey || string(changed) == a.Credential || bcrypt.CompareHashAndPassword(changed, []byte(pass)) != nil {
		return c, 0, errors.New("hash rotation")
	}
	var devices []api.Device
	if e = c.Do(ctx, "GET", "/v1/devices", nil, &devices); e != nil {
		return c, 0, e
	}
	if len(devices) != 1 || !devices[0].Current {
		return c, 0, errors.New("old device accepted")
	}
	if e = history(ctx, c, a); e != nil {
		return c, 0, fmt.Errorf("history: %w", e)
	}
	if e = echo(ctx, sc, c, a, charge); e != nil {
		return c, 0, fmt.Errorf("network path: %w", e)
	}
	// A transfer and a new order mutate both ledgers, a coupon and the term.
	// Repeat both operations with exactly the same key.
	for i := 0; i < 2; i++ {
		if e = c.Do(ctx, "POST", "/v1/wallet/transfer", api.Movement{Key: "move", Amount: 120}, nil); e != nil {
			return c, 0, e
		}
	}
	cart := api.Cart{Action: "purchase", Plan: a.Plan, Months: 1}
	var q api.Quote
	if e = c.Do(ctx, "POST", "/v1/store/quote", cart, &q); e != nil {
		return c, 0, e
	}
	if q.Coupon != 100 || q.CouponID == "" || q.Payable != 0 || q.Final != 1800 {
		return c, 0, errors.New("coupon or wallet arithmetic")
	}
	var id string
	for i := 0; i < 2; i++ {
		var o api.Order
		if e = c.Do(ctx, "POST", "/v1/orders", api.Checkout{Cart: cart, Key: "renew", Expected: q.Version, Expires: q.ValidUntil}, &o); e != nil {
			return c, 0, e
		}
		if o.State != "paid" || o.ID == "" || i > 0 && o.ID != id {
			return c, 0, errors.New("renewal replay")
		}
		id = o.ID
	}
	var wallet api.Wallet
	if e = c.Do(ctx, "GET", "/v1/wallet", nil, &wallet); e != nil {
		return c, 0, e
	}
	if wallet.Balance != a.Balance+120-q.Final || wallet.Commission != a.Commission-120 {
		return c, 0, errors.New("post-renewal balance")
	}
	// A native unsettled order is another hard fence. It is cancelled here
	// via the real customer API before considering any further switch.
	cart = api.Cart{Action: "deposit", Amount: 900}
	if e = c.Do(ctx, "POST", "/v1/store/quote", cart, &q); e != nil {
		return c, 0, e
	}
	var pending api.Order
	if e = c.Do(ctx, "POST", "/v1/orders", api.Checkout{Cart: cart, Key: "pending", Expected: q.Version, Expires: q.ValidUntil}, &pending); e != nil {
		return c, 0, e
	}
	if _, e = m.Audit(ctx, x.Batch, a.Wave); !errors.Is(e, cutover.ErrHold) {
		return c, 0, errors.New("pending payment did not block")
	}
	if e = c.Do(ctx, "POST", "/v1/orders/"+pending.ID+"/cancel", nil, nil); e != nil {
		return c, 0, e
	}
	return c, wallet.Balance - a.Balance, nil
}
