package control_test

import (
	"fastcat.local/platform/api"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDeskModelBudget(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	enableWorkerModel(t, f)
	noticeExec(t, f, "UPDATE support_ai_models SET input_rate=10,output_rate=20,daily_budget=0.001")
	var m api.AIRecord
	must(t, f.db.QueryRow(ctx, "SELECT id,revision FROM support_ai_models WHERE name='demo'").Scan(&m.ID, &m.Revision))
	calls := 0
	f.svc.AssistantTransport = aiHTTP(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader("private error"))}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"OK"}}],"usage":{"prompt_tokens":60,"completion_tokens":20}}`))}, nil
	})
	test := func() error { return f.admin.Do(ctx, "POST", aiBase+"test", m, nil) }
	expect(t, test() != nil, "rate limit ignored")
	noticeCount(t, f, "SELECT count(*) FROM support_ai_usage WHERE NOT success AND reason='rate_limit'", 1)
	must(t, test())
	noticeCount(t, f, "SELECT count(*) FROM support_ai_usage WHERE cost=0.001 AND success", 1)
	expect(t, test() != nil && calls == 2, "budget did not block next request")
}
