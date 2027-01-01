package control_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
	"fastcat.local/platform/sdk/client"
)

// Exercise both queue implementations through signed HTTP requests. The
// transport records the APNs body locally and cannot contact Apple.
func TestChatPushPreview(t *testing.T) {
	for _, mode := range []string{"legacy", "unified"} {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t, time.Minute)
			ctx := t.Context()
			mock := testPushConfig(t, f)
			member := f.device(t)
			_, err := member.Login(ctx, mail, pass, "mobile")
			must(t, err)
			desk, _ := f.staffAccount(t, "Rita", "support")
			for _, ch := range []string{"staff_apns", "user_apns"} {
				must(t, f.admin.Do(ctx, "POST", pushBase+ch+"/save", pushInput(0, appleKey(t)), nil))
			}
			must(t, desk.Do(ctx, "POST", "/v1/admin/support/duty", pushData{"mode": "on", "capacity": 3}, nil))
			var thread api.Thread
			must(t, member.Do(ctx, "POST", "/v1/support/open", nil, &thread))
			send := func(fromStaff bool, key, text string) {
				t.Helper()
				actor, path := member, "/v1/support/send"
				if fromStaff {
					actor, path = desk, "/v1/admin/support/send"
				}
				must(t, actor.Do(ctx, "POST", path, api.ChatPost{Thread: thread.ID, Key: key, Text: text}, nil))
			}
			send(false, "start", "start")
			must(t, desk.Do(ctx, "POST", "/v1/admin/support/"+thread.ID+"/claim", nil, nil))
			now := time.Now().Unix() + 2
			noticeDrain(t, f, now)
			if mode == "unified" {
				for _, kind := range []string{"support.reply", "desk.message"} {
					must(t, f.admin.Do(ctx, "POST", "/v1/admin/notifications/rule", pushData{"kind": kind, "rule": pushData{"channels": []string{"push"}, "enabled": true, "mode": "parallel"}}, nil))
				}
			}
			const deskPath = "/v1/admin/support/push/"
			const userPath = "/v1/account/notifications/push/"
			for path, c := range map[string]client.Client{deskPath: desk, userPath: member} {
				var cap api.PushStatus
				must(t, c.Do(ctx, "GET", path+"status", nil, &cap))
				expect(t, cap.ChatPreviewSupported && cap.Configured["apns"] && cap.APNsTopic == "com.example.support", "missing iOS channel information")
			}
			staffReg := api.PushRegistration{DeviceID: "preview-staff-iphone", Provider: "apns", Enabled: true, Token: strings.Repeat("ac", 32), Environment: "sandbox", ChatPreview: true}
			userReg := api.PushRegistration{DeviceID: "preview-user-iphone", Provider: "apns", Enabled: true, Token: strings.Repeat("db", 32), Environment: "sandbox", Platform: "ios", ChatPreview: true}
			other := userReg
			other.Platform = "tvos"
			expect(t, member.Do(ctx, "POST", userPath+"register", other, nil) != nil, "allowed a TV chat preview")
			must(t, desk.Do(ctx, "POST", deskPath+"register", staffReg, nil))
			must(t, member.Do(ctx, "POST", userPath+"register", userReg, nil))
			delivered := 0
			receive := func(kind, title, body string) {
				t.Helper()
				if mode == "unified" {
					kind = "notification"
					noticeDrain(t, f, now+1)
				} else {
					ok, err := control.ProcessOnePush(f.svc, ctx)
					must(t, err)
					expect(t, ok, "missing legacy delivery")
				}
				delivered++
				expect(t, len(mock.payloads) == delivered, "expected one alert, got %d", len(mock.payloads)-delivered+1)
				raw := mock.payloads[delivered-1]
				var event struct {
					Type    string
					Support bool
					Aps     struct{ Alert struct{ Title, Body string } }
				}
				must(t, json.Unmarshal([]byte(raw), &event))
				expect(t, event.Type == kind && event.Support, "lost chat routing")
				expect(t, !strings.Contains(raw, mail) && !strings.Contains(raw, "983133") && !strings.Contains(raw, "must stay hidden"), "sensitive payload")
				if title != "" {
					expect(t, event.Aps.Alert.Title == title && event.Aps.Alert.Body == body, "unexpected chat title or body: %+v", event.Aps.Alert)
					expect(t, strings.Count(raw, body) == 1, "duplicated content outside aps.alert")
				} else {
					expect(t, event.Aps.Alert.Body != "" && event.Aps.Alert.Title != "Rita" && event.Aps.Alert.Title != "device-test", "expected generic alert")
				}
			}
			send(false, "q1", "网络有些慢\n 能帮忙看看吗？")
			receive("conversation.message", "device-test", "网络有些慢 能帮忙看看吗？")
			send(true, "r1", "可以，请稍等 😊")
			receive("support.reply", "Rita", "可以，请稍等 😊")
			send(false, "q2", "验证码 983133")
			receive("conversation.message", "", "")
			// A queued job must survive re-registration and honor a subsequent opt-out.
			send(false, "q3", "must stay hidden")
			staffReg.ChatPreview = false
			must(t, desk.Do(ctx, "POST", deskPath+"register", staffReg, nil))
			receive("conversation.message", "", "")
			send(true, "r2", strings.Repeat("猫", 95))
			receive("support.reply", "Rita", strings.Repeat("猫", 79)+"…")
			expect(t, utf8.ValidString(mock.payloads[delivered-1]), "invalid UTF-8")
			userReg.ChatPreview = false
			must(t, member.Do(ctx, "POST", userPath+"register", userReg, nil))
			send(true, "r3", "must stay hidden")
			receive("support.reply", "", "")
			staffReg.ChatPreview = true
			must(t, desk.Do(ctx, "POST", deskPath+"register", staffReg, nil))
			noticeExec(t, f, "UPDATE notification_duty SET capabilities='{}'")
			send(false, "q4", "能再试一次吗？")
			receive("conversation.message", "会员", "能再试一次吗？")
			// A second installation keeps its own choice even for the same seat.
			hidden := staffReg
			hidden.Token = strings.Repeat("ea", 32)
			hidden.DeviceID = "second-staff-iphone"
			hidden.ChatPreview = false
			must(t, desk.Do(ctx, "POST", deskPath+"register", hidden, nil))
			send(false, "q5", "多设备预览")
			if mode == "unified" {
				noticeDrain(t, f, now+1)
			} else {
				for range 2 {
					ok, err := control.ProcessOnePush(f.svc, ctx)
					must(t, err)
					expect(t, ok, "missing installation")
				}
			}
			expect(t, len(mock.payloads) == delivered+2 && strings.Count(strings.Join(mock.payloads[delivered:], ""), "多设备预览") == 1, "per-device preview choice lost")
			// Moving a conversation must invalidate queued alerts for the previous agent.
			otherDesk, agent := f.staffAccount(t, "Mia", "support")
			must(t, otherDesk.Do(ctx, "POST", "/v1/admin/support/duty", pushData{"mode": "on", "capacity": 2}, nil))
			send(false, "q6", "must stay hidden")
			if mode == "unified" {
				_, err = f.svc.ExpandOneNotice(ctx, now+1)
				must(t, err)
			}
			noticeExec(t, f, "UPDATE support_threads SET assigned=$1 WHERE id=$2", agent.ID, thread.ID)
			if mode == "unified" {
				noticeDrain(t, f, now+1)
			} else {
				for range 2 {
					_, err = control.ProcessOnePush(f.svc, ctx)
					must(t, err)
				}
			}
			expect(t, len(mock.payloads) == delivered+2, "alert delivered after reassignment")
			noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE fields::text LIKE '%网络有些慢%'", 0)
			noticeCount(t, f, "SELECT count(*) FROM notification_messages WHERE body LIKE '%网络有些慢%'", 0)
		})
	}
}
