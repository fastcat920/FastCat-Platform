package control

import (
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
	"github.com/jackc/pgx/v5"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

func (s *Server) giftRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/gift-batches", s.wrap(s.giftBatches, "admin"))
	m.HandleFunc("POST /v1/admin/gift-batches", s.wrap(s.writeGiftBatch, "admin"))
	m.HandleFunc("POST /v1/admin/gift-batches/export", s.wrap(s.exportGifts, "admin"))
	m.HandleFunc("POST /v1/admin/gift-batches/history", s.wrap(s.giftHistory, "admin"))
	m.HandleFunc("POST /v1/admin/gift-batches/cards", s.wrap(s.giftRecords, "admin"))
	m.HandleFunc("POST /v1/wallet/gifts/preview", s.wrap(s.previewGift, "user"))
	m.HandleFunc("GET /v1/wallet/gifts", s.wrap(s.ownedGifts, "user"))
}
func validGift(v api.GiftOffer) bool {
	b := v.Benefit
	if !b.Valid() {
		return false
	}
	switch v.Kind {
	case "balance":
		return v.Amount > 0 && v.Amount <= pricing.MaxAmount && b.Empty() && v.Plan == ""
	case "plan":
		return v.Plan != "" && v.Amount == 0 && b.Months+b.Days > 0
	case "duration":
		return v.Plan == "" && v.Amount == 0 && b.Bytes == 0 && b.Months+b.Days > 0
	case "traffic":
		return v.Plan == "" && v.Amount == 0 && b.Bytes > 0 && b.Months+b.Days == 0
	}
	return false
}
func (s *Server) giftBatches(q *request) (any, error) {
	rows, e := s.DB.Query(q, `SELECT b.id,b.revision,b.name,b.prefix,b.offer,b.expires,b.enabled,b.voided,t.*,b.created,coalesce((SELECT name FROM staff WHERE id=b.author),b.author),($1::boolean OR b.author=$2)
 FROM gift_batches b CROSS JOIN LATERAL(SELECT count(*),count(owner),count(*) FILTER(WHERE owner IS NOT NULL AND activated_at=0),count(*) FILTER(WHERE voided_at>0) FROM gift_batch_cards WHERE batch_id=b.id)t ORDER BY b.id DESC`, slices.Contains(q.staff.Roles, "manager"), q.staff.ID)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.GiftBatch])
}

var giftPrefix = regexp.MustCompile("^[A-Z0-9]{1,12}$")

const giftCipherLabel = "FastCat gift card export v1"
const maxGiftBatch = 5000

