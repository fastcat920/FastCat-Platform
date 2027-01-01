package plantext

import (
	"strings"
	"testing"
)

func TestGuideReader(t *testing.T) {
	got := Guide("## 教程\n\n**开始**\n\n- 选项\n\n" + `<div class="step-header other"><span class="step-number">1</span><a href="https://example.org" onclick="bad()">打开</a></div>
<style>hidden</style><script>hidden</script><img src="bad">
<p><span class="align-center"></span><span class="ink-red">重要</span></p>
<a href="javascript:bad()">文字</a>`)
	for _, want := range []string{"<h2>教程</h2>", "<strong>开始</strong>", "<li>选项</li>", `class="step-header"`, `class="step-number"`, `class="ink-red"`, `<p class="align-center">`, `href="https://example.org"`, "<a>文字</a>"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	for _, drop := range []string{"hidden", "bad", "other", "<img", "onclick", "<style", "script"} {
		if strings.Contains(got, drop) {
			t.Errorf("unexpected %s in %s", drop, got)
		}
	}
}

func TestWholeGuide(t *testing.T) {
	for _, src := range []string{
		"<!doctype html><html><body>\n    <h2>步骤</h2>\n    <p>第一步</p>\n</body></html>",
		"&lt;div&gt;&lt;h2&gt;步骤&lt;/h2&gt;&lt;p&gt;第一步&lt;/p&gt;&lt;/div&gt;",
	} {
		got := Guide(src)
		if !strings.Contains(got, "<h2>步骤</h2>") || strings.Contains(got, "<pre>") {
			t.Fatal(got)
		}
		runs := GuideRuns(src)
		if len(runs) < 2 || runs[0].Heading != 2 || runs[1].Text != "第一步" {
			t.Fatal(runs)
		}
	}
	if !strings.Contains(Guide("~~~html\n<div>例子</div>\n~~~"), "&lt;div&gt;") {
		t.Fatal("code example interpreted")
	}
}

func TestInteractiveGuideIsolation(t *testing.T) {
	src := `<div><style>p{color:red}</style><button onclick="show()">详情</button><img src="https://example.org/i"></div>`
	got := GuidePage("</title><script>bad()</script>", src, false)
	if strings.Count(got, "<iframe ") != 1 || !strings.Contains(got, `sandbox="allow-scripts"`) || !strings.Contains(got, "&lt;button") || !strings.Contains(got, "data") {
		t.Fatal("missing sandbox or controls")
	}
	for _, bad := range []string{"<script>", "<button", "allow-same-origin", "allow-top-navigation", "allow-forms", "allow-popups"} {
		if strings.Contains(got, bad) {
			t.Fatal(bad)
		}
	}
	simple := GuidePage("Title", "## 标题\n\n<script>bad()</script>", false)
	if strings.Contains(simple, "bad()") || !strings.Contains(simple, `sandbox=""`) {
		t.Fatal("script in plain guide")
	}
}

func TestTVGuideMedia(t *testing.T) {
	runs := GuideRuns(`<div><img src="https://example.org/test.png" alt="图示"><iframe src="https://example.org/video"></iframe><style>no</style><script>bad</script></div>`)
	var links []string
	for _, r := range runs {
		if r.Link != "" {
			links = append(links, r.Link)
		}
	}
	if len(links) != 2 || links[0] != "https://example.org/test.png" || links[1] != "https://example.org/video" {
		t.Fatal(runs)
	}
}
