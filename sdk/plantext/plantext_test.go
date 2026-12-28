package plantext

import (
	"strings"
	"testing"
)

func plain(runs []Run) string {
	var b strings.Builder
	for _, r := range runs {
		b.WriteString(r.Text)
	}
	return b.String()
}

func TestEditor(t *testing.T) {
	runs := Parse("## 飞跃计划\n\n- **100 GB** 流量\n- <span class=\"ink-red\">*仅限* 两台</span>\n\n3. [使用指南](https://example.org/guide)\n4. 完成")
	if s := plain(runs); s != "飞跃计划\n• 100 GB 流量\n• 仅限 两台\n3. 使用指南\n4. 完成" {
		t.Fatalf("%q %#v", s, runs)
	}
	if runs[0].Heading != 2 || !runs[0].Bold {
		t.Fatal(runs)
	}
	var bold, italic, link bool
	for _, r := range runs {
		switch strings.TrimSpace(r.Text) {
		case "100 GB":
			bold = r.Bold
		case "仅限":
			italic = r.Italic && r.Light == "#cb3434" && r.Dark == "#ff8585"
		case "使用指南":
			link = r.Link == "https://example.org/guide"
		}
	}
	if !bold || !italic || !link {
		t.Fatal(runs)
	}
}

func TestPlainAndLegacy(t *testing.T) {
	for src, want := range map[string]string{
		"": "", "套餐 5G + 10%\n第二行": "套餐 5G + 10%\n第二行",
		"🌍 \\* &amp; < 10":                     "🌍 * & < 10",
		"<p>普通 <strong>文字</strong><br>下一行</p>": "普通 文字\n下一行",
		"第一行  \n第二行":                           "第一行\n第二行",
	} {
		if got := plain(Parse(src)); got != want {
			t.Errorf("%q => %q want %q", src, got, want)
		}
	}
}
func TestRestrictedAttributes(t *testing.T) {
	runs := Parse("<div><script>secret</script><style>body{}</style><img src=x><span class=\"ink-other\" style=\"color:red\">正常</span><a href=\"javascript:alert(1)\">文字</a></div>")
	if plain(runs) != "正常文字" {
		t.Fatal(runs)
	}
	for _, r := range runs {
		if r.Link != "" || r.Light != "" || r.Dark != "" {
			t.Fatal(r)
		}
	}
	for _, s := range []string{"file:///tmp/a", "https://user@domain", "javascript:alert(1)", "//example.org", "data:text/html,abc", "https://", "https://x\\y"} {
		if Link(s) != "" {
			t.Error(s)
		}
	}
}

func TestPlanParagraphAlignment(t *testing.T) {
	runs := Parse(`### <span class="align-center"></span>标题

普通 **文字**

- <span class="align-right"></span><span class="ink-red">套餐</span>
- 默认

<span class="align-center"></span>一行\
二行

<span class="align-bad"></span>末尾`)
	if got := plain(runs); got != "标题\n普通 文字\n• 套餐\n• 默认\n一行\n二行\n末尾" {
		t.Fatalf("%q", got)
	}
	expected := []string{"center", "", "right", "", "center", "center", ""}
	line := 0
	for _, r := range runs {
		if r.Align != expected[line] {
			t.Fatalf("line %d: %+v", line, r)
		}
		line += strings.Count(r.Text, "\n")
	}
}
