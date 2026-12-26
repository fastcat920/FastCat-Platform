package terminal

import (
	"fastcat.local/platform/sdk/remote"
	"testing"
)

func TestFeatureOverride(t *testing.T) {
	m := &Engine{feed: &remote.Loader{Last: remote.Document{Features: remote.Features{Latency: "number"}}}}
	if m.effectiveFeatures().Support {
		t.Fatal("legacy")
	}
	yes := true
	m.signup.Enabled = &yes
	m.signup.Features = &panelFeatures{Revision: 1, Support: true, Store: true, Latency: "icon"}
	v := m.remoteView()
	if !m.effectiveFeatures().Registration || !m.effectiveFeatures().Support || m.effectiveFeatures().Latency != "icon" || v["hide_store"] != false || v["hide_invite"] != true || m.feed.Last.Features.Support {
		t.Fatal("override")
	}
	m.feed.Last.Features.Support = true
	m.signup.Features.Support = false
	m.signup.Features.Latency = ""
	if m.effectiveFeatures().Support || m.effectiveFeatures().Latency != "number" {
		t.Fatal("off")
	}
}
