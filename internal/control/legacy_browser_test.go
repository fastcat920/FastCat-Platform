//go:build web

package control_test

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"

	"fastcat.local/platform/api"
	webui "fastcat.local/platform/apps/web"
)

func TestLegacyRemovalBrowser(t *testing.T) {
	if os.Getenv("FCP_MACHINE_BROWSER") != "1" {
		t.Skip("run tools/test-machines.sh")
	}
	f := machineLab(t)
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
	machineHost(t, f, "new-host")
	f.publish(t, "exit.example.invalid:30501")
	// The original test removes both legacy paths. An active subscriber must
	// retain an enabled route throughout the retirement.
	f.backupLine(t, "test")
	f.staffAccount(t, "retireops", "ops")
	_, e := f.db.Exec(ctx, `INSERT INTO agents(id,scope,secret_hash) VALUES('front-01','front','');
 INSERT INTO lines(id,name,address,server_name,agent_id)
 VALUES('front-01','香港专线 1','entry.example.invalid:40501','example.com','exit');
 INSERT INTO plan_lines VALUES('test','front-01');
 INSERT INTO line_paths VALUES('front-01','hk');
 INSERT INTO path_hops(line_id,agent_id,pos,revision) VALUES('front-01','front-01',0,1),('front-01','exit',1,1);
 INSERT INTO revisions(agent_id,rev,spec) VALUES('front-01',1,'{"role":"front","listen":"0.0.0.0:40501"}'),('exit',1,'{"role":"exit","listen":"0.0.0.0:30501"}');
 INSERT INTO agent_status(agent_id,desired,applied,healthy,seen,reason) VALUES('front-01',1,1,true,now(),'ok'),('exit',1,1,true,now(),'ok')`)
	must(t, e)
	asset := addAsset(t, f.admin, "host", "legacy-host", "192.0.2.17")
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/cloud/link", api.ResourceLink{ID: asset.ID, Agent: "front-01", Revision: asset.Revision}, nil))
	webui.Register(f.server.Config.Handler.(*http.ServeMux))
	cmd := exec.CommandContext(ctx, "node", "test/legacy-removal.mjs", f.server.URL)
	cmd.Dir = "../../apps/web"
	out, e := cmd.CombinedOutput()
	t.Logf("%s", out)
	must(t, e)
	var ok bool
	must(t, f.db.QueryRow(ctx, `SELECT (SELECT count(*) FROM agents WHERE retired_at IS NOT NULL)=2
 AND (SELECT count(*) FROM lines WHERE retired_at IS NOT NULL)=2 AND EXISTS(SELECT FROM agents WHERE id='new-host' AND enabled)
 AND EXISTS(SELECT FROM resource_jobs WHERE agent_id IS NULL AND state='active' AND spec->>'name'='legacy-host')
 AND (SELECT count(*) FROM audit_events WHERE action LIKE '%/{id}/remove' AND outcome='ok')=4`).Scan(&ok))
	expect(t, ok, "wrong deletion or audit scope")
}
