package control_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
)

const fcNodeKey = "lab-node-key-synthetic-only"
const fcApplied = "OLDAPPLIED1234567890000000"
const fcNodeQuery = "?node_id=71&node_type=v2node&token=" + fcNodeKey

func fcMeterSnapshot(t *testing.T) (control.FCBoardSnapshot, string) {
	x, credential := fcLoginSnapshot(t)
	now := time.Unix(x.Captured, 0).In(time.FixedZone("Shanghai", 28800))
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
	x.Traffic = &control.FCBoardTraffic{History: []control.FCBoardStat{{User: 123, Up: 200, Down: 10, Rate: 20000, At: today - 86400}},
		Barriers: []control.FCBoardBarrier{{Node: 71, Cut: x.Captured, QueuesEmpty: true, Applied: []control.FCBoardReceipt{{Batch: fcApplied, Fingerprint: api.Hash([]byte(`{"123":[10,1]}`))}}},
			{Node: 72, Cut: x.Captured, QueuesEmpty: true, Applied: []control.FCBoardReceipt{}}}}
	return x, credential
}
func fcNodeFixture(t *testing.T) (*fixture, control.FCBoardSnapshot, string) {
	f := migrationFixture(t)
	x, credential := fcMeterSnapshot(t)
	f.svc.FCBoard.NodeLinks = map[int64]control.FCBoardNodeLink{
		71: {Source: x.Source, TokenHash: api.Hash([]byte(fcNodeKey)), Config: json.RawMessage(`{"protocol":"fcn-v4","server_port":443,"listen_ip":"0.0.0.0","tls":1,"tls_settings":{"cert_mode":"file","server_name":"vpn.invalid"},"base_config":{"pull_interval":45,"push_interval":60}}`)},
		72: {Source: x.Source, TokenHash: api.Hash([]byte(fcNodeKey))}}
	r, e := f.svc.ImportFCBoard(t.Context(), &x, true)
	must(t, e)
	if r.TrafficDays != 1 || r.MeterBarriers != 2 || r.OldReceipts != 1 {
		t.Fatal(r)
	}
	return f, x, credential
}
func TestFCBoardRealNode(t *testing.T) {
	probe := os.Getenv("FCBOARD_NODE_PROBE")
	if probe == "" {
		t.Skip("build the FC-Node client in the isolated workspace")
	}
	f, x, credential := fcNodeFixture(t)
	mux := http.NewServeMux()
	f.svc.Register(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	cmd := exec.CommandContext(t.Context(), probe)
	raw, e := json.Marshal(map[string]string{"host": srv.URL, "key": fcNodeKey, "uuid": x.Users[0].UUID})
	must(t, e)
	cmd.Stdin = bytes.NewReader(raw)
	if e = cmd.Run(); e != nil {
		t.Fatal("FC-Node protocol verification", e)
	}
	countFC(t, f, "SELECT count(*) FROM fcboard_alive WHERE ip_count=1", 1)
	stAlive, recent := fcRequest(t, f, "GET", "server/UniProxy/alivelist"+fcNodeQuery, "", "")
	var online struct {
		Alive map[string]int64 `json:"alive"`
	}
	must(t, json.Unmarshal(recent, &online))
	if stAlive != 200 || len(online.Alive) != 1 || online.Alive["123"] != 1 {
		t.Fatal("node reported presence", stAlive)
	}
	stAlive, recent = fcRequest(t, f, "GET", "server/UniProxy/alivelist"+strings.Replace(fcNodeQuery, "71", "72", 1), "", "")
	if stAlive != 200 || bytes.Contains(recent, []byte(`"123"`)) {
		t.Fatal("presence leaked to another group", stAlive)
	}
	countFC(t, f, "SELECT count(*) FROM fcboard_usage WHERE up=3 AND down=6 AND billed_up=3 AND billed_down=7", 1)
	countFC(t, f, "SELECT count(*) FROM accounts WHERE used=7121", 1)
	status, b := fcRequest(t, f, "GET", "user/info", credential, "")
	if status != 200 || !bytes.Contains(b, []byte(`"u":3003`)) || !bytes.Contains(b, []byte(`"d":4118`)) {
		t.Fatal("directional accounting", status)
	}
	status, b = fcRequest(t, f, "GET", "user/stat/getTrafficLog", credential, "")
	if status != 200 || !bytes.Contains(b, []byte(`"server_rate":1.25`)) {
		t.Fatal("traffic log", status)
	}
	c := f.device(t)
	_, e = c.Login(t.Context(), x.Users[0].Email, pass, "history")
	must(t, e)
	var data struct {
		Used  int64 `json:"used"`
		Quota int64 `json:"quota"`
		Days  []struct {
			Day    string `json:"day"`
			Up     int64  `json:"up"`
			Down   int64  `json:"down"`
			Billed int64  `json:"billed"`
		} `json:"days"`
	}
	must(t, c.Do(t.Context(), "GET", "/v1/account/traffic", nil, &data))
	if len(data.Days) != 2 || data.Used != 7121 || data.Days[0].Billed != 10 || data.Days[1].Billed != 420 {
		t.Fatalf("daily history %+v", data)
	}
}
func fcPushWith(f *fixture, key, body string) int {
	req, e := http.NewRequest("POST", f.server.URL+"/api/v1/server/UniProxy/push"+fcNodeQuery, strings.NewReader(body))
	if e != nil {
		return -1
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Traffic-Batch-ID", key)
	resp, e := f.server.Client().Do(req)
	if e != nil {
		return -1
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}
func TestFCBoardMeterAtomic(t *testing.T) {
	f, _, _ := fcNodeFixture(t)
	legacy := "server/UniProxy/user"
	if st, _ := fcRequest(t, f, "GET", legacy+fcNodeQuery+"x", "", ""); st != 401 {
		t.Fatal("node credential")
	}
	if st, b := fcRequest(t, f, "GET", legacy+strings.Replace(fcNodeQuery, "71", "72", 1), "", ""); st != 200 || bytes.Contains(b, []byte(`"id":123`)) {
		t.Fatal("unauthorized group", st)
	}
	if st, b := fcRequest(t, f, "GET", legacy+fcNodeQuery, "", ""); st != 200 || !bytes.Contains(b, []byte(`"id":123`)) {
		t.Fatal("node admission", st)
	}
	if fcPushWith(f, fcApplied, `{"123":[10,1]}`) != 200 || fcPushWith(f, fcApplied, `{"123":[11,1]}`) != 409 {
		t.Fatal("opening receipt")
	}
	for i, b := range []string{`{"123":[1,0],"999":[70,0]}`, `{"123":[-1,5]}`, `{"123":[1,1],"123":[2,2]}`,
		`{"0123":[5,0]}`, `{"123":[1]}`, `{"123":[1.1,2]}`, `{"123":[9223372036854775807,1]}`} {
		code := fcPushWith(f, fmt.Sprintf("LABINVALID%016d", i), b)
		if code != 409 && code != 400 {
			t.Fatal("malformed", i, code)
		}
	}
	countFC(t, f, "SELECT count(*) FROM fcboard_batches WHERE NOT quarantined", 1)
	countFC(t, f, "SELECT count(*) FROM fcboard_batches WHERE quarantined", 1)
	const batch = "LABCONCURRENT1234567890123"
	const body = `{"123":[40,9]}`
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if code := fcPushWith(f, batch, body); code != 200 {
				t.Errorf("retry %d", code)
			}
		}()
	}
	wg.Wait()
	countFC(t, f, "SELECT count(*) FROM accounts WHERE used=7172", 1)
	countFC(t, f, "SELECT count(*) FROM fcboard_usage", 1)
	if fcPushWith(f, batch, `{"123":[41,9]}`) != 409 {
		t.Fatal("reuse with altered payload")
	}
	if fcPushWith(f, "LABEXHAUST1234567890", `{"123":[1,1000]}`) != 200 {
		t.Fatal("overage")
	}
	if st, b := fcRequest(t, f, "GET", legacy+fcNodeQuery, "", ""); st != 200 || bytes.Contains(b, []byte(`"id":123`)) {
		t.Fatal("exhausted user", st)
	}
	_, e := f.db.Exec(t.Context(), "UPDATE accounts SET used=0,period=period+1 WHERE id IN(SELECT account_id FROM fcboard_users)")
	must(t, e)
	if fcPushWith(f, "LABSTALE123456789012", body) != 409 {
		t.Fatal("stale period")
	}
	countFC(t, f, "SELECT sum(used) FROM accounts WHERE id IN(SELECT account_id FROM fcboard_users)", 0)
	if st, _ := fcRequest(t, f, "GET", legacy+fcNodeQuery, "", ""); st != 200 {
		t.Fatal(st)
	}
	if fcPushWith(f, "LABSTALE123456789012", body) != 409 {
		t.Fatal("refresh must not unlock stale billing")
	}
	countFC(t, f, "SELECT count(*) FROM fcboard_batches WHERE quarantined", 2)
	if fcPushWith(f, "LABNEXT1234567890123", body) != 200 {
		t.Fatal("fresh period")
	}
	countFC(t, f, "SELECT sum(used) FROM accounts WHERE id IN(SELECT account_id FROM fcboard_users)", 61)
}
func TestFCBoardBarrierFailure(t *testing.T) {
	f := migrationFixture(t)
	for _, edit := range []func(*control.FCBoardTraffic){
		func(v *control.FCBoardTraffic) { v.Barriers[0].Pending = 1 },
		func(v *control.FCBoardTraffic) { v.Barriers[0].Unconfirmed = 1 },
		func(v *control.FCBoardTraffic) { v.Barriers[0].Cut-- },
		func(v *control.FCBoardTraffic) { v.Barriers[0].QueuesEmpty = false },
		func(v *control.FCBoardTraffic) { v.Barriers = v.Barriers[:1] },
		func(v *control.FCBoardTraffic) { v.History = append(v.History, v.History[0]) },
	} {
		x, _ := fcMeterSnapshot(t)
		edit(x.Traffic)
		r, e := f.svc.ImportFCBoard(t.Context(), &x, true)
		if e == nil || len(r.Issues) == 0 {
			t.Fatal("ambiguous traffic")
		}
		countFC(t, f, "SELECT count(*) FROM fcboard_batches", 0)
	}
}
