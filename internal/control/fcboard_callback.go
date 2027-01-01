package control

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/checkout"
	"io"
	"mime"
	"net/http"
	"net/url"
	"time"
)

// Configuration is injected independently, never in the snapshot.
type FCBoardEPay struct {
	Source  string
	ID      int64
	Channel checkout.EPay
}

// The one-time cutover requires pending callbacks to drain on the old
// processor. Only acknowledge a verifiable duplicate of a paid receipt.
// Unexpected signed receipts are retained for investigation, not settlement.
func (s *Server) fcPaidReceipt(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	response := "fail"
	defer func() { _, _ = io.WriteString(w, response) }()
	if !s.FCBoard.enabled() || r.PathValue("method") != "EPay" || !s.throttle(r, "epay", 600) {
		return
	}
	info, ok := s.FCBoard.Payments[r.PathValue("uuid")]
	if !ok || !info.Channel.Validate() || !fcName.MatchString(info.Source) || info.ID <= 0 {
		return
	}
	raw := r.URL.RawQuery
	switch r.Method {
	case "GET":
	case "POST":
		kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if kind != "application/x-www-form-urlencoded" || raw != "" {
			return
		}
		data, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
		if e != nil {
			return
		}
		raw = string(data)
	default:
		return
	}
	if len(raw) > 8192 {
		return
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return
	}
	amount, ok := info.Channel.VerifyFCBoard(values)
	if !ok {
		return
	}
	number, ref := values.Get("out_trade_no"), values.Get("trade_no")
	var outcome string
	err = s.DB.QueryRow(r.Context(), `INSERT INTO fcboard_payment_checks(source,payment_id,order_number,receipt_hash,received,outcome)
        VALUES($1,$2,$3,$4,$5,CASE WHEN EXISTS(
          SELECT FROM fcboard_orders f JOIN orders o ON f.order_id=o.id
          WHERE f.source=$1 AND f.payment_id=$2 AND o.order_no=$3 AND o.status='paid'
          AND f.charged=$6 AND f.reference=$7) THEN 'verified_duplicate' ELSE 'manual_review' END)
        ON CONFLICT(source,payment_id,order_number,receipt_hash) DO UPDATE SET received=fcboard_payment_checks.received
        RETURNING outcome`, info.Source, info.ID, number, api.Hash([]byte(values.Encode())), time.Now().Unix(), amount, ref).Scan(&outcome)
	if err == nil && outcome == "verified_duplicate" {
		response = "success"
	}
}
