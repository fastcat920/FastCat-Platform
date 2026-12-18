package control

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/maintenance"
	"github.com/jackc/pgx/v5"
)

//go:embed machines.sql
var machineSchema string

func (s *Server) machineRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/machines", s.wrap(s.machines, "admin"))
	m.HandleFunc("POST /v1/admin/machines/invite", s.wrap(s.machineInvite, "admin"))
	m.HandleFunc("GET /v1/admin/machines/{id}/onboarding", s.wrap(s.onboarding, "admin"))
	m.HandleFunc("POST /v1/admin/machines/{id}/change", s.wrap(s.machineChange, "admin"))
	m.HandleFunc("POST /v1/admin/machines/{id}/archive", s.wrap(s.machineArchive, "admin"))
	m.HandleFunc("POST /v1/agent/heartbeat", s.wrap(s.heartbeat, "agent"))
	m.HandleFunc("POST /v1/agent/service-identity", s.wrap(s.machineClaim, "agent"))
}

func normalizeMachine(v *api.MachineInput) bool {
	v.Name = strings.TrimSpace(v.Name)
	v.Address = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(v.Address)), ".")
	v.Region = strings.TrimSpace(v.Region)
	v.Note = strings.TrimSpace(v.Note)
	if v.Name == "" || len(v.Name) > 160 || len(v.Region) > 80 || len(v.Note) > 512 || !hostID.MatchString(v.ID) || len(v.Address) > 253 {
		return false
	}
	if ip, e := netip.ParseAddr(v.Address); e == nil {
		ip = ip.Unmap()
		v.Address = ip.String()
		return publicRouteIP(ip)
	}
	if !strings.Contains(v.Address, ".") || strings.Trim(v.Address, "0123456789.") == "" {
		return false
	}
	for _, p := range strings.Split(v.Address, ".") {
		if p == "" || len(p) > 63 || p[0] == '-' || p[len(p)-1] == '-' || strings.IndexFunc(p, func(c rune) bool { return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') }) >= 0 {
			return false
		}
	}
	return true
}

func (s *Server) machineInvite(q *request) (any, error) {
	var v api.MachineInput
	if s.CA == nil || q.decode(&v) != nil {
		return nil, bad
	}
	if v.ID == "" {
		v.ID = "h-" + id()[:12]
	}
	if !normalizeMachine(&v) {
		return nil, bad
	}
	now := time.Now().Unix()
	ticket := api.MachineTicket{ID: v.ID, Invitation: api.Invitation{Token: id(), Expires: now + 600}}
	// Reissue only for the same pending server. A used ticket cannot be resurrected.
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if err := lockPlan(q, tx); err != nil {
			return err
		}
		tag, e := tx.Exec(q, `INSERT INTO host_enrollments AS h(id,scope,digest,expires,quick)
 SELECT $1,'host',$2,$3,$4 WHERE NOT EXISTS(SELECT 1 FROM agents WHERE id=$1)
 AND NOT EXISTS(SELECT 1 FROM machines WHERE address=$5 AND archived_at IS NULL)
 AND NOT EXISTS(SELECT 1 FROM host_enrollments WHERE scope='host' AND id<>$1 AND quick->>'address'=$5 AND expires>$6)
 ON CONFLICT(id) DO UPDATE SET digest=excluded.digest,expires=excluded.expires,quick=excluded.quick,scope='host'
 WHERE h.expires<=$6 OR (h.scope='host' AND h.quick->>'address'=$5)`, v.ID, api.Hash([]byte(ticket.Token)), ticket.Expires, v, v.Address, now)
		if e == nil && tag.RowsAffected() != 1 {
			return conflict
		}
		return e
	})
	return ticket, e
}

func enrollMachine(q *request, tx pgx.Tx, agent string, raw []byte) error {
	var v api.MachineInput
	if json.Unmarshal(raw, &v) != nil || v.ID != agent || !normalizeMachine(&v) {
		return bad
	}
	_, e := tx.Exec(q, "INSERT INTO machines(id,name,address,region,note) VALUES($1,$2,$3,$4,$5)", v.ID, v.Name, v.Address, v.Region, v.Note)
	return e
}

