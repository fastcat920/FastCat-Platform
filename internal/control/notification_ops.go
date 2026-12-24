package control

import (
	"context"
	_ "embed"
	"fastcat.local/platform/internal/clouddesk"
	"github.com/jackc/pgx/v5"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

//go:embed notifications_ops.sql
var opsNotificationSchema string

type cloudWatch struct {
	Account int64  `json:"account"`
	Region  string `json:"region"`
	Project string `json:"project"`
	GTM     bool   `json:"gtm"`
}
type monitorOptions struct {
	Offline   int64        `json:"offline"`
	Path      int64        `json:"path"`
	Duration  int64        `json:"duration"`
	CPU       int          `json:"cpu"`
	RAM       int          `json:"ram"`
	Disk      int          `json:"disk"`
	Rate      int          `json:"rate"`
	CloudDays int64        `json:"cloudDays"`
	CertDays  int64        `json:"certDays"`
	Watches   []cloudWatch `json:"watches"`
}
type monitorSettings struct {
	Revision int64          `json:"revision"`
	Config   monitorOptions `json:"config"`
}

func (s *Server) monitorConfig(ctx context.Context) (m monitorSettings, err error) {
	m.Config = monitorOptions{Offline: 90, Path: 60, Duration: 5, CPU: 90, RAM: 90, Disk: 90, CloudDays: 7, CertDays: 14, Watches: []cloudWatch{}}
	// A freshly installed database has revision zero.
	var saved monitorOptions
	err = s.DB.QueryRow(ctx, "SELECT revision,config FROM notification_ops WHERE singleton").Scan(&m.Revision, &saved)
	if err == nil && m.Revision > 0 {
		m.Config = saved
	}
	return
}
func (s *Server) monitorSettings(q *request) (any, error) {
	v, err := s.monitorConfig(q)
	if err != nil {
		return nil, err
	}
	accounts, _, err := clouddesk.Monitors(q, s.DB, s.Key.Seed())
	if err != nil {
		return nil, err
	}
	incidents, err := projection(q, s.DB, `SELECT id,kind,name,opened,raised,recovering,observed FROM notification_incidents
 WHERE closed=0 AND raised>0 ORDER BY raised DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	return map[string]any{"settings": v, "accounts": accounts, "active": incidents}, nil
}

var monitorRegion = regexp.MustCompile(`^[a-z0-9-]{1,50}$`)
var monitorProject = regexp.MustCompile(`^[a-zA-Z0-9_-]{0,100}$`)

func (s *Server) changeMonitors(q *request) (any, error) {
	var v monitorSettings
	if q.decode(&v) != nil {
		return nil, bad
	}
	c := v.Config
	if c.Offline < 30 || c.Offline > 3600 || c.Path < 10 || c.Path > 3600 || c.Duration < 1 || c.Duration > 60 ||
		c.CPU < 1 || c.CPU > 100 || c.RAM < 1 || c.RAM > 100 || c.Disk < 1 || c.Disk > 100 || c.Rate < 0 || c.Rate > 1000000 ||
		c.CloudDays < 1 || c.CloudDays > 90 || c.CertDays < 1 || c.CertDays > 90 || len(c.Watches) > 32 || !uniqueValues(c.Watches) {
		return nil, bad
	}
	accounts, _, err := clouddesk.Monitors(q, s.DB, s.Key.Seed())
	if err != nil {
		return nil, err
	}
	for _, w := range c.Watches {
		if !slices.ContainsFunc(accounts, func(a clouddesk.MonitorAccount) bool {
			if a.ID != w.Account || !a.Enabled {
				return false
			}
			if w.GTM {
				return a.Provider == "aliyun" && w.Region == "" && w.Project == ""
			}
			return slices.Contains([]string{"aliyun", "ucloud", "tencent"}, a.Provider) && monitorRegion.MatchString(w.Region) && monitorProject.MatchString(w.Project) && (w.Project == "" || a.Provider == "ucloud")
		}) {
			return nil, bad
		}
	}
	if c.Watches == nil {
		c.Watches = []cloudWatch{}
	}
	tag, err := s.DB.Exec(q, "UPDATE notification_ops SET config=$1,revision=revision+1 WHERE singleton AND revision=$2", c, v.Revision)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, conflict
	}
	return true, nil
}

type incidentSignal struct {
	Kind, Key, Name, Resource string
	Bad                       bool
	Since, Hold               int64
	Data                      map[string]string
	Unknown                   bool
}

func signal(kind, key, label, resource string, problem bool) incidentSignal {
	return incidentSignal{Kind: "ops." + kind, Key: key, Name: label, Resource: resource, Bad: problem, Data: map[string]string{}}
}
func (s *Server) observeIncidents(ctx context.Context, source string, signals []incidentSignal, now, revision int64) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		// Discard a slow remote read after editing/removing a watch. Multiple
		// replicas never emit two messages for the same incident.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "monitor/"+source); err != nil {
			return err
		}
		var current int64
		if err := tx.QueryRow(ctx, "SELECT revision FROM notification_ops WHERE singleton FOR SHARE").Scan(&current); err != nil || revision != current {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT id,kind,subject,opened,raised,recovering,observed FROM notification_incidents WHERE source=$1 AND closed=0 FOR UPDATE", source)
		if err != nil {
			return err
		}
		type previous struct {
			ID                                   int64
			Kind, Key                            string
			Opened, Raised, Recovering, Observed int64
		}
		pending, err := pgx.CollectRows(rows, pgx.RowToStructByPos[previous])
		if err != nil {
			return err
		}
		left := map[[2]string]previous{}
		for _, p := range pending {
			left[[2]string{p.Kind, p.Key}] = p
		}
		seen := map[[2]string]bool{}
		for _, item := range signals {
			key := [2]string{item.Kind, item.Key}
			if seen[key] {
				continue
			}
			seen[key] = true
			p, known := left[key]
			delete(left, key)
			if item.Unknown || now < p.Observed || !known && !item.Bad {
				continue
			}
			if !known {
				p.Opened = now
				if item.Since > 0 && item.Since < now {
					p.Opened = item.Since
				}
				err = tx.QueryRow(ctx, `INSERT INTO notification_incidents(source,kind,subject,name,resource,opened,observed)
     VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`, source, item.Kind, item.Key, item.Name, item.Resource, p.Opened, now).Scan(&p.ID)
				if err != nil {
					return err
				}
			}
			emit := ""
			closed := int64(0)
			if item.Bad {
				p.Recovering = 0
				if p.Raised == 0 && now >= p.Opened+item.Hold {
					emit = item.Kind
					p.Raised = now
				}
			} else if p.Raised == 0 {
				closed = now
			} else if p.Recovering == 0 {
				p.Recovering = now
			} else if now-p.Recovering >= 20 {
				closed = now
				emit = "ops.recovered"
			}
			_, err = tx.Exec(ctx, `UPDATE notification_incidents SET observed=$2,raised=$3,recovering=$4,closed=$5,recovered=$6,name=$7 WHERE id=$1`, p.ID, now, p.Raised, p.Recovering, closed, emit == "ops.recovered", item.Name)
			if err != nil {
				return err
			}
			if emit != "" {
				id := strconv.FormatInt(p.ID, 10)
				fields := item.Data
				fields["incident"] = id
				fields["resource"] = item.Resource
				fields["resource_name"] = item.Name
				_, err = tx.Exec(ctx, "SELECT notify_enqueue($1,$2,'',$3,$4)", emit, "issue/"+id, fields, now)
				if err != nil {
					return err
				}
			}
		}
		// An absent, unregistered or disabled resource is never a positive
		// sample. Retire silently rather than claiming it recovered.
		for _, old := range left {
			if _, err := tx.Exec(ctx, "UPDATE notification_incidents SET closed=$2 WHERE id=$1 AND observed<=$2", old.ID, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func freshIncident(ctx context.Context, db channelReader, kind, uid string, data map[string]string) (bool, error) {
	id := data["incident"]
	if id == "" {
		return true, nil
	}
	if strings.HasPrefix(uid, "group:") && uid == "group:"+data["legacy_channel"] && kind == "ops.certificate" {
		return false, nil
	}
	var active bool
	err := db.QueryRow(ctx, `SELECT EXISTS(SELECT FROM notification_incidents n WHERE n.id=$1::text::bigint AND
 CASE WHEN $2::text='ops.recovered' THEN n.recovered AND
 NOT EXISTS(SELECT FROM notification_incidents i WHERE i.source=n.source AND i.kind=n.kind AND i.subject=n.subject AND i.id>n.id AND i.closed=0)
 AND EXISTS(SELECT FROM notification_events e JOIN notification_messages m ON m.event_id=e.id
 JOIN notification_deliveries d ON d.message_id=m.id WHERE e.kind=n.kind AND e.ref='issue/'||n.id AND m.recipient=$3 AND d.state='accepted')
 ELSE n.closed=0 AND n.kind=$2 END)`, id, kind, uid).Scan(&active)
	return active, err
}

func (s *Server) scanOpsNotices(ctx context.Context, now int64) error {
	settings, err := s.monitorConfig(ctx)
	if err != nil {
		return err
	}
	c := settings.Config
	result := []incidentSignal{}
	// Monitoring reads the same enabled hosts and grantable lines as the
	// subscription API. Exclude staging, standby, archived and unpaired hosts.
	rows, err := s.DB.Query(ctx, `SELECT m.id,m.name,floor(extract(epoch FROM m.seen))::bigint,
 coalesce(x.samples,0),coalesce(x.cpu,0),coalesce(x.ram,0),coalesce(x.disk,0),coalesce(x.speed,0)
 FROM machines m JOIN agents a ON a.id=m.id
 LEFT JOIN LATERAL (SELECT count(*) samples,min(cpu) cpu,min(ram) ram,min(disk) disk,
 floor(min(greatest(tx,rx))::numeric/125000)::bigint speed FROM machine_samples
 WHERE host_id=m.id AND bucket BETWEEN $1::bigint/60-$2::bigint+1 AND $1/60)x ON true
 WHERE m.enabled AND a.enabled AND m.archived_at IS NULL AND m.seen IS NOT NULL`, now, c.Duration)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, label string
		var last int64
		var samples, cpu, ram, disk, rate int
		if err = rows.Scan(&id, &label, &last, &samples, &cpu, &ram, &disk, &rate); err != nil {
			rows.Close()
			return err
		}
		down := now-last >= c.Offline
		host := signal("server", id, label, id, down)
		host.Data["server_name"] = label
		result = append(result, host)
		for _, v := range []struct {
			k, unit      string
			value, limit int
		}{{"CPU", "%", cpu, c.CPU}, {"RAM", "%", ram, c.RAM}, {"Disk", "%", disk, c.Disk}, {"Mbps", " Mbps", rate, c.Rate}} {
			if v.limit == 0 {
				continue
			}
			usage := signal("resource", id+"/"+v.k, label+" · "+v.k, id, v.value >= v.limit)
			usage.Data["server_name"] = label
			usage.Data["metric"] = v.k
			usage.Data["value"] = strconv.Itoa(v.value) + v.unit
			usage.Unknown = down || int64(samples) < c.Duration
			result = append(result, usage)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows, err = s.DB.Query(ctx, `SELECT l.id,l.name,l.agent_id,avail.id IS NOT NULL,
 coalesce((SELECT NOT ready FROM managed_health h WHERE h.job=j.id AND h.agent_id=l.agent_id AND h.scope='exit'),false),
 (SELECT count(*) FROM managed_health h WHERE h.job=j.id AND h.scope='front' AND
 (coalesce(j.plan->>'strategy','')<>'fixed' OR h.branch=0))-(SELECT count(*) FROM route_entries r WHERE r.line_id=l.id),
 coalesce(j.plan->'input'->>'gtm_domain',''),coalesce(w.reason,'')
 FROM lines l LEFT JOIN route_jobs j ON j.line_id=l.id AND j.state='active' LEFT JOIN route_path_watch w ON w.job=j.id
 LEFT JOIN available_lines avail ON avail.id=l.id WHERE l.enabled AND l.retired_at IS NULL ORDER BY l.id`)
	if err != nil {
		return err
	}
	affected := map[string]int{}
	for rows.Next() {
		var id, name, exit, domain, reason string
		var available, exitDown bool
		var missing int
		if err = rows.Scan(&id, &name, &exit, &available, &exitDown, &missing, &domain, &reason); err != nil {
			rows.Close()
			return err
		}
		part := signal("entry", id, name, id, missing > 0)
		part.Data["line_name"] = name
		part.Data["count"] = strconv.Itoa(missing)
		part.Hold = c.Path
		if available {
			result = append(result, part)
		}
		node := signal("node", "line/"+id, name, id, !available && !exitDown)
		node.Data["line_name"] = name
		node.Data["count"] = "1"
		node.Hold = c.Path
		if !exitDown {
			result = append(result, node)
		}
		// Shared landing failure affects multiple nodes. Use the stable landing
		// identity, not its first matching line, as the incident key.
		if i, ok := affected[exit]; ok {
			result[i].Data["count"] = strconv.Itoa(1 + affectedCount(result[i].Data["count"]))
			if exitDown {
				result[i].Bad = true
			}
		} else {
			node.Key = "exit/" + exit
			node.Bad = exitDown
			node.Data = map[string]string{"line_name": name, "count": "1"}
			affected[exit] = len(result)
			result = append(result, node)
		}
		if domain != "" {
			g := signal("gtm", "route/"+id, domain, id, reason == "gtm_probe")
			g.Hold = c.Path
			g.Unknown = reason != "" && reason != "gtm_probe"
			result = append(result, g)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows, err = s.DB.Query(ctx, `SELECT id,coalesce(nullif(spec->>'name',''),id),
 state='review' OR state IN ('queued','applying','checking') AND updated<$1::bigint-180
 OR state='active' AND coalesce((spec->>'expires')::bigint,0) BETWEEN 1 AND $1+$2::bigint
 FROM resource_jobs WHERE state IN ('queued','applying','checking','review','active')`, now, c.CloudDays*86400)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, name string
		var failed bool
		if err = rows.Scan(&id, &name, &failed); err != nil {
			rows.Close()
			return err
		}
		result = append(result, signal("cloud", "job/"+id, name, id, failed))
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if err = s.observeIncidents(ctx, "network", result, now, settings.Revision); err != nil {
		return err
	}
	return nil
}
func affectedCount(s string) int { n, _ := strconv.Atoi(s); return n }

func (s *Server) scanCertNotices(ctx context.Context, now int64) error {
	cfg, err := s.monitorConfig(ctx)
	if err != nil {
		return err
	}
	_, certs, err := clouddesk.Monitors(ctx, s.DB, s.Key.Seed())
	if err != nil {
		return err
	}
	samples := []incidentSignal{}
	for _, cert := range certs {
		id := strconv.FormatInt(cert.ID, 10)
		stale := cert.Checked > 0 && now-cert.Checked > 12*3600
		expiring := cert.Expires > 0 && cert.Expires <= now+cfg.Config.CertDays*86400
		x := signal("certificate", id+"/"+cert.Domain, cert.Domain, id, expiring || cert.Failed || stale)
		x.Unknown = cert.Checked == 0 && cert.Expires == 0
		if expiring && !cert.Failed && !stale && cert.Channel > 0 && cert.Expires <= now+30*86400 {
			x.Data["legacy_channel"] = strconv.FormatInt(cert.Channel, 10)
		}
		samples = append(samples, x)
	}
	return s.observeIncidents(ctx, "certificate", samples, now, cfg.Revision)
}
