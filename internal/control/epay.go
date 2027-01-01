package control

import (
	"context"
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
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/checkout"
	"fastcat.local/platform/internal/entry"
	"github.com/jackc/pgx/v5"
)

const currentEPay = `(SELECT DISTINCT ON (channel) revision,enabled,sealed,channel,display_name,priority,updated_at,
 min(revision) OVER (PARTITION BY channel) AS position FROM epay_settings ORDER BY channel,revision DESC) AS m`
const epayEnabled = "SELECT EXISTS(SELECT 1 FROM " + currentEPay + " WHERE enabled)"
const epayColumns = "revision,enabled,sealed,channel,display_name,priority,updated_at"

type epaySettings struct {
	Priority *int  `json:"priority,omitempty"`
	Updated  int64 `json:"updated_at,omitempty"`
	checkout.EPay
	Channel  string `json:"channel"`
	Name     string `json:"name"`
	Revision int64  `json:"revision"`
	Enabled  bool   `json:"enabled"`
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
	if err := row.Scan(&a.Revision, &a.Enabled, &sealed, &a.Channel, &a.Name, &a.Priority, &a.Updated); err != nil {
		return a, err
	}
	plain, err := s.paymentCipher().Open(nil, nil, sealed, []byte(strconv.FormatInt(a.Revision, 10)))
	if err != nil {
		return a, err
	}
	return a, json.Unmarshal(plain, &a.EPay)
}
func (s *Server) epayRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/reconcile/channels", s.wrap(func(q *request) (any, error) {
		return projection(q, s.DB, "SELECT channel,display_name AS name FROM "+currentEPay+" ORDER BY priority,position")
	}, "admin"))
	m.HandleFunc("GET /v1/admin/epay/{channel}/health", s.wrap(s.epayHealth, "admin"))
	m.HandleFunc("GET /v1/admin/epay", s.wrap(func(q *request) (any, error) {
		rows, err := s.DB.Query(q, "SELECT "+epayColumns+" FROM "+currentEPay+" ORDER BY priority,position")
		if err != nil {
			return nil, err
		}
		var first epaySettings
		methods, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (epaySettings, error) {
			a, e := s.readEPay(row)
			a.Key = ""
			if a.Channel == "default" {
				first = a
			}
			return a, e
		})
		return struct {
			epaySettings
			External bool           `json:"external"`
			Methods  []epaySettings `json:"methods"`
		}{first, s.Gateway != nil || s.BeginPayment != nil, methods}, err
	}, "admin"))
	m.HandleFunc("GET /v1/orders/{id}/methods", s.wrap(s.orderMethods, "user"))
	m.HandleFunc("POST /v1/admin/epay/sort", s.wrap(s.sortEPay, "admin"))
	m.HandleFunc("POST /v1/admin/epay", s.wrap(s.saveEPay, "admin"))
	for _, method := range []string{"GET", "POST"} {
		m.HandleFunc(method+" "+checkout.EPayNotify, s.epayCallback)
	}
	m.HandleFunc("GET /v1/web/payment/{number}", s.wrap(s.returnOrder, "user"))
	m.HandleFunc("GET /v1/payments/epay/return", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		// A browser return is only navigation, never evidence of payment.
		var origin string
		if e := s.DB.QueryRow(r.Context(), "SELECT coalesce(urls->>'member',urls->>'website','') FROM platform_origins WHERE singleton").Scan(&origin); e != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		if origin != "" {
			var ok bool
			origin, ok = entry.Origin(origin, s.Simulation)
			if !ok {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
		}
		dest := origin + "/#/member?tab=orders"
		if len(r.URL.RawQuery) <= 8192 {
			if v, e := url.ParseQuery(r.URL.RawQuery); e == nil && len(v["out_trade_no"]) == 1 && checkout.ValidMerchantNumber(v.Get("out_trade_no")) {
				dest += "&payment=" + v.Get("out_trade_no")
			}
		}
		http.Redirect(w, r, dest, http.StatusSeeOther)
	})
}
func (s *Server) returnOrder(q *request) (any, error) {
	number := q.r.PathValue("number")
	if !checkout.ValidMerchantNumber(number) {
		return nil, bad
	}
	o, e := loadOrder(s.DB.QueryRow(q, orderFields+"WHERE account_id=$1 AND id=(SELECT order_id FROM epay_orders WHERE merchant_number=$2)", q.account, number))
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, api.Error{Code: "not_found"}
	}
	return o, e
}