// Polling an install must not fetch every server or send an enrollment ticket.
func (s *Server) onboarding(q *request) (any, error) {
	host := q.r.PathValue("id")
	if !hostID.MatchString(host) {
		return nil, bad
	}
	var r api.MachineOnboarding
	e := s.DB.QueryRow(q, `SELECT CASE WHEN NOT enabled THEN 'disabled'
 WHEN seen IS NULL THEN 'registered'
 WHEN seen>=now()-interval '30 seconds' THEN 'online' ELSE 'offline' END, 0::bigint FROM machines WHERE id=$1 AND archived_at IS NULL
 UNION ALL SELECT 'pending',expires FROM host_enrollments
 WHERE id=$1 AND scope='host' AND expires>$2`, host, time.Now().Unix()).Scan(&r.State, &r.Expires)
	if errors.Is(e, pgx.ErrNoRows) {
		return api.MachineOnboarding{State: "inactive"}, nil
	}
	return r, e
}

func (s *Server) machineChange(q *request) (any, error) {
	var v api.MachineChange
	if q.decode(&v) != nil || v.ID != q.r.PathValue("id") || v.Version < 1 || !normalizeMachine(&v.MachineInput) {
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		// An address used in generated peer configurations is immutable until drained.
		tag, e := tx.Exec(q, `UPDATE machines SET name=$2,address=$3,region=$4,note=$5,enabled=$6,version=version+1
 WHERE id=$1 AND version=$7 AND archived_at IS NULL
 AND NOT EXISTS(SELECT 1 FROM host_enrollments WHERE scope='host' AND quick->>'address'=$3 AND expires>extract(epoch from now()))
 AND NOT EXISTS(SELECT 1 FROM maintenance_tasks WHERE host_id=$1 AND state IN ('queued','running')) AND (address=$3 OR NOT EXISTS(SELECT 1 FROM machine_services WHERE host_id=$1 AND enabled))`, v.ID, v.Name, v.Address, v.Region, v.Note, v.Enabled, v.Version)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return conflict
		}
		if !v.Enabled {
			return disableMachine(q, tx, v.ID)
		}
		return e
	})
	return api.Result{OK: err == nil}, err
}

