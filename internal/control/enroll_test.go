package control_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/authority"
	"fastcat.local/platform/network/policy"
	"fastcat.local/platform/network/service"
	"fastcat.local/platform/sdk/client"
)

func TestEnrollment(t *testing.T) {
	f := newFixture(t, time.Minute)
	ca, e := authority.New(secureRandom(32))
	must(t, e)
	f.svc.CA = ca
	ctx := t.Context()
	var inv api.Invitation
	issue := func(id string) {
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/enrollments", api.EnrollRequest{ID: id, Role: "exit"}, &inv))
	}
	bootstrap := client.Client{Base: f.admin.Base, HTTP: f.admin.HTTP}
	issue("cancel")
	old := inv.Token
	issue("cancel")
	cancel := func(code string) error {
		return f.admin.Do(ctx, "POST", "/v1/admin/enrollments/cancel/cancel", api.Code{Code: code}, nil)
	}
	expect(t, cancel(old) != nil, "stale cancellation")
	must(t, cancel(inv.Token))
	expect(t, service.Bind(ctx, bootstrap, t.TempDir(), inv.Token) != nil, "cancelled enrollment")
	issue("one")
	dir := t.TempDir()
	must(t, service.Bind(ctx, bootstrap, dir, inv.Token))
	expect(t, service.Bind(ctx, bootstrap, t.TempDir(), inv.Token) != nil, "token reused")
	issue("expired")
	_, e = f.db.Exec(ctx, "UPDATE host_enrollments SET expires=1")
	must(t, e)
	expect(t, service.Bind(ctx, bootstrap, t.TempDir(), inv.Token) != nil, "expired enrolment succeeded")
	issue("bad")
	e = bootstrap.Do(ctx, "POST", "/v1/enroll", api.Redeem{Token: inv.Token, CSR: []byte("invalid")}, nil)
	expect(t, e != nil, "malformed CSR accepted")
	must(t, service.Bind(ctx, bootstrap, t.TempDir(), inv.Token))
	c, e := service.Load(dir)
	must(t, e)
	prior := api.Hash(c.Key)
	must(t, c.Renew(ctx, dir, f.admin.HTTP))
	c, e = service.Load(dir)
	must(t, e)
	expect(t, api.Hash(c.Key) != prior, "private key not rotated")
	h, e := c.Runtime(dir, f.admin.HTTP)
	must(t, e)
	h.PermitLocal = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	h.Poll = 100 * time.Millisecond
	addr := free(t, "udp")
	target, _ := echo(t)
	s := service.Spec{Role: "front", Listen: addr, ProbeName: api.AgentName("one", "exit"), Endpoint: service.Endpoint{Address: free(t, "udp")}}
	publish := func() error {
		b, e := json.Marshal(s)
		must(t, e)
		return f.admin.Do(ctx, "POST", "/v1/admin/deployments", api.Deployment{Agent: "one", Revision: 1, Spec: b}, nil)
	}
	expect(t, publish() != nil, "wrong role")
	s.Role = "exit"
	s.Endpoint = service.Endpoint{}
	_, p, _ := net.SplitHostPort(target)
	port64, e := strconv.ParseUint(p, 10, 16)
	must(t, e)
	port := uint16(port64)
	s.Policies = map[string]policy.Config{"live": {Default: "deny", Rules: []policy.Rule{{Priority: 1, Prefix: "127.0.0.1/32", Network: "tcp", From: port, Action: "direct"}}}}
	correct := s.ProbeName
	s.ProbeName = "wrong.example.invalid"
	expect(t, publish() != nil, "wrong certificate accepted")
	b, err := json.Marshal(s)
	must(t, err)
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/deployments/preview", api.Deployment{Agent: "one", Revision: 1, Spec: b}, nil) != nil, "wrong certificate in preview")
	s.ProbeName = correct
	must(t, publish())
	runner := service.Supervisor{Host: h}
	defer runner.Close()
	o, e := runner.Reconcile(ctx)
	must(t, e)
	expect(t, o.Healthy, "initial %+v", o)
	o, e = runner.Reconcile(ctx)
	must(t, e)
	expect(t, o.Healthy && o.Applied == o.Desired, "unchanged %+v", o)
	line := api.Line{ID: "live", Name: "live", Address: addr, ServerName: s.ProbeName}
	wrong := line
	wrong.ServerName = "other.example.invalid"
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/lines", api.Provision{Line: wrong, Plan: "test", Agent: "one"}, nil) != nil, "incorrect managed identity accepted")
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/lines", api.Provision{Line: line, Plan: "test", Agent: "one"}, nil))
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/paths", api.Path{Line: "live", Group: "auto", Agents: []string{"one"}}, nil))
	app := f.device(t)
	_, e = app.Login(ctx, mail, pass, "user")
	must(t, e)
	link := client.Connection{API: app, Group: "auto", Timeout: 3 * time.Second}
	defer link.Close()
	send := func() {
		ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		stream, e := link.Open(ctx, "tcp", target)
		must(t, e)
		defer stream.Close()
		defer stream.CancelRead(0)
		stream.SetDeadline(time.Now().Add(3 * time.Second))
		_, e = stream.Write([]byte("fastcat"))
		must(t, e)
		var v [7]byte
		_, e = io.ReadFull(stream, v[:])
		must(t, e)
		expect(t, string(v[:]) == "fastcat", "corrupt")
	}
	send()
	runner.Close()
	o, e = runner.Reconcile(ctx)
	must(t, e)
	expect(t, o.Healthy, "restart %+v", o)
	send()
	_, e = f.db.Exec(ctx, "UPDATE agents SET enabled=false WHERE id='one'")
	must(t, e)
	_, e = runner.Reconcile(ctx)
	expect(t, errors.Is(e, api.Error{Code: "unauthorized"}), "disabled identity %v", e)
	_, e = link.Open(ctx, "tcp", target)
	expect(t, e != nil, "disabled exit active")
}
