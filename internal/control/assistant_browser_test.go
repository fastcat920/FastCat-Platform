//go:build web

package control_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	webui "fastcat.local/platform/apps/web"
)

func TestAIBrowser(t *testing.T) {
	if os.Getenv("FCP_AI_BROWSER") != "1" {
		t.Skip("run tools/test-web.sh")
	}
	f := newFixture(t, time.Minute)
	f.staffAccount(t, "aieditor", "manager")
	f.staffAccount(t, "aidesk", "support")
	ctx, cancel := context.WithTimeout(t.Context(), 110*time.Second)
	defer cancel()
	visitor := f.device(t)
	_, e := visitor.Login(ctx, mail, pass, "member")
	must(t, e)
	var thread api.Thread
	must(t, visitor.Do(ctx, "POST", "/v1/support/open", nil, &thread))
	must(t, visitor.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: thread.ID, Key: "help", Text: "浏览器咨询"}, nil))
	f.svc.AssistantTransport = aiHTTP(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "lab.example.invalid" || r.Header.Get("Authorization") != "Bearer browser-test-only" {
			t.Error("invalid connection")
			return nil, io.EOF
		}
		var text string
		switch r.URL.Path {
		case "/v1/models":
			text = `{"data":[{"id":"local-chat"},{"id":"local-spare"}]}`
		case "/v1/embeddings":
			var in struct{ Input []string }
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			vectors := []map[string]any{}
			for i, input := range in.Input {
				v := []float32{1, 0}
				if strings.Contains(input, "续费") {
					v = []float32{0, 1}
				}
				vectors = append(vectors, map[string]any{"index": i, "embedding": v})
			}
			out, _ := json.Marshal(map[string]any{"data": vectors})
			text = string(out)
		case "/v1/chat/completions":
			raw, _ := io.ReadAll(r.Body)
			if strings.Contains(string(raw), "浏览器咨询") || strings.Contains(string(raw), mail) {
				t.Error("private data sent")
			}
			if !strings.Contains(string(raw), "connection test") && !strings.Contains(string(raw), "七天有效") {
				t.Error("knowledge missing from prompt")
			}
			if r.Header.Get("Accept") == "text/event-stream" {
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(`data: {"choices":[{"delta":{"content":"请在七天内"}}]}

data: {"choices":[{"delta":{"content":"使用赠送套餐。"}}]}

data: [DONE]

`))}, nil
			}
			text = `{"choices":[{"message":{"content":"请在七天内使用赠送套餐。"}}],"usage":{"prompt_tokens":12,"completion_tokens":7}}`
		default:
			t.Error("unexpected service")
			return nil, io.EOF
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(text)), Header: make(http.Header)}, nil
	})
	webui.Register(f.server.Config.Handler.(*http.ServeMux))
	cmd := exec.CommandContext(ctx, "node", "test/assistant.mjs", f.server.URL)
	cmd.Dir = "../../apps/web"
	out, e := cmd.CombinedOutput()
	t.Logf("%s", out)
	must(t, e)
	var count int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM support_messages").Scan(&count))
	expect(t, count == 1, "a generated draft should not be sent")
}
