package remote

import "testing"

func TestPromptPolicyValidation(t *testing.T) {
	p := PromptPolicy{Mode: "recommended", ReminderHours: 6}
	for _, platform := range []string{"ios", "macos-store", "tvos", "android"} {
		if !p.valid(platform) {
			t.Errorf("expected reminder on %s", platform)
		}
	}
	for _, platform := range []string{"macos", "windows", "linux"} {
		if p.valid(platform) {
			t.Errorf("accepted mobile settings on %s", platform)
		}
	}
	for _, bad := range []PromptPolicy{
		{Mode: "normal", ReminderHours: 0},
		{Mode: "normal", ReminderHours: 721},
		{Mode: "silent", ReminderHours: 1},
		{Mode: "normal", ReminderHours: 24, Title: "bad\nvalue"},
		{Mode: "normal", ReminderHours: 24, AutoRollout: true},
		{Mode: "normal", ReminderHours: 24, AutoPause: true, MinSamples: 9},
		{Mode: "normal", ReminderHours: 24, MinSamples: 20},
	} {
		if bad.valid("android") || bad.valid("ios") {
			t.Fatalf("invalid %#v", bad)
		}
	}
	p.AutoPause = true
	p.MinSamples = 20
	p.AutoRollout = true
	p.Background = true
	if !p.valid("android") || p.valid("ios") || p.valid("tvos") || p.valid("macos-store") {
		t.Fatal("invalid APK policy scope")
	}
}
