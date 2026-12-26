package control

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOpsTaskResults(t *testing.T) {
	for _, tt := range []struct {
		action, response, state string
		steps                   int
	}{
		{"gtm.action", `{"verification":"confirmed","steps":[{"verification":"confirmed"}],"partial":true,"error":"private"}`, "partial", 2},
		{"gtm.action", `{"steps":[{"verification":"confirmed"},{"verification":"unavailable"}],"partial":true,"total_steps":2}`, "partial", 2},
		{"gtm.action", `{"steps":[{"verification":"confirmed"},{"verification":"unavailable"}],"partial":true,"total_steps":3}`, "partial", 3},
		{"gtm.action", `{"verification":"pending"}`, "verify", 1},
		{"config.publish", `[{"target_id":1,"status":"success"},{"target_id":2,"status":"failed","error":"private"}]`, "partial", 2},
		{"config.retry", `[{"target_id":2,"status":"success"}]`, "confirmed", 1},
		{"dns.save", `{"fcp_record_id":"record-1","fcp_verification":"confirmed","content":"private"}`, "confirmed", 0},
		{"cf.delete", `{"fcp_verification":"verify"}`, "verify", 0},
		{"instance.create", `{"instances":["i-receipt"]}`, "receipt", 0},
	} {
		result := deskTask(tt.action, json.RawMessage(`{"account_id":1,"password":"private","ticket":"private"}`), json.RawMessage(tt.response), nil)
		out, _ := json.Marshal(result)
		if result.State != tt.state || len(result.Steps) != tt.steps || strings.Contains(string(out), "private") {
			t.Errorf("unexpected summary %s", out)
		}
	}
	if deskTask("instance.quote", nil, nil, nil) != nil {
		t.Fatal("quote counted as operation")
	}
}
