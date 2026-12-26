package control_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

type aiHTTP func(*http.Request) (*http.Response, error)

func (f aiHTTP) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const aiBase = "/v1/admin/support/ai/"

func TestAIWorkspace(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	staff, _ := f.staffAccount(t, "helper", "support")
	admin := f.admin
	const secret = "fake-model-credential"
	var waiting atomic.Bool
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	f.svc.AssistantTransport = aiHTTP(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		out := func(status int, body string) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
		}
		if r.URL.Host == "help.example.invalid" {
			if r.Header.Get("Authorization") != "" {
				t.Error("credential attached to website")
			}
			return out(200, "<title>账户帮助</title><script>secret</script><p>发送验证码</p>")
		}
		if r.URL.Host != "models.example.invalid" || r.Header.Get("Authorization") != "Bearer "+secret {
			t.Error("unexpected target or header")
		}
		switch r.URL.Path {
		case "/v1/models":
			return out(200, `{"data":[{"id":"two"},{"id":"one"},{"id":"two"}]}`)
		case "/v1/embeddings":
			return out(200, `{"data":[{"index":0,"embedding":[0.6,0.8]}]}`)
		case "/v1/chat/completions":
			raw, _ := io.ReadAll(r.Body)
			data := string(raw)
			if strings.Contains(data, mail) || strings.Contains(data, "非公开") || strings.Contains(data, "其他集合") || strings.Contains(data, "secret") {
				t.Error("out of scope content")
			}
			if strings.Contains(data, `"model":"one"`) {
				return out(503, secret)
			}
			if !strings.Contains(data, "七天有效") || !strings.Contains(data, "使用纯文本") || !strings.Contains(data, "售后专家") {
				t.Error("missing prompt or scoped knowledge")
			}
			if waiting.CompareAndSwap(true, false) {
				close(started)
				<-release
			}
			return out(200, `{"choices":[{"message":{"content":"人工核对"}}],"usage":{"prompt_tokens":28,"completion_tokens":4}}`)
		}
		t.Error("unknown API call")
		return out(404, "")
	})
	post := func(path string, v, out any) error { return admin.Do(ctx, "POST", aiBase+path, v, out) }
	save := func(path string, v any) api.AIRecord {
		t.Helper()
		var rec api.AIRecord
		must(t, post(path, v, &rec))
		expect(t, rec.ID != "" && rec.Revision == 1, "missing revision")
		return rec
	}
	var raw json.RawMessage
	must(t, staff.Do(ctx, "GET", aiBase+"knowledge", nil, &raw))
	expect(t, staff.Do(ctx, "GET", aiBase+"catalog", nil, nil) != nil && staff.Do(ctx, "POST", aiBase+"debug", nil, nil) != nil, "staff access to manager area")
	provider := map[string]any{"name": "test", "protocol": "openai", "endpoint": "https://127.0.0.1/private", "enabled": true, "key": secret}
	expect(t, post("providers", provider, nil) != nil, "invalid endpoint")
	provider["endpoint"] = "https://models.example.invalid/v1"
	p := save("providers", provider)
	var encrypted []byte
	must(t, f.db.QueryRow(ctx, "SELECT secret FROM support_ai_providers WHERE id=$1", p.ID).Scan(&encrypted))
	expect(t, !bytes.Contains(encrypted, []byte(secret)), "plaintext storage")
	delete(provider, "key")
	provider["id"] = p.ID
	provider["revision"] = p.Revision
	provider["endpoint"] = "https://changed.example.invalid"
	expect(t, post("providers", provider, nil) != nil, "could redirect provider key")
	provider["endpoint"] = "https://models.example.invalid/v1"
	must(t, post("providers", provider, &p))
	expect(t, post("providers", provider, nil) != nil, "stale revision")
	var list []string
	must(t, post("discover", p, &list))
	expect(t, strings.Join(list, ",") == "one,two", "model discovery")
	model := api.AIModel{Provider: p.ID, Name: "主模型", Kind: "chat", Model: "one", Enabled: true, Default: true, MaxTokens: 512}
	first := save("models", model)
	model.Name = "备用模型"
	model.Model = "two"
	model.Default = false
	second := save("models", model)
	model.Kind = "embedding"
	model.Name = "向量"
	model.Model = "vector"
	vec := save("models", model)
	must(t, post("test", vec, nil))
	c := save("collections", api.KnowledgeCollection{Name: "开通", Enabled: true})
	other := save("collections", api.KnowledgeCollection{Name: "其他", Enabled: true})
	doc := save("documents", api.KnowledgeDocument{Collection: c.ID, Name: "注册赠送", Body: "赠送七天有效", Enabled: true})
	hidden := save("documents", api.KnowledgeDocument{Collection: c.ID, Name: "注册赠送", Body: "非公开", Enabled: false})
	save("documents", api.KnowledgeDocument{Collection: other.ID, Name: "注册赠送", Body: "其他集合", Enabled: true})
	expect(t, staff.Do(ctx, "GET", aiBase+"documents/"+hidden.ID, nil, &raw) != nil, "disabled document accessible")
	must(t, staff.Do(ctx, "GET", aiBase+"documents/"+doc.ID, nil, &raw))
	var matches []api.KnowledgeMatch
	must(t, staff.Do(ctx, "POST", aiBase+"retrieve", map[string]any{"collection": c.ID, "question": "注册赠送", "limit": 6}, &matches))
	expect(t, len(matches) == 1 && matches[0].Document == doc.ID, "scope or disabled knowledge")
	var source map[string]string
	must(t, post("source", map[string]string{"url": "https://help.example.invalid/"}, &source))
	expect(t, source["name"] == "账户帮助" && source["body"] == "发送验证码", "HTML import")
	var imported map[string]int
	must(t, post("import", map[string]any{"collection": other.ID, "format": "csv", "content": "question,answer\n下载,访问官网\n安装,打开应用", "enabled": true}, &imported))
	expect(t, imported["imported"] == 2, "import")
	agent := api.AIAgent{Name: "测试助手", Instructions: "核对后回复", Profession: "售后专家", Detail: "standard", Enabled: true, Model: first.ID, Fallback: second.ID, Scope: "selected", Collections: []string{c.ID}}
	a := save("agents", agent)
	agent.Model = vec.ID
	agent.Name = "无效"
	expect(t, post("agents", agent, nil) != nil, "embedding as chat model")
	ask := map[string]any{"agent": a.ID, "revision": a.Revision, "question": "注册赠送"}
	var result api.AIAnswer
	must(t, post("debug", ask, &result))
	expect(t, result.Fallback && result.Model == "two" && result.Text == "人工核对" && len(result.Sources) == 1, "fallback failed")
	must(t, admin.Do(ctx, "GET", aiBase+"catalog", nil, &raw))
	expect(t, !bytes.Contains(raw, []byte(secret)) && !bytes.Contains(raw, []byte("人工核对")) && bytes.Contains(raw, []byte("configured")), "secret or transcript in catalog")
	for kind, rec := range map[string]api.AIRecord{"collection": c, "model": first, "provider": p} {
		expect(t, errors.Is(post("remove", map[string]any{"id": rec.ID, "revision": rec.Revision, "kind": kind}, nil), api.Error{Code: "ai_referenced"}), "deleted referenced %s", kind)
	}
	user := f.device(t)
	_, e := user.Login(ctx, mail, pass, "member")
	must(t, e)
	var thread api.Thread
	must(t, user.Do(ctx, "POST", "/v1/support/open", nil, &thread))
	must(t, user.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: thread.ID, Key: "first", Text: "private " + mail}, nil))
	ask["thread"] = thread.ID
	before := calls.Load()
	expect(t, staff.Do(ctx, "POST", aiBase+"draft", ask, nil) != nil && calls.Load() == before, "unclaimed chat sent data")
	path := "/v1/admin/support/" + thread.ID + "/"
	must(t, staff.Do(ctx, "POST", path+"claim", map[string]string{}, nil))
	must(t, staff.Do(ctx, "POST", aiBase+"draft", ask, &result))
	var count int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM support_messages").Scan(&count))
	expect(t, count == 1, "draft was sent automatically")
	waiting.Store(true)
	done := make(chan error, 1)
	go func() { done <- staff.Do(ctx, "POST", aiBase+"draft", ask, nil) }()
	select {
	case <-started:
	case <-time.After(6 * time.Second):
		close(release)
		t.Fatal("no request")
	}
	e = staff.Do(ctx, "POST", path+"release", map[string]string{}, nil)
	close(release)
	must(t, e)
	expect(t, <-done != nil, "received late draft after handoff")
}

