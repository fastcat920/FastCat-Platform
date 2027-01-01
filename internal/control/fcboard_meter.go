package control

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"time"

	"fastcat.local/platform/internal/strictjson"
	"github.com/jackc/pgx/v5"
)

type FCBoardTraffic struct {
	History  []FCBoardStat    `json:"history"`
	Barriers []FCBoardBarrier `json:"barriers"`
}
type FCBoardStat struct {
	User int64 `json:"user_id"`
	At   int64 `json:"record_at"`
	Up   int64 `json:"u"`
	Down int64 `json:"d"`
	Rate int64 `json:"rate_bp"`
}
type FCBoardBarrier struct {
	Node        int64            `json:"node"`
	Cut         int64            `json:"cut"`
	QueuesEmpty bool             `json:"queues_empty"`
	Pending     int              `json:"pending"`
	Unconfirmed int              `json:"unconfirmed"`
	Applied     []FCBoardReceipt `json:"applied"`
}
type FCBoardReceipt struct {
	Batch       string `json:"batch"`
	Fingerprint string `json:"fingerprint"`
}

var fcBatchPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,96}$`)

// FCBoard counted each direction separately via integer Redis increments.
// Never reapply a multiplier to the imported u/d balances.
func fcCharge(n, rate int64) (int64, bool) {
	if n < 0 || n > fcMaxValue || rate < 0 || rate > 1000000 {
		return 0, false
	}
	charged := n/10000*rate + n%10000*rate/10000
	return charged, charged <= fcMaxValue
}
func fcValidTraffic(up, down, rate int64) (int64, int64, bool) {
	u, ok := fcCharge(up, rate)
	d, valid := fcCharge(down, rate)
	return u, d, ok && valid && up+down <= fcMaxValue && u+d <= fcMaxValue
}
func (job *fcImport) importMeters() error {
	v := job.data.Traffic
	if v == nil {
		return nil
	}
	if v.History == nil || v.Barriers == nil {
		job.report.issue(0, "traffic_scope_incomplete")
		return nil
	}
	nodes := map[int64]bool{}
	for _, n := range job.data.Nodes {
		nodes[n.ID] = false
	}
	for _, b := range v.Barriers {
		if done, exists := nodes[b.Node]; !exists || done || b.Cut != job.data.Captured || !b.QueuesEmpty || b.Pending != 0 || b.Unconfirmed != 0 || b.Applied == nil {
			job.report.issue(b.Node, "traffic_not_reconciled")
			continue
		}
		nodes[b.Node] = true
		if _, e := job.tx.Exec(job, "INSERT INTO fcboard_barriers VALUES($1,$2,$3)", job.data.Source, b.Node, b.Cut); e != nil {
			return e
		}
		job.report.MeterBarriers++
		for _, receipt := range b.Applied {
			if !fcBatchPattern.MatchString(receipt.Batch) || !fcHash.MatchString(receipt.Fingerprint) {
				job.report.issue(b.Node, "invalid_traffic_receipt")
				continue
			}
			tag, e := job.tx.Exec(job, `INSERT INTO fcboard_batches(source,legacy_id,batch,fingerprint,received,opening) VALUES($1,$2,$3,$4,$5,true) ON CONFLICT DO NOTHING`, job.data.Source, b.Node, receipt.Batch, receipt.Fingerprint, b.Cut)
			if e != nil {
				return e
			}
			if tag.RowsAffected() != 1 {
				job.report.issue(b.Node, "duplicate_traffic_receipt")
				continue
			}
			job.report.OldReceipts++
		}
	}
	for _, n := range job.data.Nodes {
		if n.Enabled && n.Parent == 0 && !nodes[n.ID] {
			job.report.issue(n.ID, "missing_traffic_barrier")
		}
	}
	for _, h := range v.History {
		uid := job.accounts[h.User]
		when := time.Unix(h.At, 0).In(fcZone)
		u, d, ok := fcValidTraffic(h.Up, h.Down, h.Rate)
		if !ok || uid == "" || h.At < 1 || h.At > job.data.Captured || when.Hour()+when.Minute()+when.Second() != 0 {
			job.report.issue(h.User, "invalid_traffic_history")
			continue
		}
		tag, e := job.tx.Exec(job, `INSERT INTO imported_daily_usage VALUES($1,$2::date,$3,$4,$5,$6,true) ON CONFLICT DO NOTHING`,
			uid, when.Format("2006-01-02"), h.Rate, h.Up, h.Down, u+d)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			job.report.issue(h.User, "duplicate_traffic_day")
			continue
		}
		job.report.TrafficDays++
	}
	return nil
}

func (s *Server) fcTrafficLog(w http.ResponseWriter, r *http.Request, a fcAccount) {
	rows, err := s.DB.Query(r.Context(), `SELECT extract(epoch FROM day::timestamp AT TIME ZONE 'Asia/Shanghai')::bigint,rate_bp,
 sum(up)::bigint,sum(down)::bigint FROM imported_daily_usage WHERE account_id=$1 AND day>=(now() AT TIME ZONE 'Asia/Shanghai')::date-29
 GROUP BY day,rate_bp ORDER BY day DESC,rate_bp`, a.ID)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	data, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (map[string]any, error) {
		var at, rate, u, d int64
		e := r.Scan(&at, &rate, &u, &d)
		return map[string]any{"user_id": a.Legacy, "record_at": at, "server_rate": float64(rate) / 1e4, "u": u, "d": d}, e
	})
	if err != nil {
		w.WriteHeader(503)
		return
	}
	fcData(w, data)
}

// Structured decoding rejects duplicate object keys, negatives, decimals,
// aliased integer keys ("01"), wrong arity and oversized lists.
func fcReadRows(w http.ResponseWriter, r *http.Request) (map[string]any, []int64, error) {
	const max = 4 << 20
	body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, max))
	if e != nil {
		return nil, nil, bad
	}
	value, e := strictjson.Value(body, max)
	if e != nil {
		return nil, nil, bad
	}
	rows, ok := value.(map[string]any)
	if !ok || len(rows) > 50000 {
		return nil, nil, bad
	}
	ids := make([]int64, 0, len(rows))
	for k, row := range rows {
		n, e := strconv.ParseInt(k, 10, 64)
		if e != nil || n <= 0 || strconv.FormatInt(n, 10) != k {
			return nil, nil, bad
		}
		if _, ok := row.([]any); !ok {
			return nil, nil, bad
		}
		ids = append(ids, n)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return rows, ids, nil
}
func fcValue(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, e := n.Int64()
	return i, e == nil && i >= 0 && strconv.FormatInt(i, 10) == n.String()
}
func (s *Server) fcPush(ctx context.Context, l FCBoardNodeLink, n int64, batch string, rows map[string]any, ids []int64) error {
	if len(ids) == 0 || !fcBatchPattern.MatchString(batch) {
		return bad
	}
	fingerprint := digest(rows)
	var blocked bool
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		now := time.Now().Unix()
		var rate int64
		if e := tx.QueryRow(ctx, `SELECT f.rate FROM fcboard_nodes f JOIN fcboard_barriers b USING(source,legacy_id)
        WHERE f.source=$1 AND f.legacy_id=$2 AND f.enabled AND b.cut<=$3 FOR SHARE OF f`, l.Source, n, now).Scan(&rate); e != nil {
			return e
		}
		tag, e := tx.Exec(ctx, `INSERT INTO fcboard_batches(source,legacy_id,batch,fingerprint,received,opening) VALUES($1,$2,$3,$4,$5,false) ON CONFLICT DO NOTHING`, l.Source, n, batch, fingerprint, now)
		if e != nil {
			return e
		}
		if tag.RowsAffected() == 0 {
			var same bool
			if e = tx.QueryRow(ctx, `SELECT fingerprint=$4 AND NOT quarantined FROM fcboard_batches WHERE source=$1 AND legacy_id=$2 AND batch=$3`, l.Source, n, batch, fingerprint).Scan(&same); e != nil {
				return e
			}
			if !same {
				return conflict
			}
			return nil
		}
		// Lock all affected accounts in a stable order before posting any bytes.
		records, e := tx.Query(ctx, `SELECT f.legacy_id,a.id,a.period,a.used FROM accounts a
        JOIN fcboard_users f ON f.account_id=a.id
        JOIN fcboard_admissions m ON m.account_id=a.id AND m.source=f.source AND m.legacy_id=$2 AND m.period=a.period
        WHERE f.source=$1 AND f.legacy_id=ANY($3::bigint[]) AND a.deleted_at=0
        AND (a.reset_at=0 OR a.reset_at>$4) ORDER BY a.id FOR UPDATE OF a`, l.Source, n, ids, now)
		if e != nil {
			return e
		}
		type row struct {
			Legacy       int64
			Account      string
			Period, Used int64
		}
		people, e := pgx.CollectRows(records, pgx.RowToStructByPos[row])
		if e != nil {
			return e
		}
		if len(people) != len(ids) {
			// A later membership refresh must not legitimize a rejected batch.
			blocked = true
			_, e = tx.Exec(ctx, "UPDATE fcboard_batches SET quarantined=true WHERE source=$1 AND legacy_id=$2 AND batch=$3", l.Source, n, batch)
			return e
		}
		commands := &pgx.Batch{}
		for _, p := range people {
			parts := rows[strconv.FormatInt(p.Legacy, 10)].([]any)
			if len(parts) != 2 {
				return bad
			}
			u, valid := fcValue(parts[0])
			d, valid2 := fcValue(parts[1])
			bu, bd, ok := fcValidTraffic(u, d, rate)
			if !ok || !valid || !valid2 || p.Used > fcMaxValue-bu-bd {
				return bad
			}
			commands.Queue(`INSERT INTO fcboard_usage VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, l.Source, n, batch, p.Account, p.Period, u, d, bu, bd)
			commands.Queue(`INSERT INTO fcboard_counters VALUES($1,$2,$3,$4)
            ON CONFLICT(account_id,period) DO UPDATE SET upstream=fcboard_counters.upstream+excluded.upstream,
            downstream=fcboard_counters.downstream+excluded.downstream`, p.Account, p.Period, bu, bd)
			commands.Queue(`INSERT INTO imported_daily_usage VALUES($1,(to_timestamp($2) AT TIME ZONE 'Asia/Shanghai')::date,$3,$4,$5,$6,false)
            ON CONFLICT(account_id,day,rate_bp,snapshot) DO UPDATE SET up=imported_daily_usage.up+excluded.up,
            down=imported_daily_usage.down+excluded.down,billed=imported_daily_usage.billed+excluded.billed`, p.Account, now, rate, u, d, bu+bd)
			commands.Queue("UPDATE accounts SET used=used+$1 WHERE id=$2 AND period=$3", bu+bd, p.Account, p.Period)
		}
		return tx.SendBatch(ctx, commands).Close()
	})
	if err == nil && blocked {
		return conflict
	}
	return err
}

func fcNodeStatus(e error) int {
	if e == nil {
		return http.StatusOK
	}
	if errors.Is(e, bad) {
		return 400
	}
	if errors.Is(e, conflict) || errors.Is(e, pgx.ErrNoRows) {
		return 409
	}
	return http.StatusServiceUnavailable
}
