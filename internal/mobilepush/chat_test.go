package mobilepush

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestChatAlertTransportScope(t *testing.T) {
	c := testAPNs(t)
	for _, tc := range []struct {
		channel, platform       string
		support, probe, preview bool
	}{
		{UserAPNs, "ios", true, false, true},
		{StaffAPNs, "", true, false, true},
		{UserAPNs, "ios", false, false, false},
		{StaffAPNs, "", true, true, false},
		{UserAPNs, "tvos", true, false, false},
		{UserAPNs, "macos", true, false, false},
		{UserFCM, "android", true, false, false},
	} {
		m := Message{ID: "12", Thread: "notifications", Token: strings.Repeat("ba", 32), Environment: "sandbox", Notice: "generic", Unread: 2, Silent: true, Platform: tc.platform, Support: tc.support, Chat: &ChatAlert{"Mira", "A brief reply"}}
		saved, err := json.Marshal(m)
		if err != nil || strings.Contains(string(saved), "Mira") || strings.Contains(string(saved), "A brief reply") {
			t.Fatal("serialized a transient preview")
		}
		config := c
		var sender Sender
		if tc.channel == UserFCM {
			config = Config{Metadata: Metadata{ProjectID: "test"}, Credential: "sample"}
			fp := sha256.Sum256([]byte("\x00\x00" + config.Credential))
			sender.cache = map[[32]byte]bearer{fp: {"local", time.Now().Add(time.Minute)}}
		}
		sender.Transport = mockProvider(func(r *http.Request) (*http.Response, error) {
			b, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			data := string(b)
			want := 0
			if tc.preview {
				want = 1
			}
			if strings.Count(data, "Mira") != want || strings.Count(data, "A brief reply") != want {
				t.Fatalf("unexpected preview for %+v", tc)
			}
			if tc.channel != UserFCM {
				var alert struct {
					Type, MessageID, ConversationID string
					Aps                             struct {
						Sound string
						Badge int
						Alert struct{ Title, Body string }
					}
				}
				if json.Unmarshal(b, &alert) != nil || alert.Type != "notification" || alert.ConversationID != "notifications" || alert.MessageID != "12" || alert.Aps.Badge != 2 || alert.Aps.Sound != "" {
					t.Errorf("changed routing, silent preference or badge for %+v", tc)
				}
				if tc.preview && (alert.Aps.Alert.Title != "Mira" || alert.Aps.Alert.Body != "A brief reply") {
					t.Fatal("preview must be in aps.alert")
				}
			}
			reply := ""
			if tc.channel == UserFCM {
				reply = `{"name":"projects/test/messages/mock"}`
			}
			return &http.Response{Request: r, StatusCode: 200, ProtoMajor: 2, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(reply))}, nil
		})
		if res := sender.send(t.Context(), tc.channel, config, m, tc.probe); !res.Accepted {
			t.Fatalf("provider result for %+v: %s", tc, res.Code)
		}
	}
}
