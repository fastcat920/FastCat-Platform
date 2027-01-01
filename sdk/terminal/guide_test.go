package terminal

import (
	"context"
	"fastcat.local/platform/sdk/plantext"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fastcat.local/platform/sdk/client"
)

func TestGuideContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/public/content" {
			t.Errorf("path %s", r.URL.Path)
		}
		fmt.Fprint(w, `[{"kind":"notice","id":"n"},{"kind":"guide","id":"g","category":"教程","title":"使用指南","title_en":"Guide","body_en":"## Start","updated":1798620000,"body":"## 开始\n\n**操作**"}]`)
	}))
	defer server.Close()
	m := Engine{c: client.Client{Base: server.URL, Platform: "ios", Key: device{testKey("ios")}}}
	result, err := m.run(context.Background(), "content", []byte(`{"guideHTML":true}`))
	if err != nil {
		t.Fatal(err)
	}
	rows := result.([]map[string]any)
	if len(rows) != 1 || rows[0]["id"] != "g" || rows[0]["category"] != "教程" || rows[0]["html"] != "<h2>开始</h2>\n<p><strong>操作</strong></p>\n" {
		t.Fatalf("unexpected guide %#v", rows)
	}
	result, err = m.run(context.Background(), "content", []byte(`{"guideReader":true,"english":true}`))
	if err != nil {
		t.Fatal(err)
	}
	translated := result.([]map[string]any)[0]
	reader := translated["reader"].(string)
	if translated["title"] != "Guide" || !strings.Contains(reader, "Updated: ") || !strings.Contains(reader, "&lt;h2&gt;Start") || strings.Contains(reader, "操作") {
		t.Fatal("wrong reader locale or missing update time")
	}
	for option, key := range map[string]string{"guideReader": "reader", "guideNative": "runs"} {
		result, err = m.run(context.Background(), "content", []byte(`{"`+option+`":true}`))
		if err != nil {
			t.Fatal(err)
		}
		docs := result.([]map[string]any)
		if len(docs) != 1 || docs[0]["body"] != nil {
			t.Fatal(docs)
		}
		if key == "reader" && !strings.Contains(docs[0][key].(string), "&lt;h2&gt;开始") {
			t.Fatal("missing reader heading")
		}
		if key == "runs" && docs[0][key].([]plantext.Run)[0].Heading != 2 {
			t.Fatal("missing native heading")
		}
	}
}
