package terminal

import (
	"encoding/json"
	"strings"
	"testing"

	"fastcat.local/platform/sdk/plantext"
)

func TestNativeArticlePresentation(t *testing.T) {
	var rows []map[string]json.RawMessage
	const article = `[{"id":"guide1","revision":9,"round":3,"body":"**Hello** [Home](https://example.com) <script>bad()</script>","runs":[{"text":"forged"}]}]`
	if err := json.Unmarshal([]byte(article), &rows); err != nil {
		t.Fatal(err)
	}
	got, err := nativeArticle("guide1", rows)
	if err != nil || len(got) != 1 || string(got[0]["revision"]) != "9" || string(got[0]["round"]) != "3" {
		t.Fatal(got, err)
	}
	var runs []plantext.Run
	if err := json.Unmarshal(got[0]["runs"], &runs); err != nil {
		t.Fatal(err)
	}
	bold, link := false, false
	for _, r := range runs {
		bold = bold || r.Bold && r.Text == "Hello"
		link = link || r.Link == "https://example.com"
		if strings.Contains(r.Text, "forged") || strings.Contains(r.Text, "bad()") {
			t.Fatal(r)
		}
	}
	if !bold || !link {
		t.Fatal(runs)
	}
	if _, err = nativeArticle("other", rows); err == nil {
		t.Fatal("mismatched article")
	}
	if _, err = nativeArticle("guide1", append(rows, rows...)); err == nil {
		t.Fatal("ambiguous article")
	}
	if empty, err := nativeArticle("guide1", nil); empty == nil || len(empty) != 0 || err != nil {
		t.Fatal("withdrawn article")
	}
}

func TestNativeArticleRequiresReadableBody(t *testing.T) {
	for _, src := range []string{"  ", "<script>ignored()</script>", "![image](https://example.invalid/photo)"} {
		body, _ := json.Marshal(src)
		item := map[string]json.RawMessage{"id": json.RawMessage(`"test"`), "body": body}
		got, err := nativeArticle("test", []map[string]json.RawMessage{item})
		if err != nil || got == nil || len(got) != 0 {
			t.Errorf("unreadable article %q must not reach the read receipt path", src)
		}
	}
}

func TestNativeArticleAlternateLanguage(t *testing.T) {
	for _, tc := range []struct {
		body        string
		haveEnglish bool
	}{{"**Maintenance** <script>unsafe()</script>", true}, {"  ", false}, {"<script>unsafe()</script>", false}} {
		alt, _ := json.Marshal(tc.body)
		item := map[string]json.RawMessage{
			"id":      json.RawMessage("\"article\""),
			"body":    json.RawMessage("\"维护\""),
			"body_en": alt,
			"runs_en": json.RawMessage("[{\"text\":\"forged\"}]"),
		}
		result, err := nativeArticle("article", []map[string]json.RawMessage{item})
		if err != nil {
			t.Fatal(err)
		}
		en, exists := result[0]["runs_en"]
		if exists != tc.haveEnglish || !strings.Contains(string(result[0]["runs"]), "维护") {
			t.Fatal("unexpected language fallback")
		}
		if exists && (!strings.Contains(string(en), "Maintenance") || strings.Contains(string(en), "forged") || strings.Contains(string(en), "unsafe")) {
			t.Fatal("unexpected translated runs", string(en))
		}
	}
}