// Ordering is presentation metadata. Keep the channel revision and sealed
// configuration intact so that reordering never invalidates a pending order.
func (s *Server) sortEPay(q *request) (any, error) {
	var v struct{ Before, After []string }
	if q.decode(&v) != nil || len(v.Before) < 2 || len(v.Before) != len(v.After) || len(v.Before) > 9999 {
		return nil, bad
	}
	if s.Gateway != nil || s.BeginPayment != nil {
		return nil, conflict
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, e := tx.Exec(q, "LOCK TABLE epay_settings IN SHARE ROW EXCLUSIVE MODE"); e != nil {
			return e
		}
		var valid bool
		if e := tx.QueryRow(q, "SELECT ARRAY(SELECT channel FROM "+currentEPay+" ORDER BY priority,position)=$1::text[] AND $2::text[] <@ $1 AND (SELECT count(DISTINCT x) FROM unnest($2::text[]) x)=cardinality($1)", v.Before, v.After).Scan(&valid); e != nil {
			return e
		}
		if !valid {
			return conflict
		}
		_, e := tx.Exec(q, "UPDATE epay_settings e SET priority=r.pos::integer FROM "+currentEPay+" JOIN unnest($1::text[]) WITH ORDINALITY AS r(key,pos) ON r.key=m.channel WHERE e.revision=m.revision", v.After)
		return e
	})
	return api.Result{OK: true}, err
}

func (s *Server) saveEPay(q *request) (any, error) {
	var a epaySettings
	if q.decode(&a) != nil || a.Revision < 0 || a.Priority != nil && (*a.Priority < 0 || *a.Priority > 9999) {
		return nil, bad
	}
	if s.Gateway != nil || s.BeginPayment != nil {
		return nil, conflict
	}
	a.Name = strings.TrimSpace(a.Name)
	if len([]rune(a.Name)) > 40 {
		return nil, bad
	}
	if a.Channel == "" {
		a.Channel = "default"
	}
	tx, err := s.DB.Begin(q)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(q)
	// Revisions remain globally unique because existing orders refer to them.
	if _, err = tx.Exec(q, "LOCK TABLE epay_settings IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return nil, err
	}
	creating := a.Channel == "new"
	if creating {
		if a.Revision != 0 || a.Name == "" {
			return nil, bad
		}
		var exists bool
		if err = tx.QueryRow(q, "SELECT EXISTS(SELECT 1 FROM epay_settings)").Scan(&exists); err != nil {
			return nil, err
		}
		a.Channel = "default"
		if exists {
			a.Channel = id()
		}
	}
	old, err := s.readEPay(tx.QueryRow(q, "SELECT "+epayColumns+" FROM epay_settings WHERE channel=$1 ORDER BY revision DESC LIMIT 1", a.Channel))
	if errors.Is(err, pgx.ErrNoRows) {
		if a.Channel != "default" && !creating {
			return nil, bad
		}
	} else if err != nil {
		return nil, err
	}
	if a.Name == "" {
		a.Name = old.Name
		if a.Name == "" {
			a.Name = "易支付"
		}
	}
	var duplicate bool
	if err = tx.QueryRow(q, "SELECT EXISTS(SELECT 1 FROM "+currentEPay+" WHERE channel<>$1 AND lower(display_name)=lower($2))", a.Channel, a.Name).Scan(&duplicate); err != nil {
		return nil, err
	}
	if duplicate {
		return nil, conflict
	}
	if old.Revision != a.Revision {
		return nil, conflict
	}
	if a.Priority == nil {
		a.Priority = old.Priority
		if a.Priority == nil {
			var last int
			if err = tx.QueryRow(q, "SELECT least(9999,coalesce(max(priority)+1,1000)) FROM "+currentEPay).Scan(&last); err != nil {
				return nil, err
			}
			a.Priority = &last
		}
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
	if err = tx.QueryRow(q, "SELECT coalesce(max(revision),0)+1 FROM epay_settings").Scan(&a.Revision); err != nil {
		return nil, err
	}
	plain, err := json.Marshal(a.EPay)
	if err != nil {
		return nil, err
	}
	sealed := s.paymentCipher().Seal(nil, nil, plain, []byte(strconv.FormatInt(a.Revision, 10)))
	if _, err = tx.Exec(q, "INSERT INTO epay_settings(revision,enabled,sealed,channel,display_name,priority,updated_at) VALUES($1,$2,$3,$4,$5,coalesce($6,1000),$7)", a.Revision, a.Enabled, sealed, a.Channel, a.Name, a.Priority, time.Now().Unix()); err != nil {
		return nil, err
	}
	return api.Result{OK: true}, tx.Commit(q)
}

type paymentOption struct {
	Channel  string `json:"channel"`
	Name     string `json:"name"`
	Revision int64  `json:"revision"`
}

func (s *Server) orderMethods(q *request) (any, error) {
	if s.Gateway != nil || s.BeginPayment != nil {
		return []paymentOption{}, nil
	}
	rows, err := s.DB.Query(q, `SELECT m.channel,m.display_name,m.revision FROM `+currentEPay+`
 JOIN orders o ON o.id=$1 AND o.account_id=$2
 LEFT JOIN epay_orders ep ON ep.order_id=o.id
 WHERE enabled AND (ep.revision IS NULL OR ep.revision=m.revision)
 ORDER BY priority,position`, q.r.PathValue("id"), q.account)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[paymentOption])
}
func (s *Server) startEPay(q *request) (any, error) {
	var choice struct {
		Channel  string `json:"channel"`
		Revision int64  `json:"revision"`
	}
	if len(q.raw) > 0 && q.decode(&choice) != nil {
		return nil, bad
	}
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
		if choice.Channel == "" && choice.Revision == 0 {
			if _, e := tx.Exec(q, "LOCK TABLE epay_settings IN SHARE MODE"); e != nil {
				return e
			}
			var needChoice bool
			if e := tx.QueryRow(q, "SELECT count(*)>1 AND NOT EXISTS(SELECT FROM epay_orders WHERE order_id=$1) FROM "+currentEPay+" WHERE enabled", o.ID).Scan(&needChoice); e != nil {
				return e
			}
			if needChoice {
				return api.Error{Code: "payment_method_required"}
			}
		}
		a, err := s.readEPay(tx.QueryRow(q, "SELECT "+epayColumns+" FROM "+currentEPay+`
 WHERE enabled AND ($1='' OR channel=$1) AND ($2::bigint=0 OR revision=$2)
 AND revision=coalesce((SELECT revision FROM epay_orders WHERE order_id=$3),revision)
 ORDER BY priority,position LIMIT 1`, choice.Channel, choice.Revision, o.ID))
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
		var callback string
		if err = tx.QueryRow(q, "SELECT coalesce(urls->>'payment','') FROM platform_origins WHERE singleton").Scan(&callback); err != nil {
			return err
		}
		if callback != "" {
			origin, ok := entry.Origin(callback, false)
			if !ok {
				return bad
			}
			a.Origin = origin
		}
		o.CheckoutURL = a.Link(number, o.Quote.Payable)
		return nil
	})
	return o, err
}

