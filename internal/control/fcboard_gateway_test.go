package control_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
)

const testDG = "dg_abcdefgh0123456789abcdef000000001234567898765432101234567800000000"
const testDGSub = "sub_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
const testDGLegacy = "dev_000000000000000000000099"

func testDGHash(key []byte, scope, value string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(scope))
	mac.Write([]byte{0})
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}
func dgSnapshot(t *testing.T, f *fixture) control.FCBoardSnapshot {
	t.Helper()
	x, _ := fcMeterSnapshot(t)
	f.svc.FCBoard.GatewayKey = secureRandom(40)
	k := f.svc.FCBoard.GatewayKey
	limit := 1
	x.Sessions = []control.FCBoardSession{}
	x.Gateway = &control.FCBoardGateway{
		Users: []control.FCGatewayUser{{User: 123, UUID: x.Users[0].UUID, Devices: 0, Override: &limit}},
		Devices: []control.FCGatewayDevice{
			{User: 123, ID: testDGLegacy, Hash: testDGHash(k, "device", "mobile-id"), Status: "active", Created: x.Captured - 1500, Seen: x.Captured - 10, Name: "Example iPhone", Platform: "ios", Version: "3.9.0", OS: "18"},
			{User: 123, ID: "dev_removed", Hash: testDGHash(k, "device", "removed-id"), Status: "revoked", Created: x.Captured - 100, Seen: x.Captured - 40, Removed: x.Captured - 20, Platform: "ios"},
		},
		Sessions: []control.FCGatewaySession{
			{User: 123, Device: testDGLegacy, Digest: testDGHash(k, "session", testDG), Sub: testDGHash(k, "subscribe", testDGSub), Status: "active", Expires: x.Captured + 900},
			{User: 123, Device: "dev_removed", Digest: testDGHash(k, "session", "old-revoked"), Sub: testDGHash(k, "subscribe", "sub-revoked"), Status: "active", Expires: x.Captured + 3600},
		},
	}
	return x
}
func dgLogin(t *testing.T, f *fixture, device string, password string) (int, string) {
	t.Helper()
	raw, e := json.Marshal(map[string]any{"device_id": device, "device_name": "demo", "email": migratedUser(123).Email,
		"password": password, "platform": "tvos", "app_version": "3.9.0", "os_version": "18", "build_number": "42", "device_info": map[string]any{}})
	must(t, e)
	resp, e := f.server.Client().Post(f.server.URL+"/api/v1/passport/auth/login", "application/json", bytes.NewReader(raw))
	must(t, e)
	defer resp.Body.Close()
	var out struct {
		Data struct {
			Auth  string `json:"auth_data"`
			Token string `json:"token"`
		} `json:"data"`
		Code string `json:"code"`
	}
	data, e := io.ReadAll(resp.Body)
	must(t, e)
	must(t, json.Unmarshal(data, &out))
	if resp.StatusCode == 200 && (out.Data.Token != out.Data.Auth || !strings.HasPrefix(out.Data.Auth, "Bearer dg_")) {
		t.Fatal("gateway response")
	}
	if resp.StatusCode == 409 && out.Code != "DEVICE_LIMIT_EXCEEDED" {
		t.Fatal("missing slot message")
	}
	return resp.StatusCode, out.Data.Auth
}
func TestFCBoardGatewayUpgrade(t *testing.T) {
	f := migrationFixture(t)
	x := dgSnapshot(t, f)
	ctx := t.Context()
	r, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	if r.DeviceRows != 2 || r.DeviceSlots != 1 || r.Dropped != 1 || r.DeviceOverrides != 1 {
		t.Fatal(r)
	}
	php, e := exec.LookPath("php")
	must(t, e)
	script, e := filepath.Abs("../../tools/fcboard/render.php")
	must(t, e)
	f.svc.FCBoard.Renderer = &control.FCBoardRenderer{PHP: php, Script: script, KeyID: "lab", Key: secureRandom(32), Slots: make(chan struct{}, 2)}
	path := "client/subscribe?flag=fastcat-v1&token=" + testDGSub
	ua := "FastCat/3.9.0 platform/iOS"
	if st, _ := fcRequest(t, f, "GET", path, "", ua); st != 200 {
		t.Fatal("old gateway subscription", st)
	}
	if st, _ := fcRequest(t, f, "GET", "user/info", testDGSub, ""); st != 401 {
		t.Fatal("sub became account token")
	}
	if st, b := fcRequest(t, f, "POST", "user/devices/heartbeat", "Bearer "+testDG, ""); st != 200 || !bytes.Contains(b, []byte(`"is_online":true`)) {
		t.Fatal("heartbeat", st)
	}
	if st, b := fcRequest(t, f, "GET", "user/devices", testDG, ""); st != 200 || !bytes.Contains(b, []byte(`"active_count":1`)) || !bytes.Contains(b, []byte(testDGLegacy)) || !bytes.Contains(b, []byte(`"status":"revoked"`)) || bytes.Contains(b, []byte("hash")) {
		t.Fatal("roster", st)
	}
	client := f.device(t)
	if _, e = client.Login(ctx, x.Users[0].Email, pass, "New"); !errors.Is(e, api.Error{Code: "device_limit"}) {
		t.Fatal("occupied slot", e)
	}
	if st, _ := dgLogin(t, f, "not-the-same", pass); st != 409 {
		t.Fatal(st)
	}
	if _, e = exchangeFC(client, t, testDGSub); e == nil {
		t.Fatal("subscription exchange")
	}
	out, e := exchangeFC(client, t, "Bearer "+testDG)
	must(t, e)
	if out.Expires != x.Captured+900 || out.Token == "" {
		t.Fatal("session TTL")
	}
	countFC(t, f, "SELECT count(*) FROM active_devices", 1)
	countFC(t, f, "SELECT count(*) FROM sessions WHERE digest LIKE 'fc-dg:%' AND NOT revoked", 0)
	if st, _ := fcRequest(t, f, "GET", path, "", ua); st != 401 {
		t.Fatal("old subscription active")
	}
	if st, _ := fcRequest(t, f, "GET", "user/info", testDG, ""); st != 401 {
		t.Fatal("old login active")
	}
	if _, e = exchangeFC(f.device(t), t, testDG); e == nil {
		t.Fatal("second upgrade")
	}
}
func TestFCBoardGatewayDeviceControl(t *testing.T) {
	f := migrationFixture(t)
	x := dgSnapshot(t, f)
	ctx := t.Context()
	x.Gateway.Users[0].Override = nil
	_, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	if st, _ := dgLogin(t, f, "mobile-id", "invalid"); st != 401 {
		t.Fatal(st)
	}
	st, auth := dgLogin(t, f, "mobile-id", pass)
	if st != 200 {
		t.Fatal("same device", st)
	}
	if st, _ = fcRequest(t, f, "POST", "user/logout", testDG, ""); st != 401 {
		t.Fatal("revoked bearer")
	}
	if st, b := fcRequest(t, f, "GET", "user/devices", auth, ""); st != 200 || !bytes.Contains(b, []byte(`"device_limit":null`)) {
		t.Fatal("unlimited")
	}
	countFC(t, f, "SELECT count(*) FROM active_devices", 1)
	other := f.device(t)
	login, e := other.Login(ctx, x.Users[0].Email, pass, "new")
	must(t, e)
	if st, _ := fcRequest(t, f, "DELETE", "user/devices/"+login.Device, auth, ""); st != 404 {
		t.Fatal("legacy credential could revoke a signed client")
	}
	var list []api.Device
	must(t, other.Do(ctx, "GET", "/v1/devices", nil, &list))
	if len(list) != 2 || list[1].Version != "3.9.0" || list[1].State != "online" {
		t.Fatal("missing gateway device", list)
	}
	must(t, other.Do(ctx, "DELETE", "/v1/devices/"+list[1].ID, nil, nil))
	if st, _ := fcRequest(t, f, "GET", "user/info", auth, ""); st != 401 {
		t.Fatal("gateway still authorized")
	}
	if _, e = exchangeFC(f.device(t), t, auth); e == nil {
		t.Fatal("revoked exchange")
	}
	st, auth = dgLogin(t, f, "mobile-id", pass)
	if st != 200 {
		t.Fatal("return", st)
	}
	if st, _ := fcRequest(t, f, "DELETE", "user/devices/"+testDGLegacy, auth, ""); st != 200 {
		t.Fatal(st)
	}
	countFC(t, f, "SELECT count(*) FROM active_devices", 1)
	countFC(t, f, "SELECT count(*) FROM devices WHERE removed_by='member' AND revoked", 1)
	st, auth = dgLogin(t, f, "another", pass)
	if st != 200 {
		t.Fatal("another", st)
	}
	if st, _ := fcRequest(t, f, "POST", "user/logout", auth, ""); st != 200 {
		t.Fatal(st)
	}
	countFC(t, f, "SELECT count(*) FROM active_devices", 1)
	countFC(t, f, "SELECT count(*) FROM devices WHERE removed_by='logout' AND revoked", 1)
	if st, _ := dgLogin(t, f, "another", pass); st != 200 {
		t.Fatal("relogin", st)
	}
	countFC(t, f, "SELECT count(*) FROM devices WHERE removed_by<>'' AND NOT revoked", 0)
}
func TestFCBoardGatewayInvalid(t *testing.T) {
	f := migrationFixture(t)
	ctx := t.Context()
	for i, mutate := range []func(*control.FCBoardGateway){
		func(g *control.FCBoardGateway) { g.Users[0].UUID = "wrong" },
		func(g *control.FCBoardGateway) { g.Sessions[0].User = 999 },
		func(g *control.FCBoardGateway) { g.Sessions[1].Digest = g.Sessions[0].Digest },
		func(g *control.FCBoardGateway) { g.Sessions[1].Device = g.Sessions[0].Device },
		func(g *control.FCBoardGateway) { g.Devices[1].Status = "active"; g.Devices[1].Removed = 0 },
		func(g *control.FCBoardGateway) { g.Users[0].Override = nil; g.Users[0].Devices = 2 },
		func(g *control.FCBoardGateway) { f.svc.FCBoard.GatewayKey = nil },
	} {
		x := dgSnapshot(t, f)
		mutate(x.Gateway)
		r, e := f.svc.ImportFCBoard(ctx, &x, true)
		if !errors.Is(e, control.ErrFCBoardConflict) || len(r.Issues) == 0 {
			t.Fatal(i, e)
		}
		countFC(t, f, "SELECT count(*) FROM fcboard_users", 0)
	}
	x := dgSnapshot(t, f)
	x.Gateway.Sessions[0].Expires = x.Captured - 1
	r, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	if r.DeviceSlots != 0 || r.Dropped != 2 {
		t.Fatal("stale login")
	}
	countFC(t, f, "SELECT count(*) FROM active_devices", 0)
}
func TestFCBoardGatewaySuspension(t *testing.T) {
	f := migrationFixture(t)
	x := dgSnapshot(t, f)
	ctx := t.Context()
	_, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	_, e = f.db.Exec(ctx, "UPDATE accounts SET suspended=true WHERE id IN(SELECT account_id FROM fcboard_users)")
	must(t, e)
	countFC(t, f, "SELECT count(*) FROM active_devices", 0)
	_, e = f.db.Exec(ctx, "UPDATE accounts SET suspended=false WHERE id IN(SELECT account_id FROM fcboard_users)")
	must(t, e)
	if st, _ := fcRequest(t, f, "GET", "user/info", testDG, ""); st != 401 {
		t.Fatal("reactivation restored old login")
	}
	if st, _ := dgLogin(t, f, "mobile-id", pass); st != 200 {
		t.Fatal(st)
	}
	countFC(t, f, "SELECT count(*) FROM active_devices", 1)
	f.svc.FCBoard.Until = time.Now().Unix()
	if st, _ := fcRequest(t, f, "GET", "user/info", testDG, ""); st != 404 {
		t.Fatal("bridge not closed")
	}
}
func TestFCBoardGatewayAtomicExchange(t *testing.T) {
	f := migrationFixture(t)
	x := dgSnapshot(t, f)
	ctx := t.Context()
	_, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	_, e = f.db.Exec(ctx, `CREATE FUNCTION fcboard_test_interruption() RETURNS trigger LANGUAGE plpgsql AS $$
   BEGIN RAISE EXCEPTION 'synthetic interrupted enrollment'; END $$;
   CREATE TRIGGER fcboard_test_fail BEFORE INSERT ON sessions FOR EACH ROW EXECUTE FUNCTION fcboard_test_interruption();`)
	must(t, e)
	if _, e = exchangeFC(f.device(t), t, testDG); e == nil {
		t.Fatal("fault ignored")
	}
	countFC(t, f, "SELECT count(*) FROM active_devices", 1)
	if st, _ := fcRequest(t, f, "GET", "user/info", testDG, ""); st != 200 {
		t.Fatal("old device not restored", st)
	}
	_, e = f.db.Exec(ctx, "DROP TRIGGER fcboard_test_fail ON sessions")
	must(t, e)
	if _, e = exchangeFC(f.device(t), t, testDG); e != nil {
		t.Fatal(e)
	}
	countFC(t, f, "SELECT count(*) FROM active_devices", 1)
}

