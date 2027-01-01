package control

import (
	"crypto/hmac"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/strictjson"
	"github.com/jackc/pgx/v5"
)

func fcQRDecode(w http.ResponseWriter, r *http.Request, v any) bool {
	const n = 16 << 10
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, n))
	if err != nil {
		return false
	}
	_, err = strictjson.Value(raw, n)
	return err == nil && json.Unmarshal(raw, v) == nil
}
func (s *Server) fcCreateQR(w http.ResponseWriter, r *http.Request) {
	if !s.FCBoard.hasGateway() {
		w.WriteHeader(404)
		return
	}
	if !s.rate(r) {
		fcFailure(w, 429, "请稍后重新扫码")
		return
	}
	var v struct {
		ID       string `json:"device_id"`
		Name     string `json:"device_name"`
		Platform string `json:"platform"`
		Version  string `json:"app_version"`
		OS       string `json:"os_version"`
		Ack      bool   `json:"delivery_ack"`
	}
	if !fcQRDecode(w, r, &v) {
		fcFailure(w, 400, "设备信息缺失")
		return
	}
	v.ID = strings.TrimSpace(v.ID)
	d := FCGatewayDevice{Name: strings.TrimSpace(v.Name), Platform: strings.ToLower(strings.TrimSpace(v.Platform)), Version: v.Version, OS: v.OS, Status: "active",
		Hash: s.FCBoard.gatewayHash("device", v.ID)}
	if d.Name == "" || v.ID == "" || !fcText(v.ID, 512) || !fcDeviceMetadata(d) {
		fcFailure(w, 400, "设备信息无效")
		return
	}
	challenge := "qrl_" + id()[:32]
	secret := "qpt_" + id()
	now := time.Now().Unix()
	until := min(now+120, s.FCBoard.Until)
	ctx := r.Context()
	tag, err := s.DB.Exec(ctx, `WITH expired AS (DELETE FROM fcboard_qr WHERE expires<=$7)
 INSERT INTO fcboard_qr(id,poll_hash,expires,ack,delivery,target,state)
 SELECT $1,$2,$3,$4,$5,$6,'pending' WHERE (SELECT count(*) FROM fcboard_qr WHERE expires>$7)<10000`,
		challenge, api.Hash([]byte(secret)), until, v.Ack, id(), d, now)
	if err != nil {
		fcFailure(w, 503, "暂时无法创建二维码")
		return
	}
	if tag.RowsAffected() != 1 {
		fcFailure(w, 429, "请稍后重新扫码")
		return
	}
	fcDGOK(w, map[string]any{"id": challenge, "poll_token": secret, "qr_data": "fastcat://login/qr?challenge=" + challenge,
		"delivery_ack": v.Ack, "expires_at": fcWhen(until)})
}

