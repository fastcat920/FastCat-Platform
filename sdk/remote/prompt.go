package remote

import "strings"

// PromptPolicy extends panel releases for Android and the Apple store channels.
// It deliberately has no installer, relaunch, VPN or desktop proof fields.
type PromptPolicy struct {
	Title         string `json:"title,omitempty"`
	Mode          string `json:"mode"`
	Ignore        bool   `json:"ignore"`
	ReminderHours int    `json:"reminder_hours"`
	Notify        bool   `json:"notify"`
	Background    bool   `json:"background,omitempty"`
	AutoPause     bool   `json:"auto_pause,omitempty"`
	MinSamples    int    `json:"min_samples,omitempty"`
	AutoRollout   bool   `json:"auto_rollout,omitempty"`
}

func (p *PromptPolicy) valid(platform string) bool {
	if p == nil {
		return true
	}
	if DirectDesktop(platform) || (p.Mode != "normal" && p.Mode != "recommended") || len(p.Title) > 240 || strings.ContainsAny(p.Title, "\r\n") || p.ReminderHours < 1 || p.ReminderHours > 720 {
		return false
	}
	if platform != "android" {
		return !p.Background && !p.AutoPause && !p.AutoRollout && p.MinSamples == 0
	}
	if !p.AutoPause {
		return !p.AutoRollout && p.MinSamples == 0
	}
	return p.MinSamples >= 10 && p.MinSamples <= 1000000
}

func (r Release) NotificationsEnabled() bool {
	if r.Desktop != nil {
		return r.Desktop.Notify
	}
	return r.Prompt == nil || r.Prompt.Notify
}

func (u Update) Reminder() (hours int, ignore bool) {
	if u.Desktop != nil {
		return u.Desktop.ReminderHours, u.Desktop.Ignore
	}
	if u.Prompt != nil {
		return u.Prompt.ReminderHours, u.Prompt.Ignore
	}
	return 24, true
}