func TestGitHubKnowledgeImport(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	sha := strings.Repeat("a", 40)
	var calls atomic.Int32
	f.svc.AssistantTransport = aiHTTP(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Method != "GET" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected credentials or method")
		}
		var body string
		switch r.URL.String() {
		case "https://api.github.com/repos/example/project/commits/main":
			body = `{"sha":"` + sha + `"}`
		case "https://raw.githubusercontent.com/example/project/" + sha + "/README.md":
			body = "使用帮助"
		case "https://raw.githubusercontent.com/example/project/" + sha + "/docs/a.md":
			body = "常见问题"
		default:
			t.Error("unexpected GitHub URL")
			return nil, errors.New("unexpected URL")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	input := map[string]any{"url": "https://github.com/example/project", "ref": "main", "paths": []string{"README.md", "docs/a.md"}}
	var result map[string]string
	must(t, f.admin.Do(ctx, "POST", aiBase+"source", input, &result))
	expect(t, strings.Contains(result["body"], "使用帮助") && strings.Contains(result["body"], "常见问题") && strings.HasSuffix(result["source"], sha), "missing snapshot")
	for _, file := range []string{"../README.md", ".env", "secret.key", "docs/../a.md", "/etc/passwd", "a.md?bad"} {
		input["paths"] = []string{file}
		expect(t, f.admin.Do(ctx, "POST", aiBase+"source", input, nil) != nil, "bad path accepted")
	}
	expect(t, calls.Load() == 3, "unexpected network request")
}