func (s *Server) machines(q *request) (any, error) {
	rows, e := s.DB.Query(q, `SELECT id,name,address,region,note,enabled,version,coalesce(extract(epoch from seen)::bigint,0),coalesce(seen>=now()-interval '30 seconds',false),info,0 FROM machines WHERE archived_at IS NULL
 UNION ALL SELECT id,quick->>'name',quick->>'address',quick->>'region',quick->>'note',false,0,0,false,'{}',expires FROM host_enrollments WHERE scope='host' AND expires>$1 ORDER BY 2,1`, time.Now().Unix())
	if e != nil {
		return nil, e
	}
	items, e := pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.Machine, error) {
		a := api.Machine{Services: []api.MachineService{}}
		err := r.Scan(&a.ID, &a.Name, &a.Address, &a.Region, &a.Note, &a.Enabled, &a.Version, &a.Seen, &a.Online, &a.Info, &a.PendingUntil)
		return a, err
	})
	if e != nil {
		return nil, e
	}
	index := map[string]int{}
	for i, m := range items {
		index[m.ID] = i
	}
	rows, e = s.DB.Query(q, `SELECT coalesce(ms.host_id,''),a.id,a.scope,coalesce(ms.port,0),coalesce(ms.transport,''),a.enabled AND coalesce(ms.enabled,true),
 coalesce(s.healthy AND s.applied=s.desired AND s.seen>=now()-interval '30 seconds',false),
 coalesce(s.reason,'pending'),coalesce(s.desired,0),coalesce(s.applied,0),s.runtime,
 ARRAY(SELECT l.name FROM line_assignments h JOIN lines l ON h.line_id=l.id WHERE h.agent_id=a.id ORDER BY l.name,l.id),
 coalesce(r.spec->>'listen',''),coalesce(extract(epoch from s.seen)::bigint,0),
 coalesce((SELECT l.address FROM line_assignments h JOIN lines l ON l.id=h.line_id WHERE h.agent_id=a.id AND (h.pos=0 OR h.pos IS NULL) ORDER BY h.pos,l.id LIMIT 1),'')
 FROM agents a LEFT JOIN machine_services ms ON ms.agent_id=a.id LEFT JOIN agent_status s ON a.id=s.agent_id
 LEFT JOIN revisions r ON r.agent_id=a.id AND r.rev=s.desired WHERE a.scope<>'host' AND a.retired_at IS NULL AND coalesce(ms.enabled,true) ORDER BY a.id`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var m api.MachineService
		var host, listen, endpoint string
		var seen int64
		if e = rows.Scan(&host, &m.ID, &m.Role, &m.Port, &m.Transport, &m.Enabled, &m.Healthy, &m.Reason, &m.Desired, &m.Applied, &m.Stats, &m.Lines, &listen, &seen, &endpoint); e != nil {
			return nil, e
		}
		m.Seen = seen
		if !m.Healthy && seen > 0 && seen < time.Now().Unix()-30 {
			m.Reason = "offline"
		}
		if host == "" {
			address, _, _ := net.SplitHostPort(endpoint)
			_, port, _ := net.SplitHostPort(listen)
			m.Port, _ = strconv.Atoi(port)
			m.Transport = transport(m.Role)
			items = append(items, api.Machine{MachineInput: api.MachineInput{ID: m.ID, Name: m.ID, Address: address}, Legacy: true, Enabled: m.Enabled, Seen: seen, Online: seen >= time.Now().Unix()-30, Services: []api.MachineService{m}})
		} else if i, ok := index[host]; ok {
			items[i].Services = append(items[i].Services, m)
		}
	}
	return items, rows.Err()
}
func transport(role string) string {
	if role == "tunnel" || role == "outlet" {
		return "tcp"
	}
	return "udp"
}

func (s *Server) heartbeat(q *request) (any, error) {
	var info api.MachineInfo
	if q.decode(&info) != nil || info.Receipt != nil && !maintenance.ValidReceipt(*info.Receipt) || len(info.OS) > 64 || len(info.Arch) > 32 || len(info.Build) > 64 || len(info.Ports) > 2048 || info.CPU < 0 || info.CPU > 100 || info.RAM < 0 || info.RAM > 100 || info.Disk < 0 || info.Disk > 100 || info.Rx < 0 || info.Tx < 0 || info.Connections < 0 {
		return nil, bad
	}
	for _, p := range info.Ports {
		proto, num, _ := strings.Cut(p, "/")
		n, e := strconv.Atoi(num)
		if e != nil || n < 1 || n > 65535 || strconv.Itoa(n) != num || proto != "udp" && proto != "tcp" {
			return nil, bad
		}
	}
	out := api.MachineLease{Services: []api.ServiceSlot{}}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := tx.QueryRow(q, "UPDATE machines SET seen=now(),info=$2 WHERE id=$1 AND archived_at IS NULL RETURNING enabled", q.agent, info).Scan(&out.Enabled); e != nil || !out.Enabled {
			return e
		}
		if err := recordMachine(q, tx, info); err != nil {
			return err
		}
		rows, e := tx.Query(q, `SELECT a.id,a.scope,m.port,m.transport FROM machine_services m JOIN agents a ON a.id=m.agent_id WHERE m.host_id=$1 AND m.enabled AND a.enabled ORDER BY a.id`, q.agent)
		if e != nil {
			return e
		}
		out.Services, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.ServiceSlot])
		if e != nil {
			return e
		}
		return s.issueTask(q, tx, info, &out)
	})
	return out, err
}

