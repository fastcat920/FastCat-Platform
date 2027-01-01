//go:build web

package control_test

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	webui "fastcat.local/platform/apps/web"
	"fastcat.local/platform/sdk/remote"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"
)

// Keep the scope assertions on an isolated schema. A production-sized batch
// must never change an account outside the submitted page.
func TestAdminJourneysBrowser(t *testing.T) {
	if os.Getenv("FCP_ADMIN_FLOW_BROWSER") != "1" {
		t.Skip("run tools/test-web.sh")
	}
	f := newFixture(t, time.Minute)
	f.staffAccount(t, "journeys", "manager")
	pub, key, _ := ed25519.GenerateKey(nil)
	file := t.TempDir() + "/discovery.key"
	must(t, os.WriteFile(file, []byte(base64.StdEncoding.EncodeToString(key.Seed())), 0600))
	must(t, f.svc.ConfigureDiscovery(remote.Bootstrap{Deployment: "test-settings", PublicKey: pub, Minimum: 1, URLs: []string{f.server.URL + "/oss/fastcat-v2.json"}}, file))
	f.publish(t, "edge.example.invalid:8443")
	noticeExec(t, f, `UPDATE accounts SET email='pair@example.invalid' WHERE email='device-test@example.invalid';
INSERT INTO accounts(id,email,secret,plan_id,expires) SELECT 'audit-sample-'||i,(CASE WHEN i=1 THEN 'xpair' ELSE 'other' END)||'@example.invalid',decode('00','hex'),plan_id,0 FROM accounts CROSS JOIN generate_series(1,2)i WHERE email='pair@example.invalid';
INSERT INTO orders(id,account_id,op_key,request_hash,quote,status,created,expires)
 SELECT 'audit-'||member_no,id,'sample','sample','{"action":"purchase","plan_name":"Test","kind":"first","months":1,"payable":100,"final":100}'::jsonb,'cancelled',extract(epoch from now())::bigint,extract(epoch from now())::bigint+100 FROM accounts WHERE email IN ('pair@example.invalid','xpair@example.invalid','other@example.invalid');
INSERT INTO withdrawals(id,account_id,op_key,request_hash,amount,method,destination,status,created)
SELECT 'old-1',id,'old','old',3200,'manual','100000','approved',1 FROM accounts WHERE email='pair@example.invalid';
INSERT INTO access_groups(id,name) VALUES('test-rights','测试权限');
INSERT INTO account_access SELECT id,'test-rights' FROM accounts WHERE email='pair@example.invalid';
INSERT INTO access_plans SELECT 'test-rights',plan_id FROM accounts WHERE email='pair@example.invalid';
INSERT INTO access_lines SELECT 'test-rights',line_id FROM plan_lines WHERE plan_id=(SELECT plan_id FROM accounts WHERE email='pair@example.invalid');
UPDATE orders SET status='paid',paid=created,payment_ref='internal-manual-1' WHERE account_id=(SELECT id FROM accounts WHERE email='pair@example.invalid');
INSERT INTO refunds(reference,order_id,amount,created,state) SELECT 'proof',id,50,created,'review' FROM orders WHERE payment_ref='internal-manual-1';
INSERT INTO accounts(id,email,secret,plan_id,expires)
SELECT 'batch-'||i,'samplebatch-'||i||'@example.invalid',decode('00','hex'),'test',0 FROM generate_series(1,101)i;
`)
	noticeExec(t, f, `UPDATE backup_settings SET config='{"at":"03:00","enabled":true,"targets":["remote:offline"],"keep":3,"days":30}';
INSERT INTO backups(id,created,source,status) VALUES('time-zone-check',1735689600,'自动','failed')`)
	must(t, f.svc.TrackJob(t.Context(), "账户维护", 60, func() error { return nil }))
	webui.Register(f.server.Config.Handler.(*http.ServeMux))
	ctx, cancel := context.WithTimeout(t.Context(), 115*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "test/admin-journeys.mjs", f.server.URL)
	cmd.Dir = "../../apps/web"
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	must(t, err)
	noticeCount(t, f, "SELECT count(*) FROM accounts WHERE suspended AND email LIKE 'samplebatch-%'", 1)
	noticeCount(t, f, "SELECT count(*) FROM accounts WHERE suspended AND deleted_at=0", 1)
	noticeCount(t, f, "SELECT count(*) FROM accounts WHERE suspended AND deleted_at>0 AND closed_at>0", 1)
	noticeCount(t, f, "SELECT count(*) FROM devices", 0)
	noticeCount(t, f, "SELECT count(*) FROM orders", 3)
}
