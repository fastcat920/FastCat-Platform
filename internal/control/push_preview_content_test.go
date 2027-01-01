package control

import (
	"strings"
	"testing"
)

func TestChatPushContentBoundaries(t *testing.T) {
	for _, body := range []string{"", "  ", "123456", "请看 https://example.invalid", "a@b.invalid", "密 码 abc", "OTP 123", "IP 127.0.0.1", "hello\u202e", strings.Repeat("猫", 120) + "password"} {
		if chatAlert("zh", false, true, false, "name", body) != nil {
			t.Error("a sensitive message would be previewed")
		}
	}
	for _, v := range []struct {
		staff, member, image          bool
		lang, name, text, title, body string
	}{
		{false, false, true, "zh", "", "private caption", "访客", "[图片]"},
		{true, true, true, "en", "Alice", "", "Alice", "[Image]"},
		{false, true, false, "zh", "sample@example.invalid", "普通\n\t文本", "会员", "普通 文本"},
		{false, false, false, "en", "", "👋", "Visitor", "👋"},
		{false, false, false, "zh", "", "人工客服 验证码 123456", "访客", "请求人工接待"},
		{true, true, false, "zh", strings.Repeat("长", 48), "好的", strings.Repeat("长", 31) + "…", "好的"},
	} {
		alert := chatAlert(v.lang, v.staff, v.member, v.image, v.name, v.text)
		if alert == nil || alert.Title != v.title || alert.Body != v.body {
			t.Errorf("unexpected alert %+v", alert)
		}
	}
}