func (s *Server) writeGiftBatch(q *request) (any, error) {
	var request api.GiftBatchWrite
	if q.decode(&request) != nil || !shortName.MatchString(request.Key) {
		return nil, bad
	}
	v := request
	v.Name = strings.TrimSpace(v.Name)
	v.Prefix = strings.ToUpper(strings.TrimSpace(v.Prefix))
	now := time.Now().Unix()
	if v.Action == "create" {
		if v.ID != 0 || v.Revision != 0 || v.Name == "" || len(v.Name) > 192 || !giftPrefix.MatchString(v.Prefix) || !validGift(v.Offer) || v.Until <= now || v.Until > 253402300799 {
			return nil, bad
		}
	} else if v.ID <= 0 || v.Revision <= 0 {
		return nil, bad
	}
	if v.Action == "create" || v.Action == "append" {
		if v.Count < 1 || v.Count > maxGiftBatch {
			return nil, bad
		}
	} else if v.Count != 0 {
		return nil, bad
	}
	var batchID int64
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if v.Offer.Kind == "plan" || v.Action == "append" || v.Action == "resume" {
			if err := lockPlan(q, tx); err != nil {
				return err
			}
		}
		if _, e := tx.Exec(q, "SELECT pg_advisory_xact_lock(hashtextextended($1,5904))", q.staff.ID+"/"+v.Key); e != nil {
			return e
		}
		var same bool
		e := tx.QueryRow(q, "SELECT batch_id,request_hash=$3 FROM gift_batch_ops WHERE actor=$1 AND op_key=$2", q.staff.ID, v.Key, digest(request)).Scan(&batchID, &same)
		if e == nil {
			if same {
				return nil
			}
			return conflict
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		if v.Action == "create" {
			if e = tx.QueryRow(q, "INSERT INTO gift_batches(name,prefix,offer,expires,created,author) VALUES($1,$2,$3,$4,$5,$6) RETURNING id", v.Name, v.Prefix, v.Offer, v.Until, now, q.staff.ID).Scan(&batchID); e != nil {
				return e
			}
		} else {
			batchID = v.ID
			var enabled bool
			e = tx.QueryRow(q, "UPDATE gift_batches SET revision=revision+1 WHERE id=$1 AND revision=$2 AND NOT voided RETURNING enabled,prefix,offer,expires", v.ID, v.Revision).Scan(&enabled, &v.Prefix, &v.Offer, &v.Until)
			if errors.Is(e, pgx.ErrNoRows) {
				return conflict
			}
			if e != nil {
				return e
			}
			if v.Until <= now && v.Action != "void" && v.Action != "void_card" {
				return conflict
			}
			switch v.Action {
			case "pause", "resume":
				if enabled == (v.Action == "resume") {
					return conflict
				}
				_, e = tx.Exec(q, "UPDATE gift_batches SET enabled=$2 WHERE id=$1", v.ID, !enabled)
			case "void":
				if _, e = tx.Exec(q, "UPDATE gift_batches SET enabled=false,voided=true WHERE id=$1", v.ID); e == nil {
					_, e = tx.Exec(q, "UPDATE gift_batch_cards SET sealed=NULL,voided_at=$2 WHERE batch_id=$1 AND owner IS NULL AND voided_at=0", v.ID, now)
				}
			case "void_card":
				tag, err := tx.Exec(q, "UPDATE gift_batch_cards SET sealed=NULL,voided_at=$3 WHERE batch_id=$1 AND id=$2 AND owner IS NULL AND voided_at=0", v.ID, v.Card, now)
				if err != nil {
					return err
				}
				if tag.RowsAffected() != 1 {
					return conflict
				}
			case "append":
				var n int
				if e = tx.QueryRow(q, "SELECT count(*) FROM gift_batch_cards WHERE batch_id=$1", v.ID).Scan(&n); e != nil {
					return e
				}
				if n+v.Count > maxGiftBatch {
					return api.Error{Code: "batch_card_limit"}
				}
			default:
				return bad
			}
			if e != nil {
				return e
			}
		}
		if v.Offer.Kind == "plan" && (v.Count > 0 || v.Action == "resume") {
			if e = validPlans(q, tx, []string{v.Offer.Plan}); e != nil {
				return e
			}
			if e = requireCoverage(q, tx, v.Offer.Plan); e != nil {
				return e
			}
		}
		if v.Count > 0 {
			box := s.credentialCipher(giftCipherLabel)
			cards := pgx.CopyFromSlice(v.Count, func(i int) ([]any, error) {
				var b [15]byte
				rand.Read(b[:])
				code := v.Prefix + "-" + base32.StdEncoding.EncodeToString(b[:])
				hash := api.Hash([]byte(code))
				return []any{batchID, hash, code[len(code)-4:], box.Seal(nil, nil, []byte(code), []byte(hash))}, nil
			})
			if _, e = tx.CopyFrom(q, pgx.Identifier{"gift_batch_cards"}, []string{"batch_id", "hash", "suffix", "sealed"}, cards); e != nil {
				return e
			}
		}
		if _, e = tx.Exec(q, "INSERT INTO gift_batch_ops(actor,op_key,request_hash,batch_id) VALUES($1,$2,$3,$4)", q.staff.ID, v.Key, digest(request), batchID); e != nil {
			return e
		}
		_, e = tx.Exec(q, "UPDATE audit_events SET target=$2::bigint::text,reason=$3 WHERE id=$1", q.auditID, batchID, v.Action)
		return e
	})
	return map[string]int64{"id": batchID}, e
}