// Issue a separate identity per service. Never deliver a private key to the panel.
// Retries derive the same credential and cannot invalidate another service.
func (s *Server) machineClaim(q *request) (any, error) {
	var v api.ServiceClaim
	if s.CA == nil || q.decode(&v) != nil || !hostID.MatchString(v.ID) || len(v.CSR) > 2048 {
		return nil, bad
	}
	result := api.Identity{ID: v.ID, Root: s.CA.Root.Raw, GrantKey: s.Key.Public().(ed25519.PublicKey)}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		e := tx.QueryRow(q, `SELECT a.scope FROM machines h JOIN machine_services m ON m.host_id=h.id JOIN agents a ON a.id=m.agent_id
 WHERE h.id=$1 AND h.enabled AND m.enabled AND a.enabled AND a.id=$2 FOR SHARE OF h,m`, q.agent, v.ID).Scan(&result.Role)
		if errors.Is(e, pgx.ErrNoRows) {
			return forbidden
		}
		if e != nil {
			return e
		}
		if result.Leaf, e = s.CA.Issue(v.ID, result.Role, v.CSR); e != nil {
			return bad
		}
		mac := hmac.New(sha256.New, []byte(strings.TrimPrefix(q.r.Header.Get("Authorization"), "Bearer ")))
		mac.Write([]byte("fcp-service-v1:" + v.ID))
		result.Secret = hex.EncodeToString(mac.Sum(nil))
		_, e = tx.Exec(q, "UPDATE agents SET secret_hash=$1 WHERE id=$2", api.Hash([]byte(result.Secret)), v.ID)
		return e
	})
	return result, err
}

// Retire only a drained, disabled host. Keep its ID for historical usage,
// events and maintenance records. A replacement must enroll with a fresh ID.
func (s *Server) machineArchive(q *request) (any, error) {
	var v api.MachineArchive
	host := q.r.PathValue("id")
	if q.decode(&v) != nil || !hostID.MatchString(host) || v.Version < 1 || v.Address == "" {
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		var revision int64
		var address string
		var enabled, archived bool
		e := tx.QueryRow(q, "SELECT version,address,enabled,archived_at IS NOT NULL FROM machines WHERE id=$1 FOR UPDATE", host).Scan(&revision, &address, &enabled, &archived)
		if e != nil {
			return e
		}
		if enabled || address != v.Address {
			return conflict
		}
		if archived && revision == v.Version+1 {
			return nil
		}
		if archived || revision != v.Version {
			return conflict
		}
		var blocker string
		e = tx.QueryRow(q, `SELECT CASE
 WHEN EXISTS(SELECT 1 FROM machine_services WHERE host_id=$1 AND enabled)
  OR EXISTS(SELECT 1 FROM maintenance_tasks WHERE host_id=$1 AND state IN ('running','queued')) THEN 'machine_in_use'
 WHEN EXISTS(SELECT 1 FROM front_pools WHERE members @> jsonb_build_array(jsonb_build_object('machine',$1::text))) THEN 'machine_in_pool'
 WHEN EXISTS(SELECT 1 FROM egress_policies WHERE fallback='exit:'||$1 OR rules @> jsonb_build_array(jsonb_build_object('action','exit:'||$1))) THEN 'machine_in_policy'
 WHEN EXISTS(SELECT 1 FROM resource_jobs WHERE agent_id=$1 AND state='active') THEN 'machine_in_cloud'
 ELSE '' END`, host).Scan(&blocker)
		if e != nil {
			return e
		}
		if blocker != "" {
			return api.Error{Code: blocker}
		}
		// A stopped exit may flush outstanding usage until the operator retires
		// the whole machine. Revoke all of its service keys at this boundary.
		if _, e = tx.Exec(q, `UPDATE agents SET enabled=false,secret_hash=''
 WHERE (id=$1 AND scope='host') OR id IN (SELECT agent_id FROM machine_services WHERE host_id=$1)`, host); e != nil {
			return e
		}
		_, e = tx.Exec(q, "UPDATE machines SET archived_at=now(),version=version+1 WHERE id=$1", host)
		return e
	})
	return api.Result{OK: err == nil}, err
}
