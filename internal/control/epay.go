package control

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/checkout"
	"github.com/jackc/pgx/v5"
)

const epayEnabled = "SELECT coalesce((SELECT enabled FROM epay_settings ORDER BY revision DESC LIMIT 1),false)"
const latestEPay = "SELECT revision,enabled,sealed FROM epay_settings ORDER BY revision DESC LIMIT 1"

type epaySettings struct {
	checkout.EPay
	Revision int64 `json:"revision"`
	Enabled  bool  `json:"enabled"`
}
type epayRow interface{ Scan(...any) error }

func (s *Server) paymentCipher() cipher.AEAD {
	h := hmac.New(sha256.New, s.Key.Seed())
	h.Write([]byte("FastCat EPay settings v1"))
	block, _ := aes.NewCipher(h.Sum(nil))
	aead, _ := cipher.NewGCMWithRandomNonce(block)
	return aead
}
func (s *Server) readEPay(row epayRow) (epaySettings, error) {
	var a epaySettings
	var sealed []byte
	if err := row.Scan(&a.Revision, &a.Enabled, &sealed); err != nil {
		return a, err
	}
	plain, err := s.paymentCipher().Open(nil, nil, sealed, []byte(strconv.FormatInt(a.Revision, 10)))
	if err != nil {
		return a, err
	}
	return a, json.Unmarshal(plain, &a.EPay)
}
func (s *Server) epayRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/epay", s.wrap(func(q *request) (any, error) {
		a, err := s.readEPay(s.DB.QueryRow(q, latestEPay))
		if errors.Is(err, pgx.ErrNoRows) {
			err = nil
		}
		a.Key = ""
		return struct {
			epaySettings
			External bool `json:"external"`
		}{a, s.Gateway != nil || s.BeginPayment != nil}, err
	}, "admin"))
	m.HandleFunc("POST /v1/admin/epay", s.wrap(s.saveEPay, "admin"))
	for _, method := range []string{"GET", "POST"} {
		m.HandleFunc(method+" "+checkout.EPayNotify, s.epayCallback)
	}
	m.HandleFunc("GET /v1/payments/epay/return", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/", http.StatusSeeOther)
	})
}
func (s *Server) saveEPay(q *request) (any, error) {
	var a epaySettings
	if q.decode(&a) != nil || a.Revision < 0 {
		return nil, bad
	}
	if s.Gateway != nil || s.BeginPayment != nil {
		return nil, conflict
	}
	old, err := s.readEPay(s.DB.QueryRow(q, latestEPay))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if old.Revision != a.Revision {
		return nil, conflict
	}
	if a.Key == "" {
		if a.URL != old.URL || a.PID != old.PID {
			return nil, bad
		}
		a.Key = old.Key
	}
	if !a.Validate() {
		return nil, bad
	}
	a.Revision++
	plain, err := json.Marshal(a.EPay)
	if err != nil {
		return nil, err
	}
	sealed := s.paymentCipher().Seal(nil, nil, plain, []byte(strconv.FormatInt(a.Revision, 10)))
	_, err = s.DB.Exec(q, "INSERT INTO epay_settings(revision,enabled,sealed) VALUES($1,$2,$3)", a.Revision, a.Enabled, sealed)
	return api.Result{OK: true}, err
}
func (s *Server) startEPay(q *request) (any, error) {
	var o api.Order
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var err error
		o, err = loadOrder(tx.QueryRow(q, orderFields+"WHERE account_id=$1 AND id=$2 FOR UPDATE", q.account, q.r.PathValue("id")))
		if err != nil || o.State == "paid" {
			return err
		}
		if o.State != "pending" || o.Expires <= time.Now().Unix() || o.Quote.Payable <= 0 {
			return conflict
		}
		a, err := s.readEPay(tx.QueryRow(q, latestEPay))
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !a.Enabled {
			return api.Error{Code: "payments_disabled"}
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(q, "INSERT INTO epay_orders(order_id,merchant_number,revision) VALUES($1,$2,$3) ON CONFLICT(order_id) DO NOTHING", o.ID, id()[:32], a.Revision)
		if err != nil {
			return err
		}
		var number string
		var rev int64
		if err = tx.QueryRow(q, "SELECT merchant_number,revision FROM epay_orders WHERE order_id=$1", o.ID).Scan(&number, &rev); err != nil {
			return err
		}
		if rev != a.Revision {
			return conflict
		}
		o.CheckoutURL = a.Link(number, o.Quote.Payable)
		return nil
	})
	return o, err
}

func (s *Server) epayCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	raw := r.URL.RawQuery
	if r.Method == "POST" {
		kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
		if err != nil || kind != "application/x-www-form-urlencoded" || raw != "" {
			io.WriteString(w, "fail")
			return
		}
		raw = string(body)
	}
	if r.Method != "GET" && r.Method != "POST" || len(raw) > 8192 || !s.throttle(r, "epay", 600) {
		io.WriteString(w, "fail")
		return
	}
	values, err := url.ParseQuery(raw)
	if err != nil || !s.processEPay(r, values) {
		io.WriteString(w, "fail")
		return
	}
	io.WriteString(w, "success")
}
func (s *Server) processEPay(r *http.Request, v url.Values) bool {
	q := &request{Context: r.Context(), r: r}
	var order string
	var rev int64
	if err := s.DB.QueryRow(q, "SELECT order_id,revision FROM epay_orders WHERE merchant_number=$1", v.Get("out_trade_no")).Scan(&order, &rev); err != nil {
		return false
	}
	a, err := s.readEPay(s.DB.QueryRow(q, "SELECT revision,enabled,sealed FROM epay_settings WHERE revision=$1", rev))
	if err != nil || !a.Enabled {
		return false
	}
	amount, ok := a.Verify(v)
	if !ok {
		return false
	}
	return s.recordPayment(q, api.Payment{Order: order, Amount: amount, Reference: v.Get("trade_no"), Currency: "CNY"}, true) == nil
}
