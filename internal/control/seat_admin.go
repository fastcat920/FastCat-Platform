package control

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

func (s *Server) seatAdminRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /v1/admin/seats/candidates", s.wrap(s.seatCandidates, "admin"))
	m.HandleFunc("POST /v1/admin/seats/settings", s.wrap(s.seatSettings, "admin"))
}

func (s *Server) seatCandidates(q *request) (any, error) {
	if q.staff.Role != "manager" {
		return nil, forbidden
	}
	var filter struct {
		Q string `json:"q"`
	}
	if q.decode(&filter) != nil || len(filter.Q) > 255 || strings.ContainsRune(filter.Q, 0) {
		return nil, bad
	}
	rows, err := projection(q, s.DB, `SELECT a.id,a.email,a.member_no,a.management_revision revision
 FROM accounts a WHERE a.closed_at=0 AND NOT a.suspended
 AND ($1::text='' OR a.member_no::text=$1 OR strpos(lower(a.email),lower($1))>0)
 AND NOT EXISTS(SELECT FROM staff WHERE account_id=a.id OR email=a.email)
 ORDER BY (a.member_no::text=$1 OR lower(a.email)=lower($1)) DESC, a.member_no DESC LIMIT 20`, strings.TrimSpace(filter.Q))
	return map[string]any{"items": rows}, err
}

var defaultSeatCapabilities = []string{"profile", "orders", "ai", "diagnose", "transfer"}

type seatWrite struct {
	dutyConfig
	ID           string   `json:"id"`
	Account      string   `json:"account"`
	Name         string   `json:"name"`
	Enabled      *bool    `json:"enabled"`
	Supervisor   bool     `json:"supervisor"`
	Capabilities []string `json:"capabilities"`
}

func (v dutyConfig) valid() bool {
	return slices.Contains([]string{"auto", "on", "busy", "off", "schedule"}, v.Mode) &&
		v.Capacity >= 1 && v.Capacity <= 50 && v.Start >= 0 && v.Start < 1440 && v.End >= 0 && v.End < 1440 &&
		(v.Mode != "schedule" || v.Start != v.End) && v.Revision >= 0
}

