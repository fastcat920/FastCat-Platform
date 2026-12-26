package control_test

import (
	"errors"
	"fastcat.local/platform/api"
	"testing"
	"time"
)

func TestModelDependenciesAndUsageSearch(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	staff, _ := f.staffAccount(t, "seat", "support")
	type M = map[string]any
	post := func(p string, value, out any) error { return f.admin.Do(ctx, "POST", aiBase+p, value, out) }
	service := M{"name": "mocked", "protocol": "openai", "endpoint": "https://example.invalid/v1", "enabled": true, "key": "service-key"}
	var p, m api.AIRecord
	must(t, post("providers", service, &p))
	model := M{"provider": p.ID, "name": "主模型", "model": "example", "kind": "chat", "enabled": true, "default": true, "max_tokens": 512}
	must(t, post("models", model, &m))
	model["id"] = m.ID
	model["revision"] = m.Revision
	model["enabled"] = false
	model["default"] = false
	expect(t, post("models", model, nil) != nil, "disabled active default without preview")
	modelPath := aiBase + "impact/model/" + m.ID
	type report struct {
		Bindings        []M
		Calls, Failures int
		Revision        string
	}
	var preview report
	must(t, f.admin.Do(ctx, "GET", modelPath, nil, &preview))
	expect(t, len(preview.Bindings) == 1 && preview.Bindings[0]["role"] == "default", "missing default")
	model["confirm_impact"] = preview.Revision
	noticeExec(t, f, `INSERT INTO support_ai_agents(id,name,profession,description,instructions,model,scope,detail,markdown,datetime,enabled)
 VALUES('support','接待助手','','','private instruction',$1,'none','auto',false,false,true)`, m.ID)
	expect(t, post("models", model, nil) != nil, "disabled model after changes to dependencies")
	noticeExec(t, f, `INSERT INTO support_ai_usage(provider,model,purpose,success,input_tokens,output_tokens,duration,at,provider_id,model_id)
 SELECT 'old','example','test',n>1,1,2,10,n,$1,$2 FROM generate_series(1,211)n`, p.ID, m.ID)
	noticeExec(t, f, `INSERT INTO support_ai_usage(provider,model,purpose,success,input_tokens,output_tokens,duration,at) VALUES('mocked','example','debug',false,1,1,3,700)`)
	must(t, f.admin.Do(ctx, "GET", modelPath, nil, &preview))
	expect(t, len(preview.Bindings) == 2 && preview.Calls == 211 && preview.Failures == 1, "lost dependency or attributed ambiguous names")
	for _, ref := range preview.Bindings {
		expect(t, ref["instructions"] == nil && ref["secret"] == nil, "sensitive data in impact")
	}
	var history struct {
		Total int
		Items []M
	}
	must(t, post("usage", M{"offset": 200}, &history))
	expect(t, history.Total == 212 && len(history.Items) == 12, "lost historical usage")
	must(t, post("usage", M{"conditions": []M{{"field": "success", "op": "=", "value": "false"}, {"field": "model_id", "op": "=", "value": m.ID}}}, &history))
	expect(t, history.Total == 1 && history.Items[0]["provider"] == "old", "filtering calls after page boundary")
	expect(t, errors.Is(staff.Do(ctx, "GET", modelPath, nil, nil), api.Error{Code: "forbidden"}) && errors.Is(staff.Do(ctx, "POST", aiBase+"usage", M{}, nil), api.Error{Code: "forbidden"}), "staff saw model operation data")
	service["id"] = p.ID
	service["revision"] = p.Revision
	service["enabled"] = false
	delete(service, "key")
	expect(t, post("providers", service, nil) != nil, "disabled service with dependencies")
	model["confirm_impact"] = preview.Revision
	must(t, post("models", model, nil))
	noticeCount(t, f, "SELECT count(*) FROM support_ai_models WHERE enabled AND id=$1", 0, m.ID)
}
