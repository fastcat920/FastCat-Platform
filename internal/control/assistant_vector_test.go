package control_test

import (
	"bytes"
	"encoding/json"
	"fastcat.local/platform/api"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAIIndex(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	staff, _ := f.staffAccount(t, "library-reader", "support")
	type obj = map[string]any
	var count atomic.Int32
	var editDuringIndex atomic.Bool
	f.svc.AssistantTransport = aiHTTP(func(r *http.Request) (*http.Response, error) {
		count.Add(1)
		if r.URL.Host != "fixture.example.invalid" || r.URL.Path != "/v1/embeddings" {
			t.Error("unexpected destination")
			return nil, io.EOF
		}
		var input struct{ Input []string }
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			return nil, err
		}
		data := []obj{}
		for i, value := range input.Input {
			if strings.Contains(value, "未授权") {
				t.Error("disabled content reached model")
			}
			vector := []float32{1, 0}
			if strings.Contains(value, "旅行") || strings.Contains(value, "登机") {
				vector = []float32{0, 1}
			}
			data = append(data, obj{"index": i, "embedding": vector})
		}
		if editDuringIndex.Swap(false) {
			if _, err := f.db.Exec(ctx, "UPDATE support_ai_docs SET revision=revision+1"); err != nil {
				t.Error(err)
			}
		}
		payload, _ := json.Marshal(obj{"data": data})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(payload)), Header: make(http.Header)}, nil
	})
	post := func(path string, in, out any) error { return f.admin.Do(ctx, "POST", aiBase+path, in, out) }
	save := func(path string, in any) api.AIRecord {
		t.Helper()
		var rec api.AIRecord
		must(t, post(path, in, &rec))
		return rec
	}
	provider := save("providers", obj{"name": "向量测试", "protocol": "openai", "endpoint": "https://fixture.example.invalid/v1", "enabled": true, "key": "test-only"})
	model := api.AIModel{Name: "向量", Provider: provider.ID, Model: "embed", Kind: "embedding", Enabled: true}
	model.AIRecord = save("models", model)
	collection := api.KnowledgeCollection{Name: "会员指南", Mode: "semantic", Embedding: model.ID, Enabled: true}
	collection.AIRecord = save("collections", collection)
	save("documents", obj{"collection": collection.ID, "name": "未授权", "body": "未授权", "enabled": false})
	doc := api.KnowledgeDocument{Collection: collection.ID, Name: "旅行", Body: "出发前阅读", Enabled: true}
	doc.AIRecord = save("documents", doc)
	for i := 0; i < 16; i++ {
		save("documents", obj{"collection": collection.ID, "name": "订购", "body": "请在商店续费", "enabled": true})
	}
	query := obj{"collection": collection.ID, "mode": "configured", "question": "登机", "limit": 5}
	var hits []api.KnowledgeMatch
	expect(t, post("retrieve", query, &hits) != nil && count.Load() == 0, "used unfinished index")
	expect(t, staff.Do(ctx, "POST", aiBase+"index", collection.AIRecord, nil) != nil && count.Load() == 0, "staff could publish")
	var progress struct {
		Processed int
		Done      bool
	}
	index := func() { t.Helper(); must(t, post("index", collection.AIRecord, &progress)) }
	index()
	expect(t, progress.Processed == 16 && !progress.Done, "first batch")
	index()
	expect(t, progress.Processed == 1 && progress.Done, "second batch")
	index()
	expect(t, count.Load() == 2 && progress.Processed == 0 && progress.Done, "reindexed unchanged text")
	must(t, staff.Do(ctx, "POST", aiBase+"retrieve", query, &hits))
	expect(t, len(hits) == 1 && hits[0].Document == doc.ID, "semantic mismatch")
	query["mode"] = "bm25"
	must(t, post("retrieve", query, &hits))
	expect(t, len(hits) == 0 && count.Load() == 3, "keyword lookup used provider")
	collection.Mode = "hybrid"
	collection.AIRecord = save("collections", collection)
	query["mode"] = "configured"
	query["question"] = "商店"
	must(t, post("retrieve", query, &hits))
	expect(t, len(hits) == 5 && hits[0].Name == "订购", "hybrid mismatch")
	doc.Body = "出发前更新"
	doc.AIRecord = save("documents", doc)
	expect(t, post("retrieve", query, &hits) != nil, "stale chunks returned")
	editDuringIndex.Store(true)
	expect(t, post("index", collection.AIRecord, nil) != nil, "racing edit retained")
	index()
	expect(t, progress.Processed == 1, "expected only edited chunk")
	model.Model = "embed2"
	model.AIRecord = save("models", model)
	expect(t, post("retrieve", query, &hits) != nil, "stale model accepted")
	index()
	expect(t, progress.Processed == 16 && !progress.Done, "did not invalidate outdated model")
	collection.Mode = "bm25"
	save("collections", collection)
	var total int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM support_ai_vectors").Scan(&total))
	expect(t, total == 0, "orphaned vectors")
}