func TestFCBoardGatewayIdleCutoff(t *testing.T) {
	ctx := t.Context()
	f := migrationFixture(t)
	x := dgSnapshot(t, f)
	x.Gateway.Devices[0].Created = x.Captured - 45*86400
	x.Gateway.Devices[0].Seen = x.Captured - 31*86400
	report, e := f.svc.ImportFCBoard(ctx, &x, true)
	if !errors.Is(e, control.ErrFCBoardConflict) || len(report.Issues) != 1 || report.Issues[0].Code != "gateway_idle_cleanup_required" {
		t.Fatal("unreconciled old gateway session accepted", e, report.Issues)
	}
	countFC(t, f, "SELECT count(*) FROM fcboard_users", 0)
	x.Gateway.Devices[0].Seen = x.Captured - 29*86400
	_, e = f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	must(t, f.svc.SampleDeviceStats(ctx))
	countFC(t, f, "SELECT count(*) FROM active_devices", 1)
	if st, _ := fcRequest(t, f, "GET", "user/info", testDG, ""); st != 200 {
		t.Fatal("recent session lost", st)
	}
}

func TestFCBoardGatewayHeartbeatContinuity(t *testing.T) {
	f := migrationFixture(t)
	x := dgSnapshot(t, f)
	_, e := f.svc.ImportFCBoard(t.Context(), &x, true)
	must(t, e)
	heartbeat := func(want int, code string) {
		t.Helper()
		st, body := fcRequest(t, f, "POST", "user/devices/heartbeat", "Bearer "+testDG, "")
		if st != want || code != "" && !bytes.Contains(body, []byte(code)) {
			t.Fatalf("heartbeat: got %d, want %d %s", st, want, code)
		}
		if st == 503 && (bytes.Contains(body, []byte("DEVICE_")) || bytes.Contains(body, []byte("重新登录"))) {
			t.Fatal("transient failure rejects login")
		}
	}
	heartbeat(200, "strict")
	for _, tc := range []struct {
		age   int
		state string
	}{{121, "online"}, {300, "online"}, {361, "offline"}} {
		_, e = f.db.Exec(t.Context(), `UPDATE sessions SET presence_at=floor(extract(epoch FROM now()))::bigint-$1 WHERE digest LIKE 'fc-dg:%'`, tc.age)
		must(t, e)
		countFC(t, f, `SELECT count(*) FROM device_summary d JOIN sessions s ON s.device_id=d.id WHERE s.digest LIKE 'fc-dg:%' AND d.device_state=$1 AND d.session_state='active'`, 1, tc.state)
	}
	heartbeat(200, "is_online")
	// Each fixture uses its own temporary PostgreSQL schema.
	for _, table := range []string{"fcboard_sessions", "fcboard_counters", "device_roster"} {
		kind := "TABLE"
		if table == "device_roster" {
			kind = "VIEW"
		}
		_, e = f.db.Exec(t.Context(), "ALTER "+kind+" "+table+" RENAME TO temporarily_unavailable")
		must(t, e)
		heartbeat(503, "")
		if table == "fcboard_sessions" {
			st, _ := fcRequest(t, f, "GET", "client/subscribe?flag=fastcat-v1&token="+testDGSub, "", "")
			if st != 503 {
				t.Fatalf("subscription lookup failure: %d", st)
			}
		}
		_, e = f.db.Exec(t.Context(), "ALTER "+kind+" temporarily_unavailable RENAME TO "+table)
		must(t, e)
		heartbeat(200, "strict")
	}
	_, e = f.db.Exec(t.Context(), "UPDATE fcboard_sessions SET expires=1 WHERE gateway")
	must(t, e)
	heartbeat(401, "DEVICE_SESSION_EXPIRED")
	_, e = f.db.Exec(t.Context(), "UPDATE fcboard_sessions SET revoked=true WHERE gateway")
	must(t, e)
	heartbeat(401, "DEVICE_REVOKED")
}
