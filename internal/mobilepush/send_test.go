package mobilepush

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

type mockProvider func(*http.Request) (*http.Response, error)

func (f mockProvider) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func testAPNs(t *testing.T) Config {
	t.Helper()
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := x509.MarshalPKCS8PrivateKey(key)
	if e != nil {
		t.Fatal(e)
	}
	conf, e := Normalize(UserAPNs, Metadata{KeyID: "SAMPLE1234", TeamID: "FCPSAMPLE1", Topic: "com.example.app"}, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})))
	if e != nil {
		t.Fatal(e)
	}
	return conf
}

func TestAPNsProviderErrors(t *testing.T) {
	conf := testAPNs(t)
	for _, tc := range []struct {
		status, proto     int
		reason, want      string
		retire, reachable bool
	}{
		{400, 2, "BadDeviceToken", "BadDeviceToken", true, true},
		{410, 2, "Unregistered", "Unregistered", true, true},
		{400, 2, "DeviceTokenNotForTopic", "DeviceTokenNotForTopic", true, false},
		{429, 2, "BadDeviceToken", "RATE_LIMITED", false, false},
		{502, 2, "Unregistered", "PROVIDER_REJECTED", false, false},
		{403, 2, "InvalidProviderToken", "InvalidProviderToken", false, false},
		{403, 2, "UnknownDeviceID-should-not-leak", "PROVIDER_REJECTED", false, false},
		{302, 2, "", "PROVIDER_REJECTED", false, false},
		{200, 1, "", "CONNECTION_FAILED", false, false},
		{200, 2, "", "ACCEPTED", false, true},
	} {
		t.Run(tc.want, func(t *testing.T) {
			var sender Sender
			count := 0
			sender.Transport = mockProvider(func(r *http.Request) (*http.Response, error) {
				defer r.Body.Close()
				count++
				if r.URL.Host != "api.push.apple.com" {
					t.Fatal("redirect followed")
				}
				return &http.Response{Request: r, StatusCode: tc.status, ProtoMajor: tc.proto,
					Header: http.Header{"Location": {"https://untrusted.invalid/"}, "Retry-After": {"90"}},
					Body:   io.NopCloser(strings.NewReader(`{"reason":"` + tc.reason + `"}`))}, nil
			})
			result := sender.Send(t.Context(), UserAPNs, conf, Message{Token: strings.Repeat("ab", 32), Thread: "example", ID: "42"})
			if result.Code != tc.want || result.Retire != tc.retire || (tc.status == 429 && result.RetryAfter != 90) {
				t.Fatalf("unexpected result %#v", result)
			}
			if probe := sender.Probe(t.Context(), UserAPNs, conf); probe.Accepted != tc.reachable || count != 2 {
				t.Fatalf("unexpected probe %#v", probe)
			}
		})
	}
}

func TestPushValidation(t *testing.T) {
	good := testAPNs(t)
	for _, in := range []Config{
		{Metadata: good.Metadata, Credential: strings.Repeat("x", 20000)},
		{Metadata: good.Metadata, Credential: good.Credential + good.Credential},
		{Metadata: Metadata{Topic: "app"}, Credential: good.Credential},
		{Metadata: Metadata{KeyID: good.KeyID, TeamID: good.TeamID, Topic: "not an app"}, Credential: good.Credential},
	} {
		if _, e := Normalize(StaffAPNs, in.Metadata, in.Credential); e == nil {
			t.Fatal("accepted incomplete APNs config")
		}
	}
	if _, e := Normalize(UserFCM, Metadata{}, good.Credential); e == nil {
		t.Fatal("accepted APNs file as an FCM service account")
	}
	if _, e := Normalize("unknown", good.Metadata, good.Credential); e == nil {
		t.Fatal("unknown channel")
	}
}

func TestSoundAndLocalizedBrand(t *testing.T) {
	conf := testAPNs(t)
	for _, tc := range []struct {
		language, platform, title string
		silent                    bool
	}{
		{"zh", "ios", "快猫", true}, {"en", "ios", "FastCat", false}, {"zh", "macos", "快猫", false}, {"zh", "tvos", "", false},
	} {
		var sender Sender
		sender.Transport = mockProvider(func(r *http.Request) (*http.Response, error) {
			defer r.Body.Close()
			var body struct {
				APS struct {
					Alert struct{ Title string }
					Sound string
					Badge int
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body.APS.Alert.Title != tc.title || (body.APS.Sound == "default") != (!tc.silent && tc.platform != "tvos") || body.APS.Badge != 3 {
				t.Errorf("%+v: %+v", tc, body)
			}
			return &http.Response{Request: r, StatusCode: 200, ProtoMajor: 2, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
		})
		res := sender.Send(t.Context(), UserAPNs, conf, Message{Token: strings.Repeat("ab", 32), Thread: "notifications", ID: "1", Notice: "New", Unread: 3, Language: tc.language, Platform: tc.platform, Silent: tc.silent})
		if !res.Accepted {
			t.Fatalf("%+v", res)
		}
	}
}

func TestFCMSoundPayload(t *testing.T) {
	// Supply an isolated fake bearer, never read a service account or contact Firebase.
	c := Config{Metadata: Metadata{ProjectID: "test"}, Credential: "test"}
	fp := sha256.Sum256([]byte("\x00\x00" + c.Credential))
	s := Sender{cache: map[[32]byte]bearer{fp: {"local", time.Now().Add(time.Minute)}}}
	for _, tc := range []struct {
		silent, support bool
		kind            string
	}{{false, false, "notification"}, {true, false, "notification"}, {true, true, "support.reply"}, {false, true, "support.reply"}} {
		m := Message{Token: "device", Thread: "thread", ID: "14", Unread: 3, Silent: tc.silent, Support: tc.support}
		if !tc.support {
			m.Notice = "New notification"
		}
		s.Transport = mockProvider(func(r *http.Request) (*http.Response, error) {
			var v struct {
				Message struct {
					Data         map[string]string
					Notification any
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
				t.Fatal(err)
			}
			d := v.Message.Data
			if v.Message.Notification != nil || d["type"] != tc.kind || d["unreadCount"] != "3" || d["messageId"] != "14" || d["silent"] != strconv.FormatBool(tc.silent) || d["support"] != strconv.FormatBool(tc.support) {
				t.Fatalf("unexpected FCM message %+v", v)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"name":"test"}`))}, nil
		})
		if result := s.Send(t.Context(), UserFCM, c, m); !result.Accepted {
			t.Fatal(result)
		}
	}
}
