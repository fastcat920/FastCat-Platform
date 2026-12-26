package cutover

import (
	"context"
	_ "embed"
	"errors"
	"fmt"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/media"
	"fastcat.local/platform/internal/operations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schema string

type Manager struct{ DB *pgxpool.Pool }

// Stage only accepts a reviewed, final snapshot after the source writer has
// been frozen and drained. The regular API never installs these triggers.
// The supplied digest must come from the independently approved review step.
func (m Manager) Stage(ctx context.Context, x Export, approved string) (Evidence, error) {
	s, e := x.Check()
	if e != nil {
		return Evidence{}, e
	}
	if approved != s.Digest {
		return Evidence{}, ErrState
	}
	var b Bundle
	e = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(62381119)"); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, schema); e != nil {
			return e
		}
		tag, e := tx.Exec(ctx, `INSERT INTO handovers(batch,digest,captured,waves,baseline) VALUES($1,$2,$3,$4,$5)
  ON CONFLICT(batch) DO NOTHING`, x.Batch, s.Digest, x.AsOf, s.Waves, s)
		if e != nil {
			return e
		}
		if tag.RowsAffected() == 0 {
			var same bool
			if e = tx.QueryRow(ctx, "SELECT digest=$2 FROM handovers WHERE batch=$1", x.Batch, approved).Scan(&same); e != nil {
				return e
			}
			if !same {
				return ErrState
			}
			if e = checkAccess(ctx, tx, x.Batch); e != nil {
				return e
			}
			if e = verifyLog(ctx, tx, x.Batch); e != nil {
				return e
			}
			b, e = read(ctx, tx, x.Batch, 0, false)
			if e == nil && b.Count != s.Accounts {
				return ErrMismatch
			}
			return e
		}
		plans := map[string]api.CatalogItem{}
		for _, v := range x.Plans {
			plans[v.Item.Plan] = v.Item
		}
		if e = stageInventory(ctx, tx, x); e != nil {
			return e
		}
		// Seed the account rows before the second pass so invitation edges may
		// point forward. Install the writer fence only after the baseline is built.
		var q pgx.Batch
		for _, v := range x.Accounts {
			id := mapped("account", v.ID)
			var carried int64
			for _, o := range v.Orders {
				if o.State == "paid" {
					carried += o.Quote.Returned - o.Quote.Reused
				}
			}
			if carried < 0 || carried > v.Balance {
				return ErrMismatch
			}
			q.Queue(`INSERT INTO accounts(id,email,secret,rekey,plan_id,expires,suspended,used,period,balance,commission,member_bp,referral_bp,all_orders,invite_code,reset_at,carried_balance)
   VALUES($1,$2,$3,true,$4,$5,true,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`, id, v.Email, []byte(v.Credential), v.Plan, v.Expires, v.Used, v.Period, v.Balance, v.Commission, v.MemberBP, v.ReferralBP, v.AllOrders, v.InviteCode, v.ResetAt, carried)
			if q.Len() >= 256 {
				if e = flush(ctx, tx, &q); e != nil {
					return e
				}
			}
		}
		if e = flush(ctx, tx, &q); e != nil {
			return e
		}
		for _, v := range x.Accounts {
			if e = stageMember(&q, v, plans[v.Plan], x.Batch); e != nil {
				return e
			}
			if q.Len() >= 256 {
				if e = flush(ctx, tx, &q); e != nil {
					return e
				}
			}
		}
		if e = flush(ctx, tx, &q); e != nil {
			return e
		}
		if e = logStep(ctx, tx, x.Batch, 0, "stage", s.Digest); e != nil {
			return e
		}
		b, e = read(ctx, tx, x.Batch, 0, true)
		if e != nil {
			return e
		}
		if b.Count != s.Accounts || b.Changed != 0 || b.Balance != s.Wallet || b.Commission != s.Commissions || b.Traffic != s.Traffic {
			return ErrMismatch
		}
		return nil
	})
	if e != nil {
		return Evidence{}, e
	}
	return b.Evidence, nil
}
func flush(ctx context.Context, tx pgx.Tx, q *pgx.Batch) error {
	if q.Len() == 0 {
		return nil
	}
	e := tx.SendBatch(ctx, q).Close()
	*q = pgx.Batch{}
	return e
}
func stageInventory(ctx context.Context, tx pgx.Tx, x Export) error {
	var q pgx.Batch
	lines := map[string]bool{}
	for _, plan := range x.Plans {
		p := plan.Item
		q.Queue("INSERT INTO plans(id,name,device_limit,quota) VALUES($1,$2,$3,$4)", p.Plan, p.Name, p.Devices, p.Quota)
		q.Queue("INSERT INTO products(plan_id,config) VALUES($1,$2)", p.Plan, p.Product)
		link(&q, x.Batch, "plan", plan.Old, p.Plan)
		link(&q, x.Batch, "approved-lines", plan.Old, approvedSet(plan))
		for _, l := range plan.Lines {
			var good bool
			if e := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM available_lines WHERE id=$1)", l.Target).Scan(&good); e != nil {
				return e
			}
			if !good {
				return fmt.Errorf("%w: unavailable route", ErrHold)
			}
			if !lines[l.Old] {
				link(&q, x.Batch, "line", l.Old, l.Target)
				lines[l.Old] = true
			}
			q.Queue("INSERT INTO plan_lines(plan_id,line_id) VALUES($1,$2)", p.Plan, l.Target)
		}
	}
	for _, a := range x.Articles {
		q.Queue("INSERT INTO articles(id,kind,title,body,published,revision,updated) VALUES($1,$2,$3,$4,$5,$6,$7)", a.ID, a.Kind, a.Title, a.Body, a.Published, a.Revision, a.Updated)
		q.Queue("INSERT INTO article_edits(id,revision,data,actor) VALUES($1,$2,$3,'migration')", a.ID, a.Revision, a)
		link(&q, x.Batch, "article", a.ID, a.ID)
	}
	for i, r := range x.Resources {
		key := fmt.Sprintf("inventory-%d", i)
		job := api.ResourceJob{ID: mapped("resource", x.Batch+"."+key), Spec: r, Deadline: x.AsOf, State: "active", External: r.External, Revision: 1, Updated: x.AsOf}
		owner := "migration-" + x.Batch
		job.Seal = operations.Seal(job, owner)
		q.Queue(`INSERT INTO resource_jobs(id,owner,op_key,spec,deadline,seal,state,external_id,updated)
   VALUES($1,$2,$3,$4,$5,$6,'active',$7,$5)`, job.ID, owner, key, r, x.AsOf, job.Seal, r.External)
		q.Queue("INSERT INTO resource_events(job,state,at,reason) VALUES($1,'active',$2,'manual-inventory')", job.ID, x.AsOf)
		link(&q, x.Batch, "resource", fingerprint([]string{r.Account, r.Region, r.Kind, r.External}), job.ID)
	}
	return flush(ctx, tx, &q)
}
func link(q *pgx.Batch, batch, kind, old, current string) {
	q.Queue("INSERT INTO handover_map(kind,original,current_id,batch) VALUES($1,$2,$3,$4)", kind, old, current, batch)
}
func stageMember(q *pgx.Batch, a Member, p api.CatalogItem, batch string) error {
	uid := mapped("account", a.ID)
	link(q, batch, "account", a.ID, uid)
	if a.Inviter != "" {
		q.Queue("UPDATE accounts SET inviter=$1 WHERE id=$2", mapped("account", a.Inviter), uid)
	}
	for _, d := range a.Devices {
		link(q, batch, "inventory", d.Old, uid)
	}
	for _, v := range a.Ledger {
		q.Queue(`INSERT INTO money_ledger(account_id,pocket,delta,after_value,event,reference,created)
  VALUES($1,$2,$3,$4,$5,$6,$7)`, uid, v.Pocket, v.Change, v.After, v.Event, entryReference(v), v.Created)
	}
	for _, o := range a.Orders {
		oid := mapped("order", o.ID)
		link(q, batch, "order", o.ID, oid)
		price := o.Quote
		price.CouponID = optional("coupon", price.CouponID)
		// Keep the historical state out of the native payment callback namespace.
		q.Queue(`INSERT INTO orders(id,account_id,op_key,request_hash,quote,status,created,expires,paid,order_no,service_until)
   VALUES($1,$2,'history:'||$1,$3,$4,$5,$6,$7,nullif($8::bigint,0),nullif($9,''),$10)`, oid, uid, fingerprint(o), price, o.State, o.Created, o.Expires, o.Paid, o.Number, o.ServiceUntil)
	}
	for _, v := range a.Coupons {
		c := v.Data
		c.ID = mapped("coupon", v.Data.ID)
		link(q, batch, "coupon", v.Data.ID, c.ID)
		q.Queue("INSERT INTO coupons(id,account_id,data,used) VALUES($1,$2,$3,nullif($4,''))", c.ID, uid, c, optional("order", v.Used))
	}
	for _, g := range a.Gifts {
		q.Queue("INSERT INTO gifts(hash,amount,expires,owner) VALUES($1,$2,$3,$4)", g.Hash, g.Amount, g.Expires, uid)
	}
	for _, w := range a.Withdrawals {
		wid := mapped("withdrawal", w.ID)
		link(q, batch, "withdrawal", w.ID, wid)
		q.Queue(`INSERT INTO withdrawals(id,account_id,op_key,request_hash,amount,method,destination,status,created)
    VALUES($1,$2,'history:'||$1,$3,$4,$5,'[archived]',$6,$7)`, wid, uid, fingerprint(w), w.Amount, w.Method, w.State, w.Created)
	}
	if len(a.History) > 0 {
		thread := mapped("thread", a.ID)
		q.Queue("INSERT INTO support_threads(id,account_id,closed,created) VALUES($1,$2,true,to_timestamp($3::bigint))", thread, uid, a.History[0].At)
		for _, h := range a.History {
			var file any
			var f api.ChatPhoto
			var e error
			if len(h.Photo) > 0 {
				file = mapped("file", h.ID)
				f, e = media.Photo(h.Photo)
				if e != nil {
					return e
				}
			}
			sender := "用户"
			if h.Staff {
				sender = "历史客服"
			}
			op := mapped("message", h.ID)
			link(q, batch, "message", h.ID, op)
			q.Queue(`INSERT INTO support_messages(thread_id,actor,from_staff,sender,body,op_key,fingerprint,created,file_id)
     VALUES($1,'archive',$2,$3,$4,$5,$6,$7,$8)`, thread, h.Staff, sender, h.Text, op, fingerprint(h), h.At, file)
			if file != nil {
				q.Queue("INSERT INTO support_images(id,mime,bytes) VALUES($1,$2,$3)", file, f.Type, f.Image)
			}
		}
		q.Queue(`UPDATE support_threads SET latest=q.last,staff_seen=q.last,member_seen=q.last
   FROM (SELECT max(seq) AS last FROM support_messages WHERE thread_id=$1) q WHERE id=$1`, thread)
	}
	initial, e := expected(a, p)
	if e != nil {
		return errors.Join(ErrMismatch, e)
	}
	q.Queue(`INSERT INTO handover_members(account_id,batch,wave,old_id,disabled,old_period,old_usage,inventory,baseline,identity_hash)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, uid, batch, a.Wave, a.ID, a.Suspended, a.Period, a.Used, a.Devices, initial, api.Hash([]byte(a.Email)))
	return nil
}