// One diagnostic per known configuration, without storing raw callbacks or secrets.
func (s *Server) observePaymentFailure(q *request, rev int64, reason string) {
	ctx, cancel := context.WithTimeout(q, 250*time.Millisecond)
	defer cancel()
	_, _ = s.DB.Exec(ctx, `INSERT INTO epay_last_failure(revision,occurred,reason) VALUES($1,$2,$3)
 ON CONFLICT(revision) DO UPDATE SET occurred=excluded.occurred,reason=excluded.reason
 WHERE epay_last_failure.occurred < excluded.occurred`, rev, time.Now().Unix(), reason)
}
func (s *Server) epayHealth(q *request) (any, error) {
	channel := q.r.PathValue("channel")
	a, err := s.readEPay(s.DB.QueryRow(q, "SELECT "+epayColumns+" FROM "+currentEPay+" WHERE channel=$1", channel))
	if err != nil {
		return nil, err
	}
	return s.inspectRow(q, `SELECT $2::bigint revision,$3::boolean valid, count(*) FILTER(WHERE o.status='pending' AND o.expires>$4) pending,
  max(o.paid) FILTER(WHERE o.status='paid' AND left(o.payment_ref,9)<>'internal-') last_paid,
  (SELECT jsonb_build_object('reason',f.reason,'time',f.occurred,'revision',f.revision)
   FROM epay_last_failure f JOIN epay_settings c USING(revision) WHERE c.channel=$1 ORDER BY f.occurred DESC LIMIT 1) failure
  FROM epay_settings cfg LEFT JOIN epay_orders ep ON ep.revision=cfg.revision LEFT JOIN orders o ON o.id=ep.order_id WHERE cfg.channel=$1`, channel, a.Revision, a.Validate(), time.Now().Unix())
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
	a, err := s.readEPay(s.DB.QueryRow(q, "SELECT "+epayColumns+" FROM epay_settings WHERE revision=$1", rev))
	if err != nil || !a.Enabled {
		return false
	}
	amount, ok := a.Verify(v)
	if !ok {
		s.observePaymentFailure(q, rev, "回调参数或签名未通过校验")
		return false
	}
	if s.recordPayment(q, api.Payment{Order: order, Amount: amount, Reference: v.Get("trade_no"), Currency: "CNY"}, true) != nil {
		s.observePaymentFailure(q, rev, "入账失败，请核对金额、订单状态和流水号")
		return false
	}
	return true
}