func (s *Server) fcUseQR(w http.ResponseWriter, r *http.Request) {
	if !s.FCBoard.hasGateway() {
		w.WriteHeader(404)
		return
	}
	if !s.rateClaim(r) {
		fcFailure(w, 429, "请稍后重试")
		return
	}
	ctx := r.Context()
	key := r.PathValue("challenge")
	ack := strings.HasSuffix(r.URL.Path, "/ack")
	approval := r.Method == "POST" && !ack
	var v struct {
		Token    string `json:"poll_token"`
		Delivery string `json:"delivery_id"`
	}
	var owner, digest string
	switch {
	case ack:
		if !fcQRDecode(w, r, &v) {
			fcFailure(w, 400, "无效的登录确认")
			return
		}
	case approval:
		var e error
		owner, digest, e = s.fcSession(r)
		if e != nil {
			fcSessionFailure(w, e)
			return
		}
	case r.Method == "GET" || r.Method == "DELETE":
		if tokens := r.URL.Query()["poll_token"]; len(tokens) == 1 {
			v.Token = tokens[0]
		}
	default:
		w.WriteHeader(405)
		return
	}
	var data map[string]any
	gone := errors.New("expired")
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var hash, state, delivery, issuer string
		var d FCGatewayDevice
		var expires int64
		var wantsAck, issued bool
		e := tx.QueryRow(ctx, `SELECT poll_hash,expires,ack,delivery,target,state,coalesce(issuer,''),issued
        FROM fcboard_qr WHERE id=$1 FOR UPDATE`, key).Scan(&hash, &expires, &wantsAck, &delivery, &d, &state, &issuer, &issued)
		if e != nil {
			return e
		}
		if !approval && !hmac.Equal([]byte(hash), []byte(api.Hash([]byte(v.Token)))) {
			return pgx.ErrNoRows
		}
		if expires <= time.Now().Unix() {
			return gone
		}
		data = map[string]any{"status": state, "expires_at": fcWhen(expires)}
		if ack {
			if !issued || !wantsAck || !hmac.Equal([]byte(v.Delivery), []byte(delivery)) {
				return pgx.ErrNoRows
			}
			_, e = tx.Exec(ctx, "UPDATE fcboard_qr SET state='consumed' WHERE id=$1", key)
			data["status"] = "consumed"
			return e
		}
		if r.Method == "DELETE" {
			if state != "pending" {
				return conflict
			}
			_, e = tx.Exec(ctx, "UPDATE fcboard_qr SET state='cancelled' WHERE id=$1", key)
			data["status"] = "cancelled"
			return e
		}
		if approval {
			if state != "pending" {
				return conflict
			}
			issuer = digest
		} else if state != "approved" {
			return nil
		}
		// Recheck the authorizer under the same account lock used for admission.
		var uid, addr string
		var limit int
		if e = tx.QueryRow(ctx, `SELECT a.id,a.email,p.device_limit FROM accounts a JOIN account_plans p ON p.account_id=a.id
      JOIN fcboard_sessions l ON l.account_id=a.id WHERE l.digest=$1 AND l.gateway AND NOT a.suspended AND a.closed_at=0
      FOR UPDATE OF a`, issuer).Scan(&uid, &addr, &limit); e != nil {
			return e
		}
		var valid bool
		if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM fcboard_sessions WHERE digest=$1 AND gateway
       AND account_id=$2 AND NOT revoked AND expires>extract(epoch FROM clock_timestamp()))`, issuer, uid).Scan(&valid); e != nil {
			return e
		}
		if !valid || approval && owner != uid {
			return unauthorized
		}
		if expires <= time.Now().Unix() {
			return gone
		}
		if approval {
			if e = requireDeviceSlot(ctx, tx, uid, limit); e != nil {
				return e
			}
			if _, e = tx.Exec(ctx, "UPDATE fcboard_qr SET issuer=$2,state='approved' WHERE id=$1", key, digest); e != nil {
				return e
			}
			data = map[string]any{"device_name": d.Name, "platform": d.Platform}
			return nil
		}
		// Acknowledged clients may poll again after a lost response. The bearer
		// is reproducible within this exchange and never saved in plaintext.
		token := "dg_" + s.FCBoard.gatewayHash("qr-delivery", key+"\x00"+delivery)
		target := FCGatewaySession{Digest: s.FCBoard.gatewayHash("session", token)}
		if !issued {
			var occupied int
			if e = s.fcDGAdmit(ctx, tx, uid, &d, target, limit, &occupied, false); e != nil {
				return e
			}
			if _, e = tx.Exec(ctx, `UPDATE fcboard_qr SET state=CASE WHEN ack THEN 'approved' ELSE 'consumed' END,
           target=$2,issued=true WHERE id=$1`, key, d); e != nil {
				return e
			}
		} else {
			if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM fcboard_sessions WHERE digest=$1 AND gateway AND
          account_id=$2 AND NOT revoked AND expires>extract(epoch FROM clock_timestamp()))`, target.Digest, uid).Scan(&valid); e != nil {
				return e
			}
			if !valid {
				return unauthorized
			}
		}
		if expires <= time.Now().Unix() {
			return gone
		}
		auth := "Bearer " + token
		data["login"] = map[string]any{"token": auth, "gateway_urls": legacyAt(r).Gateways, "auth_data": auth, "email": addr, "device": fcDGDevice(d, true, true),
			"device_limit": fcLimit(limit), "device_policy": "strict"}
		if wantsAck {
			data["delivery_id"] = delivery
		}
		return nil
	})
	switch {
	case err == nil:
		fcDGOK(w, data)
	case errors.Is(err, pgx.ErrNoRows):
		fcDGFail(w, 404, "QR_SESSION_NOT_FOUND", "无效的二维码")
	case errors.Is(err, gone):
		fcDGFail(w, 410, "QR_SESSION_EXPIRED", "二维码已过期，请刷新后重试")
	case errors.Is(err, conflict):
		fcDGFail(w, 409, "QR_SESSION_USED", "二维码已使用或设备已登录")
	case errors.Is(err, api.Error{Code: "device_limit"}):
		fcDGFail(w, 409, "DEVICE_LIMIT_EXCEEDED", "设备名额已满")
	case errors.Is(err, unauthorized):
		fcDGFail(w, 401, "DEVICE_SESSION_INVALID", "请先登录")
	default:
		fcFailure(w, 503, "暂时无法处理扫码登录")
	}
}
