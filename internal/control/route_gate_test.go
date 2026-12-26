package control

import (
	"testing"

	"fastcat.local/platform/api"
)

func TestRouteDeploymentChecks(t *testing.T) {
	good := api.EntranceProbe{State: "ok", Checks: []api.RouteCheck{
		{Kind: "authorization", State: "ok"}, {Kind: "transfer", State: "ok"},
		{Kind: "internet", State: "policy"}, {Kind: "meter", State: "ok"},
	}}
	for _, tc := range []struct {
		name  string
		alter func(*api.EntranceProbe)
		want  string
	}{
		{"intentionally denied website", func(*api.EntranceProbe) {}, ""},
		{"handshake", func(p *api.EntranceProbe) { p.State = "certificate" }, "public_probe"},
		{"authorization", func(p *api.EntranceProbe) { p.Checks[0].State = "timeout" }, "probe_authorization"},
		{"broken echo", func(p *api.EntranceProbe) { p.Checks[1].State = "transfer" }, "probe_transfer"},
		{"incomplete", func(p *api.EntranceProbe) { p.Checks = p.Checks[:3] }, "probe_meter"},
		{"partial downgrade", func(p *api.EntranceProbe) { p.Checks[3].State = "unsupported" }, "probe_meter"},
		{"handshake only legacy", func(p *api.EntranceProbe) {
			for i := range p.Checks {
				p.Checks[i].State = "unsupported"
			}
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := good
			other.Checks = append([]api.RouteCheck(nil), good.Checks...)
			tc.alter(&other)
			if got := deploymentFailure(&api.RouteReport{Entrances: []api.EntranceProbe{good, other}}); got != tc.want {
				t.Fatalf("want %q, got %q", tc.want, got)
			}
		})
	}
}
