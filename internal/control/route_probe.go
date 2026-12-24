package control

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/netip"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
	"github.com/quic-go/quic-go"
)

// A receipt must come back over the separately authenticated Agent API. A
// successful echo or an Agent's self-reported success alone is insufficient.
func (s *Server) checkReceipt(q *request) (any, error) {
	var r api.ProbeReceipt
	if q.decode(&r) != nil {
		return nil, bad
	}
	p, err := api.VerifyProbe(r.Permit, s.Key.Public().(ed25519.PublicKey), q.agent, time.Now())
	u := r.Usage
	if err != nil || !shortName.MatchString(u.ID) || u.Grant != p.ID || u.Up != api.ProbeBytes || u.Down != api.ProbeBytes {
		return nil, forbidden
	}
	tag, err := s.DB.Exec(q, `WITH expired AS (DELETE FROM route_probe_receipts WHERE expires<=$7)
        INSERT INTO route_probe_receipts(id,agent_id,expires,up,down)
        SELECT $1,$2,$3,$4,$5 FROM route_slots m JOIN route_jobs j ON m.job=j.id
        JOIN agents a ON a.id=m.agent_id
        WHERE m.agent_id=$2 AND m.enabled AND a.scope='exit' AND j.line_id=$6
        AND j.state IN ('pending','active') AND coalesce(j.plan->>'landing_source','')=$8 ON CONFLICT DO NOTHING`, p.ID, p.Agent, p.Expires, u.Up, u.Down, p.Line, time.Now().Unix(), p.PolicyLine)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() != 1 {
		return nil, conflict
	}
	return api.Result{OK: true}, nil
}

type diagnosticKey struct{ key *ecdsa.PrivateKey }

func (k diagnosticKey) PublicKey() ([]byte, error) { return x509.MarshalPKIXPublicKey(k.key.Public()) }
func (k diagnosticKey) Sign(b []byte) ([]byte, error) {
	h := sha256.Sum256(b)
	return ecdsa.SignASN1(rand.Reader, k.key, h[:])
}

func elapsedMS(start time.Time) int64 { return max(1, time.Since(start).Milliseconds()) }

func (s *Server) testEntrance(ctx context.Context, entry, exit api.RouteNode, line, policyLine string, extended, internet bool) api.EntranceProbe {
	result := api.EntranceProbe{ID: entry.ID, Checks: []api.RouteCheck{
		{Kind: "authorization", State: "skipped"}, {Kind: "transfer", State: "skipped"},
		{Kind: "internet", State: "skipped"}, {Kind: "meter", State: "skipped"},
	}}
	roots := x509.NewCertPool()
	roots.AddCert(s.CA.Root)
	start := time.Now()
	handshake, cancel := context.WithTimeout(ctx, 4*time.Second)
	c, err := protocol.DialPeer(handshake, entry.Address, api.AgentName(exit.ID, "exit"), roots, func(ip netip.Addr) bool {
		return publicRouteIP(ip) || s.Simulation && ip.IsLoopback()
	})
	cancel()
	result.MS = elapsedMS(start)
	result.State = protocol.CheckError(err)
	if err != nil {
		return result
	}
	defer c.CloseWithError(0, "diagnostic complete")
	if !extended {
		for i := range result.Checks {
			result.Checks[i].State = "unsupported"
		}
		return result
	}
	start = time.Now()
	auth := &result.Checks[0]
	auth.State = "authorization"
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return result
	}
	signer := diagnosticKey{k}
	pub, err := signer.PublicKey()
	if err != nil {
		return result
	}
	permit := api.ProbePermit{ID: id(), Line: line, PolicyLine: policyLine, Agent: exit.ID, Key: api.Hash(pub), Expires: time.Now().Add(api.ProbeLifetime).Unix()}
	if internet && len(s.Diagnostics) > 0 {
		permit.Target = &s.Diagnostics[0]
	}
	proofCtx, stop := context.WithTimeout(ctx, 3*time.Second)
	err = protocol.AuthenticatePeer(proofCtx, c, permit.Sign(s.Key), signer)
	stop()
	auth.MS = elapsedMS(start)
	if err != nil {
		if proofCtx.Err() == context.DeadlineExceeded {
			auth.State = "timeout"
		}
		return result
	}
	auth.State = "ok"
	s.checkTransfer(ctx, c, permit, result.Checks[1:])
	return result
}

func (s *Server) checkTransfer(ctx context.Context, c *quic.Conn, p api.ProbePermit, checks []api.RouteCheck) {
	data := &checks[0]
	data.State = "transfer"
	start := time.Now()
	stream, err := c.OpenStreamSync(ctx)
	if err != nil {
		return
	}
	defer stream.Close()
	defer stream.CancelRead(0)
	stop := context.AfterFunc(ctx, func() { stream.CancelRead(1); stream.CancelWrite(1) })
	defer stop()
	until := time.Now().Add(6 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(until) {
		until = d
	}
	_ = stream.SetDeadline(until)
	var send, reply [api.ProbeBytes]byte
	rand.Read(send[:])
	n, err := stream.Write(send[:])
	data.Up = int64(n)
	if err != nil || n != len(send) {
		return
	}
	n, err = io.ReadFull(stream, reply[:])
	data.MS = elapsedMS(start)
	data.Down = int64(n)
	if err != nil || !bytes.Equal(send[:], reply[:]) {
		return
	}
	data.State = "ok"
	checks[1].State = "missing"
	checks[2].State = "meter"
	dec := json.NewDecoder(io.LimitReader(stream, 2048))
	var out, meter api.RouteCheck
	if dec.Decode(&meter) != nil {
		return
	}
	checks[2] = s.verifyMeter(ctx, p, *data, meter)
	if dec.Decode(&out) != nil {
		return
	}
	// Never relay arbitrary text returned by a service to the console.
	if out.Kind == "internet" && out.MS >= 0 && out.MS <= 8000 && out.Status >= 0 && out.Status <= 599 &&
		(out.Target == "" || api.CheckTargets([]api.DiagnosticTarget{{Name: "check", Host: out.Target, Path: "/"}})) &&
		(p.Target == nil || out.Target == p.Target.Host) {
		switch out.State {
		case "ok":
			if out.Status >= 200 && out.Status < 300 && out.Target != "" {
				checks[1] = out
			}
		case "not_configured", "dns", "timeout", "certificate", "unreachable", "http", "policy", "upstream", "address":
			checks[1] = out
		}
	}
}

// A delayed HTTPS check must never invalidate a confirmed metering receipt.
func (s *Server) verifyMeter(ctx context.Context, p api.ProbePermit, data, meter api.RouteCheck) api.RouteCheck {
	failed := api.RouteCheck{Kind: "meter", State: "meter"}
	if meter.Kind != "meter" || meter.State != "ok" || meter.MS < 1 || meter.MS > 8000 {
		return failed
	}
	var up, down int64
	err := s.DB.QueryRow(ctx, `DELETE FROM route_probe_receipts
        WHERE id=$1 AND agent_id=$2 AND expires>$3 RETURNING up,down`, p.ID, p.Agent, time.Now().Unix()).Scan(&up, &down)
	if err != nil || up != data.Up || down != data.Down || meter.Up != up || meter.Down != down {
		return failed
	}
	return api.RouteCheck{Kind: "meter", State: "ok", Up: up, Down: down, MS: meter.MS}
}
