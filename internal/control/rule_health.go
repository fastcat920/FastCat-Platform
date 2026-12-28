package control

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

func init() {
	noticeCatalog["rules.alert"] = noticeSpec{"分流规则库异常", "admin", "config", noticeText{"分流规则库异常", "{reason}。请检查分流规则库和发布记录。"}, noticeText{"Routing library alert", "{reason}. Check the routing library and release history."}, []string{"reason"}}
}

func ruleAlert(ctx context.Context, tx pgx.Tx, ref, reason string) error {
	_, e := tx.Exec(ctx, `INSERT INTO notification_events(kind,ref,fields)
 SELECT 'rules.alert',$1,$2 FROM rule_catalog WHERE (settings->>'notify')::boolean ON CONFLICT DO NOTHING`, ref, map[string]string{"reason": reason})
	return e
}

// A report carries no browsing information. Only changes and a daily heartbeat write to disk.
func (s *Server) recordRules(q *request, m *api.RuleManifest, now int64) {
	if m == nil || q.device == "" {
		return
	}
	value, state, ok := strings.Cut(q.r.Header.Get("X-FCP-Rule-State"), "/")
	if !ok {
		return
	}
	rev, err := strconv.ParseInt(value, 10, 64)
	if err != nil || rev < 0 || rev > m.Revision {
		return
	}
	switch state {
	case "builtin", "ready", "updating", "retry":
	default:
		return
	}
	ctx, cancel := context.WithTimeout(q, 300*time.Millisecond)
	defer cancel()
	// Do not let a delayed request overwrite a newer assignment or successful install.
	_, _ = s.DB.Exec(ctx, `INSERT INTO rule_receipts(device,desired,revision,state,seen)
 SELECT $1,$2,$3,$4,$5 WHERE NOT EXISTS(SELECT FROM rule_receipts WHERE device=$1 AND desired=$2 AND revision=$3 AND state=$4 AND seen>$5::bigint-86400)
 ON CONFLICT(device) DO UPDATE SET desired=excluded.desired, revision=excluded.revision,state=excluded.state,seen=excluded.seen
 WHERE (rule_receipts.desired,rule_receipts.revision)<=(excluded.desired,excluded.revision)`, q.device, m.Revision, rev, state, now)
}

type ruleStat struct {
	Revision int64 `json:"revision"`
	Total    int   `json:"total"`
	Ready    int   `json:"ready"`
	Failed   int   `json:"failed"`
}

func ruleStats(ctx context.Context, db networkReader, now int64) ([]ruleStat, error) {
	rows, e := db.Query(ctx, `SELECT desired,count(*),count(*) FILTER(WHERE revision=desired),count(*) FILTER(WHERE revision<desired AND state='retry')
 FROM rule_receipts r JOIN devices d ON d.id=r.device WHERE NOT d.revoked AND r.seen>=$1 GROUP BY desired ORDER BY desired DESC`, now-30*86400)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ruleStat])
}
func (s *Server) checkRuleHealth(ctx context.Context, now int64) error {
	tx, e := s.DB.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	r, e := getRules(ctx, tx, true)
	if e != nil || !r.Settings.Notify {
		return e
	}
	day := time.Unix(now, 0).In(ruleLocation).Format("20060102")
	if r.Failures >= 3 {
		if e = ruleAlert(ctx, tx, "fetch/"+day, "上游规则连续检查失败，已保留上次可用版本"); e != nil {
			return e
		}
	}
	if r.Warning != "" || strings.HasPrefix(r.Fault, "自动发布") {
		if e = ruleAlert(ctx, tx, "pause/"+day, r.Warning+r.Fault); e != nil {
			return e
		}
	}
	stats, e := ruleStats(ctx, tx, now)
	if e != nil {
		return e
	}
	for _, st := range stats {
		if st.Failed >= 5 && st.Failed*10 >= st.Total {
			if e = ruleAlert(ctx, tx, fmt.Sprintf("retry/%d/%s", st.Revision, day), fmt.Sprintf("第 %d 版有 %d/%d 台设备更新失败", st.Revision, st.Failed, st.Total)); e != nil {
				return e
			}
		}
	}
	return tx.Commit(ctx)
}
