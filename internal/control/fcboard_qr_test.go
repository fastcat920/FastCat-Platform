package control_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type fcQRResult struct {
	ID       string `json:"id"`
	Poll     string `json:"poll_token"`
	Data     string `json:"qr_data"`
	State    string `json:"status"`
	Delivery string `json:"delivery_id"`
	Login    struct {
		Auth string `json:"auth_data"`
	} `json:"login"`
}

const fcQRRoute = "auth/qr/sessions"

func fcQRCall(t *testing.T, f *fixture, route, method, auth string, body any, status int) fcQRResult {
	t.Helper()
	raw, e := json.Marshal(body)
	must(t, e)
	req, e := http.NewRequestWithContext(t.Context(), method, f.server.URL+"/api/v1/"+route, bytes.NewReader(raw))
	must(t, e)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, e := f.server.Client().Do(req)
	must(t, e)
	defer resp.Body.Close()
	b, e := io.ReadAll(resp.Body)
	must(t, e)
	if resp.StatusCode != status {
		t.Fatalf("%s QR got %d want %d", method, resp.StatusCode, status)
	}
	var answer struct {
		Data fcQRResult `json:"data"`
	}
	if status == 200 {
		must(t, json.Unmarshal(b, &answer))
	}
	return answer.Data
}
func fcQRFixture(t *testing.T, f *fixture, key string, ack bool) (string, string) {
	t.Helper()
	item := fcQRCall(t, f, fcQRRoute, "POST", "", map[string]any{"device_id": key, "device_name": "Apple TV", "platform": "tvos", "app_version": "3.9.0", "delivery_ack": ack}, 200)
	if item.Poll == "" || item.Data != "fastcat://login/qr?challenge="+item.ID || strings.Contains(item.Data, item.Poll) {
		t.Fatal("public QR challenge")
	}
	return fcQRRoute + "/" + item.ID, item.Poll
}
func TestFCBoardQRDelivery(t *testing.T) {
	f := migrationFixture(t)
	x := dgSnapshot(t, f)
	x.Gateway.Users[0].Override = nil
	_, e := f.svc.ImportFCBoard(t.Context(), &x, true)
	must(t, e)
	for i, ack := range []bool{true, false} {
		route, token := fcQRFixture(t, f, []string{"tv", "linux"}[i], ack)
		poll := route + "?poll_token=" + token
		fcQRCall(t, f, poll+"x", "GET", "", nil, 404)
		fcQRCall(t, f, route, "POST", testDGSub, nil, 401)
		if fcQRCall(t, f, poll, "GET", "", nil, 200).State != "pending" {
			t.Fatal("pending")
		}
		fcQRCall(t, f, route, "POST", testDG, nil, 200)
		fcQRCall(t, f, route, "POST", testDG, nil, 409)
		countFC(t, f, "SELECT count(*) FROM active_devices", int64(i+1))
		out := fcQRCall(t, f, poll, "GET", "", nil, 200)
		if out.State != "approved" || out.Login.Auth == "" || ack != (out.Delivery != "") {
			t.Fatal("delivery")
		}
		if st, _ := fcRequest(t, f, "GET", "user/info", out.Login.Auth, ""); st != 200 {
			t.Fatal(st)
		}
		if ack {
			if fcQRCall(t, f, poll, "GET", "", nil, 200).Login.Auth != out.Login.Auth {
				t.Fatal("QR retried a second login")
			}
			receipt := map[string]string{"poll_token": token, "delivery_id": "invalid"}
			fcQRCall(t, f, route+"/ack", "POST", "", receipt, 404)
			receipt["delivery_id"] = out.Delivery
			for range 2 {
				fcQRCall(t, f, route+"/ack", "POST", "", receipt, 200)
			}
		}
		consumed := fcQRCall(t, f, poll, "GET", "", nil, 200)
		if consumed.State != "consumed" || consumed.Login.Auth != "" {
			t.Fatal("QR replay")
		}
		countFC(t, f, "SELECT count(*) FROM active_devices", int64(i+2))
	}
}
func TestFCBoardQRCancelLimitRevoke(t *testing.T) {
	f := migrationFixture(t)
	x := dgSnapshot(t, f)
	ctx := t.Context()
	_, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	route, token := fcQRFixture(t, f, "tv", true)
	fcQRCall(t, f, route, "POST", testDG, nil, 409)
	fcQRCall(t, f, route+"?poll_token="+token, "DELETE", "", nil, 200)
	fcQRCall(t, f, route, "POST", testDG, nil, 409)
	route, token = fcQRFixture(t, f, "another", true)
	_, e = f.db.Exec(ctx, "UPDATE fcboard_qr SET expires=0")
	must(t, e)
	fcQRCall(t, f, route+"?poll_token="+token, "GET", "", nil, 410)
	_, e = f.db.Exec(ctx, "UPDATE accounts SET held_devices=2 WHERE id IN(SELECT account_id FROM fcboard_users)")
	must(t, e)
	route, token = fcQRFixture(t, f, "tv", true)
	fcQRCall(t, f, route, "POST", testDG, nil, 200)
	if st, _ := fcRequest(t, f, "POST", "user/logout", testDG, ""); st != 200 {
		t.Fatal(st)
	}
	fcQRCall(t, f, route+"?poll_token="+token, "GET", "", nil, 401)
	countFC(t, f, "SELECT count(*) FROM active_devices", 0)
}
