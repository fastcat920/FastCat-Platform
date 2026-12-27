package control_test

import (
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

const deskPolicyPath = "/v1/admin/support/policy"

func TestDeskPolicySettings(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	staff, _ := f.staffAccount(t, "policyseat", "support")
	manager, _ := f.staffAccount(t, "policymanager", "manager")
	type M = map[string]any
	var policy M
	must(t, manager.Do(ctx, "GET", deskPolicyPath, nil, &policy))
	for field, want := range (M{
		"revision": float64(0), "mode": "manual", "start": float64(540), "end": float64(1080), "autoAssign": true,
		"offlineSeconds": float64(30), "firstResponseSeconds": float64(180), "escalationSeconds": float64(600),
		"welcome": "", "queue": "", "agentId": "", "aiTimeoutSeconds": float64(20), "maxRounds": float64(20),
	}) {
		expect(t, policy[field] == want, "default %s = %v", field, policy[field])
	}
	channels, ok := policy["channels"].(M)
	expect(t, ok && len(channels) == 0, "expected inherited channel modes")
	for _, method := range []string{"GET", "POST"} {
		var body any
		if method == "POST" {
			body = policy
		}
		expect(t, errors.Is(staff.Do(ctx, method, deskPolicyPath, body, nil), api.Error{Code: "forbidden"}), "seat accessed policy")
	}
	post := func(v M, out any) error { return manager.Do(ctx, "POST", deskPolicyPath, v, out) }
	for field, invalid := range (M{
		"mode": "bot", "channels": M{"guest": "unknown"}, "start": 1080, "end": 1440,
		"offlineSeconds": 181, "firstResponseSeconds": 20, "escalationSeconds": 180,
		"welcome": strings.Repeat("好", 501), "queue": "bad\x00text", "maxRounds": 101, "aiTimeoutSeconds": 4,
	}) {
		broken := maps.Clone(policy)
		broken[field] = invalid
		expect(t, post(broken, nil) != nil, "accepted invalid %s", field)
	}
	policy["autoAssign"], policy["welcome"], policy["queue"] = false, "  欢迎光临  ", "请稍候"
	var saved M
	must(t, post(policy, &saved))
	expect(t, saved["revision"] == float64(1) && saved["autoAssign"] == false && saved["welcome"] == "欢迎光临", "save returned stale policy")
	expect(t, errors.Is(post(policy, nil), api.Error{Code: "conflict"}), "stale write accepted")
	noticeCount(t, f, `SELECT count(*) FROM audit_events WHERE action='POST /v1/admin/support/policy' AND outcome='ok'
 AND changes<>'[]' AND changes::text NOT LIKE '%欢迎光临%' AND changes::text NOT LIKE '%请稍候%'`, 1)
	must(t, f.svc.Migrate(ctx))
	var reread M
	must(t, manager.Do(ctx, "GET", deskPolicyPath, nil, &reread))
	expect(t, reread["revision"] == float64(1) && reread["queue"] == "请稍候" && reread["autoAssign"] == false, "migration reset policy")
}

func TestDeskPolicyAgentAvailability(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	type M = map[string]any
	var policy M
	must(t, f.admin.Do(ctx, "GET", deskPolicyPath, nil, &policy))
	save := func() error { return f.admin.Do(ctx, "POST", deskPolicyPath, policy, nil) }
	policy["channels"] = M{"other": "manual"}
	expect(t, save() != nil, "unknown channel accepted")
	policy["channels"] = M{"guest": "manual", "member": "human_first", "client": "ai_first"}
	expect(t, save() != nil, "channel override without AI agent")
	policy["agentId"] = "policy-agent"
	expect(t, save() != nil, "unknown AI agent")
	noticeExec(t, f, `INSERT INTO support_ai_providers(id,name,protocol,endpoint,secret,enabled)
 VALUES('policy-provider','policy','openai','https://example.invalid',decode('00','hex'),true);
 INSERT INTO support_ai_models(id,provider,name,model,kind,enabled,is_default,max_tokens)
 VALUES('policy-model','policy-provider','policy','chat','chat',false,false,512);
 INSERT INTO support_ai_agents(id,name,profession,description,instructions,model,scope,detail,markdown,datetime,enabled)
 VALUES('policy-agent','接待智能体','','','internal instructions','policy-model','none','auto',false,false,true)`)
	expect(t, errors.Is(save(), api.Error{Code: "ai_disabled"}), "disabled model accepted")
	noticeExec(t, f, "UPDATE support_ai_models SET enabled=true WHERE id='policy-model'")
	policy["mode"], policy["start"], policy["end"] = "schedule", 1320, 360
	must(t, save())
	var latest M
	must(t, f.admin.Do(ctx, "GET", deskPolicyPath, nil, &latest))
	channels, ok := latest["channels"].(M)
	expect(t, ok && channels["member"] == "human_first" && channels["client"] == "ai_first" && latest["mode"] == "schedule" && latest["start"] == float64(1320), "lost overrides")
	noticeExec(t, f, "UPDATE support_ai_agents SET enabled=false WHERE id='policy-agent'")
	policy["revision"] = 1
	expect(t, save() != nil, "disabled agent accepted")
	policy["mode"], policy["channels"] = "manual", M{}
	must(t, save())
}
