package control

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"
)

func (s *Server) monitorRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/machines/{id}/samples", s.wrap(s.machineHistory, "admin"))
	m.HandleFunc("POST /v1/admin/routes/{id}/diagnose", s.wrap(s.checkRoute, "admin"))
}
func recordMachine(q *request, tx pgx.Tx, info api.MachineInfo) error {
	// At most one sample per minute per machine. Never store open ports, visited
	// websites or device/account identifiers in the telemetry history.
	tag, e := tx.Exec(q, `INSERT INTO machine_samples(host_id,bucket,cpu,ram,disk,rx,tx,tcp)
 VALUES($1,floor(extract(epoch FROM now())/60),$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, q.agent, info.CPU, info.RAM, info.Disk, info.Rx, info.Tx, info.Connections)
	if e != nil || tag.RowsAffected() == 0 {
		return e
	}
	_, e = tx.Exec(q, `DELETE FROM machine_samples WHERE host_id=$1 AND bucket<=floor(extract(epoch FROM now())/60)-120`, q.agent)
	return e
}
func (s *Server) machineHistory(q *request) (any, error) {
	rows, e := s.DB.Query(q, `SELECT bucket*60,cpu,ram,disk,rx,tx,tcp FROM machine_samples
 WHERE host_id=$1 AND bucket>floor(extract(epoch FROM now())/60)-120 ORDER BY bucket`, q.r.PathValue("id"))
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.MachineSample])
}
func probeResult(e error) string {
	if e == nil {
		return "ok"
	}
	var dns *net.DNSError
	var neterr net.Error
	var cert x509.CertificateInvalidError
	var host x509.HostnameError
	var ca x509.UnknownAuthorityError
	switch {
	case errors.As(e, &dns):
		return "dns"
	case errors.As(e, &cert) || errors.As(e, &ca) || errors.As(e, &host):
		return "certificate"
	case errors.Is(e, context.DeadlineExceeded) || errors.As(e, &neterr) && neterr.Timeout():
		return "timeout"
	case errors.Is(e, protocol.ErrNoEndpoint):
		return "address"
	default:
		return "unreachable"
	}
}

func (s *Server) entranceReports(ctx context.Context, p api.RoutePlan) []api.EntranceProbe {
	var entries []api.RouteNode
	for _, n := range p.Nodes {
		if n.Role == "front" || n.Role == "exit" && p.Input.Mode == "direct" {
			entries = append(entries, n)
		}
	}
	name := api.AgentName(nodeOf(p, "exit").ID, "exit")
	results := make([]api.EntranceProbe, len(entries))
	var wg errgroup.Group
	wg.SetLimit(4)
	for i, n := range entries {
		wg.Go(func() error {
			start := time.Now()
			err := s.probeEntrance(ctx, n, name)
			results[i] = api.EntranceProbe{ID: n.ID, State: probeResult(err), MS: max(1, time.Since(start).Milliseconds())}
			return nil
		})
	}
	_ = wg.Wait()
	return results
}
func (s *Server) checkRoute(q *request) (any, error) {
	if s.CA == nil || q.decode(&struct{}{}) != nil || !shortName.MatchString(q.r.PathValue("id")) {
		return nil, bad
	}
	if !s.throttle(q.r, "check_route", 30) {
		return nil, api.Error{Code: "retry_later"}
	}
	var p api.RoutePlan
	report := api.RouteReport{Job: q.r.PathValue("id")}
	// Accept only existing, enabled deployments. No arbitrary host or port is
	// taken from the HTTP request, and the dialer pins the resolved public IP.
	if e := s.DB.QueryRow(q, `SELECT j.plan FROM route_jobs j JOIN lines l ON l.id=j.line_id WHERE j.id=$1 AND j.state='active' AND l.enabled`, report.Job).Scan(&p); e != nil {
		return nil, e
	}
	report.Entrances = s.entranceReports(q, p)
	rows, e := s.DB.Query(q, `SELECT s.agent_id,a.scope,s.desired,s.applied,h.revision,
 COALESCE(extract(epoch FROM s.seen)::bigint,0),
 CASE WHEN NOT m.enabled OR NOT ms.enabled OR NOT a.enabled THEN 'disabled'
 WHEN m.seen IS NULL OR m.seen<now()-interval '30 seconds' THEN 'host_offline'
 WHEN s.seen IS NULL THEN 'pending' WHEN s.seen<now()-interval '30 seconds' THEN 'offline'
 WHEN NOT s.healthy THEN s.reason WHEN s.applied<>h.revision OR s.desired<>h.revision THEN 'needs_review'
 ELSE 'ok' END
 FROM machine_services ms JOIN machines m ON m.id=ms.host_id JOIN agents a ON a.id=ms.agent_id
 JOIN agent_status s ON s.agent_id=ms.agent_id
 JOIN path_hops h ON h.agent_id=ms.agent_id AND h.line_id=$2
 WHERE ms.job=$1 ORDER BY h.pos`, report.Job, p.Line)
	if e != nil {
		return nil, e
	}
	report.Hops, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.HopHealth])
	if e != nil {
		return nil, e
	}
	if len(report.Hops) != len(p.Nodes) {
		return nil, conflict
	}
	if e = s.DB.QueryRow(q, `SELECT EXISTS(SELECT 1 FROM available_lines v WHERE v.id=j.line_id) FROM route_jobs j WHERE j.id=$1 AND state='active'`, report.Job).Scan(&report.Available); e != nil {
		return nil, e
	}
	report.At = time.Now().Unix()
	return report, nil
}
