package control

import (
	_ "embed"
	"errors"
	"net/http"
	"strconv"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

//go:embed desk_stats.sql
var deskStatsSchema string

func (s *Server) deskStatsRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /v1/support/rating", s.wrap(s.rateDeskRound, "chat"))
	m.HandleFunc("GET /v1/admin/support/stats/{days}", s.wrap(s.deskStats, "admin"))
}

// Used both to offer the control to a customer and to accept the vote.
// A welcome or queue message alone is not a service reply.
const deskRateable = `r.rating=0 AND (r.first_human>0 OR r.first_ai>0)
 AND r.ended>0 AND r.ended<=$2 AND r.ended>$2::bigint-86400`

func (s *Server) rateDeskRound(q *request) (any, error) {
	var in struct {
		Thread string
		Round  int64
		Rating int
	}
	if q.decode(&in) != nil || !shortName.MatchString(in.Thread) || in.Round < 1 || in.Rating < 1 || in.Rating > 5 {
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		// Use the same ownership check and thread lock as send/reopen.
		// Re-check the round after the lock, and accept only its first vote.
		t, err := threadFor(q, tx, in.Thread)
		if errors.Is(err, pgx.ErrNoRows) {
			return forbidden
		}
		if err != nil {
			return err
		}
		if !t.Closed || t.Round != in.Round || !t.CanRate {
			return conflict
		}
		tag, err := tx.Exec(q, `UPDATE support_rounds r SET rating=$4
 WHERE r.thread_id=$1 AND r.round_no=$3 AND `+deskRateable, t.ID, time.Now().Unix(), t.Round, in.Rating)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return conflict
		}
		return nil
	})
	return api.Result{OK: true}, err
}

type deskMetrics struct {
	AIClosed             int64   `json:"aiClosed"`
	AIOnly               int64   `json:"aiOnly"`
	P90                  int64   `json:"p90"`
	Limits               int64   `json:"limits"`
	Misses               int64   `json:"misses"`
	Failures             int64   `json:"failures"`
	Takeovers            int64   `json:"takeovers"`
	Requested            int64   `json:"requested"`
	ID                   string  `json:"id,omitempty"`
	Name                 string  `json:"name,omitempty"`
	Total                int64   `json:"total"`
	Closed               int64   `json:"closed"`
	Open                 int64   `json:"open"`
	Human                int64   `json:"human"`
	AI                   int64   `json:"ai"`
	Handoff              int64   `json:"handoff"`
	AIHandoff            int64   `json:"aiHandoff"`
	FirstReplies         int64   `json:"firstReplies"`
	FirstResponseSeconds float64 `json:"firstResponseSeconds"`
	Rated                int64   `json:"rated"`
	AverageRating        float64 `json:"averageRating"`
	Satisfied            int64   `json:"satisfied"`
}

// The start of a round fixes its reporting day. Attribute the entire round
// to its last assigned seat and count unassigned rounds only in the total.
// Both levels are computed from one snapshot. No transcript or customer
// identity participates in the aggregate.
const deskStatsQuery = `WITH totals AS (
 SELECT r.seat,count(*) FILTER(WHERE handoff IN ('limit')) AS limits,
 count(*) FILTER(WHERE handoff IN ('knowledge_miss')) AS misses,
 count(*) FILTER(WHERE handoff IN ('model','timeout','unavailable','business_error')) AS failures,
 count(*) FILTER(WHERE handoff IN ('takeover')) AS takeovers,
 count(*) FILTER(WHERE handoff IN ('requested')) AS requested,
 count(*) AS total,count(*) FILTER(WHERE ended>0) AS closed,
 count(*) FILTER(WHERE first_human>0) AS human,count(*) FILTER(WHERE first_ai>0) AS ai,
 count(*) FILTER(WHERE handoff NOT IN ('','linked')) AS transfer,
 count(*) FILTER(WHERE first_ai>0 AND handoff NOT IN ('','linked')) AS ai_transfer,
 count(*) FILTER(WHERE first_human>0 AND first_human>=started) AS replies,
 coalesce(round(avg(first_human-started) FILTER(WHERE first_human>0 AND first_human>=started),1),0)::float8 AS seconds,
 count(*) FILTER(WHERE rating>0) AS rated,
 coalesce(round(avg(nullif(rating,0)),2),0)::float8 AS stars,
 count(*) FILTER(WHERE rating>=4) AS satisfied,
 count(*) FILTER(WHERE ended>0 AND first_ai>0 AND handoff<>'linked') AS ai_closed,
 count(*) FILTER(WHERE ended>0 AND first_ai>0 AND first_human=0 AND handoff='') AS ai_only,
 coalesce(percentile_disc(0.9) WITHIN GROUP (ORDER BY first_human-started) FILTER(WHERE first_human>0 AND first_human>=started),0) AS p90
 FROM support_rounds r WHERE started BETWEEN $1 AND $2
 GROUP BY GROUPING SETS ((),(r.seat))
 HAVING grouping(r.seat)=1 OR r.seat<>''
)
SELECT coalesce(t.seat,''),coalesce(s.name,''),t.requested,t.takeovers,t.failures,t.misses,t.limits,t.total,t.closed,t.human,t.ai,t.transfer,t.ai_transfer,
 t.replies,t.seconds,t.rated,t.stars,t.satisfied,t.ai_closed,t.ai_only,t.p90
 FROM totals t LEFT JOIN staff s ON s.id=t.seat ORDER BY t.total DESC,s.name,t.seat`

func (s *Server) deskStats(q *request) (any, error) {
	if !q.staff.HasRole("manager") {
		return nil, forbidden
	}
	raw := q.r.PathValue("days")
	if raw != "1" && raw != "7" && raw != "30" {
		return nil, bad
	}
	days, _ := strconv.Atoi(raw)
	now := time.Now().In(time.FixedZone("UTC+8", 8*60*60))
	start := time.Date(now.Year(), now.Month(), now.Day()+1-days, 0, 0, 0, 0, now.Location()).Unix()
	rows, err := s.DB.Query(q, deskStatsQuery, start, now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var summary deskMetrics
	seats := []deskMetrics{}
	for rows.Next() {
		var m deskMetrics
		if err := rows.Scan(&m.ID, &m.Name, &m.Requested, &m.Takeovers, &m.Failures, &m.Misses, &m.Limits, &m.Total, &m.Closed, &m.Human, &m.AI, &m.Handoff, &m.AIHandoff, &m.FirstReplies, &m.FirstResponseSeconds, &m.Rated, &m.AverageRating, &m.Satisfied, &m.AIClosed, &m.AIOnly, &m.P90); err != nil {
			return nil, err
		}
		m.Open = m.Total - m.Closed
		if m.ID == "" {
			summary = m
		} else {
			seats = append(seats, m)
		}
	}
	return map[string]any{"days": days, "start": start, "end": now.Unix(), "summary": summary, "seats": seats}, rows.Err()
}
