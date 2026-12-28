package control

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/rulefeed"
	"github.com/jackc/pgx/v5"
	"time"
)

func (s *Server) ruleAdmin(q *request) (any, error) {
	if q.r.Method == "GET" {
		r, e := getRules(q, s.DB, false)
		if e != nil {
			return nil, e
		}
		rows, e := s.DB.Query(q, "SELECT manifest,platform,percent,created,kind FROM rule_releases ORDER BY revision DESC LIMIT 12")
		if e != nil {
			return nil, e
		}
		history, e := pgx.CollectRows(rows, pgx.RowToStructByPos[ruleRelease])
		if e != nil {
			return nil, e
		}
		stats, e := ruleStats(q, s.DB, time.Now().Unix())
		if e != nil {
			return nil, e
		}
		return map[string]any{"stats": stats, "state": r, "history": history, "sources": rulefeed.Sources}, nil
	}
	var in struct {
		Action                     string
		Settings                   ruleSchedule
		Revision, Restore, Checked int64
		Platform                   string
		Percent                    int
		Confirm                    bool
	}
	if q.decode(&in) != nil {
		return nil, bad
	}
	tx, e := s.DB.Begin(q)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback(q)
	r, e := getRules(q, tx, true)
	if e != nil {
		return nil, e
	}
	now := time.Now().Unix()
	switch in.Action {
	case "settings":
		if !in.Settings.valid() {
			return nil, bad
		}
		_, e = tx.Exec(q, "UPDATE rule_catalog SET settings=$1", in.Settings)
	case "check":
		if r.Requested || r.Busy > now {
			return nil, conflict
		}
		_, e = tx.Exec(q, "UPDATE rule_catalog SET requested=true")
	case "publish", "restore":
		last, err := lastRule(q, tx)
		if err != nil {
			return nil, err
		}
		if last.Revision != in.Revision {
			return nil, conflict
		}
		var files api.RuleSet
		kind := "manual"
		if in.Action == "restore" {
			var m api.RuleManifest
			if err = tx.QueryRow(q, "SELECT manifest FROM rule_releases WHERE revision=$1", in.Restore).Scan(&m); err != nil {
				return nil, err
			}
			if !m.Valid() {
				return nil, bad
			}
			files = m.Files
			kind = "restore"
		} else {
			if r.Candidate == nil || r.Checked != in.Checked || r.Fault != "" || r.Requested || r.Busy > now || r.Warning != "" && !in.Confirm {
				return nil, conflict
			}
			files = *r.Candidate
		}
		e = s.publishRules(q, tx, files, in.Platform, in.Percent, kind, q.staff.ID, now)
	default:
		return nil, bad
	}
	if e != nil {
		return nil, e
	}
	if e = tx.Commit(q); e != nil {
		return nil, e
	}
	if in.Action == "check" {
		select {
		case s.ruleWake <- struct{}{}:
		default:
		}
	}
	return api.Result{OK: true}, nil
}