func (s *Server) exportGifts(q *request) (any, error) {
	var v api.GiftExport
	if q.decode(&v) != nil || !v.Confirm || v.ID < 1 || v.Revision < 1 {
		return nil, bad
	}
	var cards []string
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var owner string
		e := tx.QueryRow(q, "SELECT author FROM gift_batches WHERE id=$1 AND revision=$2 AND NOT voided AND expires>$3 FOR UPDATE", v.ID, v.Revision, time.Now().Unix()).Scan(&owner)
		if errors.Is(e, pgx.ErrNoRows) {
			return conflict
		}
		if e != nil {
			return e
		}
		if !slices.Contains(q.staff.Roles, "manager") && q.staff.ID != owner {
			return forbidden
		}
		rows, e := tx.Query(q, "SELECT hash,sealed FROM gift_batch_cards WHERE batch_id=$1 AND owner IS NULL AND voided_at=0 ORDER BY id", v.ID)
		if e != nil {
			return e
		}
		box := s.credentialCipher(giftCipherLabel)
		cards, e = pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
			var hash string
			var sealed []byte
			if err := row.Scan(&hash, &sealed); err != nil {
				return "", err
			}
			plain, err := box.Open(nil, nil, sealed, []byte(hash))
			return string(plain), err
		})
		if e != nil {
			return e
		}
		_, e = tx.Exec(q, "UPDATE audit_events SET target=$2::bigint::text,reason='导出未兑换卡 '||$3::integer::text||' 张' WHERE id=$1", q.auditID, v.ID, len(cards))
		return e
	})
	return cards, err
}

const giftRecordFields = `SELECT c.id,c.suffix,coalesce(a.email,''),CASE
 WHEN c.owner IS NOT NULL AND c.activated_at=0 THEN 'waiting'
 WHEN c.owner IS NOT NULL THEN 'redeemed'
 WHEN c.voided_at>0 THEN 'void'
 WHEN b.expires<=$1 THEN 'expired'
 WHEN NOT b.enabled THEN 'paused' ELSE 'ready' END,
 c.redeemed_at,c.activated_at,CASE WHEN c.owner IS NOT NULL AND c.activated_at=0 THEN a.expires ELSE 0 END,b.name,b.offer
 FROM gift_batch_cards c JOIN gift_batches b ON b.id=c.batch_id LEFT JOIN accounts a ON a.id=c.owner `

// Never put the secret, its hash or any wallet balance in a marketing view.
func (s *Server) giftHistory(q *request) (any, error) {
	var in struct{ Batch, Card int64 }
	if q.decode(&in) != nil || in.Batch < 1 || in.Card < 1 {
		return nil, bad
	}
	return s.inspectRow(q, `SELECT c.suffix,c.redeemed_at,c.activated_at,b.offer,a.member_no,a.email,
coalesce((SELECT l.delta FROM money_ledger l WHERE l.event='gift' AND l.reference=c.hash AND l.account_id=c.owner AND l.pocket='balance'),0) credit,
(SELECT x.benefit FROM benefit_grants x WHERE x.account_id=c.owner AND x.source='gift' AND x.reference=c.hash) benefit
FROM gift_batch_cards c JOIN gift_batches b ON b.id=c.batch_id JOIN accounts a ON c.owner=a.id WHERE c.batch_id=$1 AND c.id=$2`, in.Batch, in.Card)
}
func (s *Server) giftRecords(q *request) (any, error) {
	var v struct {
		ID     int64
		Search string
		State  string
		Offset int
	}
	if q.decode(&v) != nil || v.ID < 1 || v.Offset < 0 || v.Offset >= maxGiftBatch || len(v.Search) > 255 {
		return nil, bad
	}
	rows, e := s.DB.Query(q, `SELECT * FROM (`+giftRecordFields+` WHERE c.batch_id=$2 AND ($3::text='' OR strpos(lower(a.email),lower($3))>0 OR strpos(lower(c.suffix),lower($3))>0)) AS data(id,suffix,email,state,redeemed,activated,scheduled,name,offer) WHERE ($4='' OR state=$4) ORDER BY id DESC LIMIT 51 OFFSET $5`, time.Now().Unix(), v.ID, strings.TrimSpace(v.Search), v.State, v.Offset)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.GiftCardRecord])
}
func (s *Server) ownedGifts(q *request) (any, error) {
	rows, e := s.DB.Query(q, `SELECT * FROM (`+giftRecordFields+` WHERE c.owner=$2
 UNION ALL SELECT 0,suffix,'','redeemed',redeemed_at,redeemed_at,0,'余额卡',jsonb_build_object('kind','balance','amount',amount,'benefit','{}'::jsonb)
 FROM gifts g WHERE owner=$2 AND NOT EXISTS(SELECT FROM gift_batch_cards c WHERE c.hash=g.hash)
 UNION ALL SELECT -id,suffix,'','redeemed',redeemed,redeemed,0,name,offer FROM imported_gift_history WHERE owner=$2
 ) AS data(id,suffix,email,state,redeemed,activated,scheduled,name,offer) ORDER BY (state='waiting') DESC,redeemed DESC,id DESC LIMIT 100`, time.Now().Unix(), q.account)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.GiftCardRecord])
}