// Existing staff are edited by duty revision. A new seat is selected by
// member revision and cannot absorb another staff identity, even if disabled.
func (s *Server) seatSettings(q *request) (any, error) {
	if q.staff.Role != "manager" {
		return nil, forbidden
	}
	var v seatWrite
	if q.decode(&v) != nil || !v.valid() || v.Enabled == nil || (v.ID == "") == (v.Account == "") ||
		!shortName.MatchString(v.ID+v.Account) || (v.Account != "" && v.Revision == 0) {
		return nil, bad
	}
	if s.BootstrapManagerOnly {
		if v.Account != "" {
			return nil, forbidden
		}
		v.Supervisor = false
		v.Capabilities = defaultSeatCapabilities
	}
	for i, capability := range v.Capabilities {
		if !slices.Contains(defaultSeatCapabilities, capability) || slices.Contains(v.Capabilities[:i], capability) {
			return nil, bad
		}
	}
	v.Name = strings.TrimSpace(v.Name)
	if len(v.Name) == 0 || len(v.Name) > 90 || strings.IndexFunc(v.Name, unicode.IsControl) >= 0 {
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		// Serialize identity changes with memberRights and staff role updates.
		if _, e := tx.Exec(q, "SELECT pg_advisory_xact_lock(62381118)"); e != nil {
			return e
		}
		if q.staff.ID != "bootstrap" {
			var ok bool
			if e := tx.QueryRow(q, `SELECT EXISTS(SELECT FROM staff s JOIN accounts a ON a.id=s.account_id
 WHERE s.id=$1 AND s.enabled AND s.role='manager' AND a.closed_at=0 AND NOT a.suspended)`, q.staff.ID).Scan(&ok); e != nil {
				return e
			}
			if !ok {
				return forbidden
			}
		}
		if v.Account != "" {
			// Copy the existing password hash in SQL, never through the API.
			v.ID = id()
			tag, e := tx.Exec(q, `INSERT INTO staff(id,email,name,secret,account_id,role,employee,seat_only)
 SELECT $1,email,$2,secret,id,'support',true,true FROM accounts
 WHERE id=$3 AND management_revision=$4 AND closed_at=0 AND NOT suspended FOR UPDATE
 ON CONFLICT DO NOTHING`, v.ID, v.Name, v.Account, v.Revision)
			if e != nil {
				return e
			}
			if tag.RowsAffected() != 1 {
				return conflict
			}
			v.Revision = 0
		}
		var uid string
		var primaryManager, employee, only bool
		if e := tx.QueryRow(q, `SELECT s.account_id,s.role='manager',s.employee,(s.seat_only AND s.role<>'manager')
 FROM staff s JOIN accounts a ON a.id=s.account_id
 WHERE s.id=$1 AND s.enabled AND a.closed_at=0 AND NOT a.suspended
 AND (s.role IN ('manager','support') OR s.employee) FOR UPDATE OF a,s`, v.ID).Scan(&uid, &primaryManager, &employee, &only); e != nil {
			return e
		}
		joining := !s.BootstrapManagerOnly && primaryManager && !employee
		if joining && (q.staff.ID != v.ID || !*v.Enabled) {
			return forbidden
		}
		if _, e := tx.Exec(q, "INSERT INTO notification_duty(staff_id) VALUES($1) ON CONFLICT DO NOTHING", v.ID); e != nil {
			return e
		}
		var enabled, supervisor, automatic bool
		var maximum, capacity int
		var previous []string
		var mode string
		e := tx.QueryRow(q, `SELECT seat_enabled,supervisor,auto_assign,max_capacity,capacity,mode,capabilities FROM notification_duty
 WHERE staff_id=$1 AND revision=$2 FOR UPDATE`, v.ID, v.Revision).Scan(&enabled, &supervisor, &automatic, &maximum, &capacity, &mode, &previous)
		if e == pgx.ErrNoRows {
			return conflict
		}
		if e != nil {
			return e
		}
		// Omitted means retain the saved policy. [] deliberately revokes all capabilities.
		if v.Capabilities == nil {
			v.Capabilities = previous
		}
		if !*v.Enabled {
			// An expired guest or suspended member no longer appears in the
			// queue. Release just the live assignment, retaining the transcript
			// and round attribution. A visible chat rolls back the whole edit.
			if _, e = tx.Exec(q, `UPDATE support_threads t SET assigned=NULL
 WHERE t.assigned=$2 AND NOT t.closed AND NOT (`+reachableDeskThread+`)`, time.Now().Unix(), v.ID); e != nil {
				return e
			}
			var busy bool
			if e = tx.QueryRow(q, "SELECT EXISTS(SELECT FROM support_threads WHERE assigned=$1 AND NOT closed)", v.ID).Scan(&busy); e != nil {
				return e
			}
			if busy {
				return api.Error{Code: "seat_busy"}
			}
			if only {
				if _, e = tx.Exec(q, "DELETE FROM staff_sessions WHERE staff_id=$1", v.ID); e != nil {
					return e
				}
			}
		}
		// Removing the capability ends the customer's grant permanently,
		// including any one-shot refresh still awaiting acknowledgement.
		if !*v.Enabled || !slices.Contains(v.Capabilities, "diagnose") {
			if _, e = tx.Exec(q, "DELETE FROM support_permissions WHERE staff_id=$1", v.ID); e != nil {
				return e
			}
		}
		// A name or shift edit must not raise a lower personal limit.
		if joining || v.Account != "" || v.Capacity != maximum {
			capacity = v.Capacity
		}
		if _, e = tx.Exec(q, `UPDATE notification_duty SET mode=$2,start_min=$3,end_min=$4,auto_assign=$5,capacity=$9,
 max_capacity=$6,seat_enabled=$7,supervisor=$8,capabilities=$10,revision=revision+1 WHERE staff_id=$1`, v.ID, v.Mode, v.Start, v.End, v.AutoAssign, v.Capacity, *v.Enabled, v.Supervisor, capacity, v.Capabilities); e != nil {
			return e
		}
		if v.Account == "" {
			if _, e = tx.Exec(q, "UPDATE staff SET name=$2,employee=employee OR $3,revision=revision+1 WHERE id=$1", v.ID, v.Name, joining); e != nil {
				return e
			}
		}
		if joining || v.Account != "" {
			if _, e = tx.Exec(q, "UPDATE accounts SET management_revision=management_revision+1 WHERE id=$1", uid); e != nil {
				return e
			}
		}
		return auditChanges(q, tx, v.ID, "坐席设置", switchChange("专职客服", only && v.Account == "", only),
			switchChange("管理员参与接待", primaryManager && employee, primaryManager),
			switchChange("接待许可", enabled && v.Account == "" && !joining, *v.Enabled),
			switchChange("客服主管", supervisor, v.Supervisor), switchChange("自动分配", automatic, v.AutoAssign),
			auditChange{"接待权限", strings.Join(previous, ","), strings.Join(v.Capabilities, ",")},
			auditChange{"值班模式", mode, v.Mode}, auditChange{"接待上限", strconv.Itoa(maximum), strconv.Itoa(v.Capacity)})
	})
	return api.Result{OK: true}, err
}
