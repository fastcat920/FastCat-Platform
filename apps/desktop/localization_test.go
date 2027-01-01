package main

import (
	"encoding/json"
	"testing"
)

func TestLanguageDefaultsAndFallback(t *testing.T) {
	for _, locale := range []string{"zh", "ZH_cn.UTF-8", "zh-Hant-HK", "zh_TW", "zh-Hans-CN"} {
		if systemEnglish(locale) {
			t.Errorf("%s should default to Chinese", locale)
		}
	}
	for _, locale := range []string{"en_GB", "ja-JP", "C.UTF-8", "de_DE", "zho", ""} {
		if !systemEnglish(locale) {
			t.Errorf("%s should default to English", locale)
		}
	}
	defer useEnglish.Store(useEnglish.Load())
	var b desktopAnnouncement
	if err := json.Unmarshal([]byte(`{"title":"公告","title_en":"News","body":"内容","body_en":" "}`), &b); err != nil {
		t.Fatal(err)
	}
	useEnglish.Store(true)
	if tr("快猫") != "FastCat" || localized(b.Title, b.TitleEN) != "News" || localized(b.Body, b.BodyEN) != "内容" {
		t.Fatal("English or fallback")
	}
	useEnglish.Store(false)
	if tr("快猫") != "快猫" || localized(b.Title, b.TitleEN) != "公告" || tr("FastCatCustom") != "FastCatCustom" {
		t.Fatal("Chinese or unknown label")
	}
}

func TestNotificationSoundState(t *testing.T) {
	h := soundHistory{}
	if h.advance(noticeSound{Cursor: 5, Message: 5}, false) || h.advance(noticeSound{Cursor: 6, Support: 6}, true) ||
		h.advance(noticeSound{Cursor: 6, Support: 6}, false) || !h.advance(noticeSound{Cursor: 7, Message: 7}, true) ||
		h.advance(noticeSound{Cursor: 6, Support: 6}, false) || !h.advance(noticeSound{Cursor: 8, Support: 8}, false) {
		t.Fatal("incorrect foreground notification")
	}
	var v noticeProfile
	if err := json.Unmarshal([]byte(`{"preferences":{"supportSound":false}}`), &v); err != nil {
		t.Fatal(err)
	}
	if !soundEnabled(v.Prefs.MessageSound) || soundEnabled(v.Prefs.SupportSound) {
		t.Fatal("independent sound defaults")
	}
}
