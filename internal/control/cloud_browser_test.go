//go:build web

package control_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"

	webui "fastcat.local/platform/apps/web"
)

func TestCloudDeskBrowser(t *testing.T) {
	if os.Getenv("FCP_CLOUD_BROWSER") != "1" {
		t.Skip("run tools/test-web.sh")
	}
	mockCloud(t)
	f := newFixture(t, time.Minute)
	f.staffAccount(t, "cloudmanager", "manager")
	// Only local samples, with no DNS/TLS checks against a live certificate.
	now := time.Now().Unix()
	saveCloudFixture(t, f, fmt.Sprintf(`{"schema":2,"accounts":[],"targets":[],"versions":[],"publications":[],"settings":{"mode":"plain"},"events":[],"rates":[],"certificates":[{"id":9,"domain":"edge.example.net","expires":%d,"checked_at":%d,"channel_id":1}]}`, now+13*86400, now))
	must(t, f.svc.ScanCertNotices(t.Context(), now))
	f.publish(t, "edge.example.net:2755")
	// Isolated observations, with no live polling worker replacing the samples.
	_, seedErr := f.db.Exec(t.Context(), `INSERT INTO operation_alerts(id,kind,object,level,opened) VALUES ('test-alert','agent','h3','critical',100);
INSERT INTO notification_incidents(source,kind,subject,name,resource,opened,raised,observed) VALUES ('network','ops.server','h3','测试主机 A','h3',99,110,120),('network','ops.entry','n4','节点异常 B','n4',101,110,120);
INSERT INTO audit_events(id,actor,role,action,target,outcome,task) VALUES ('batch-ci','operator','manager','POST /v1/admin/cloud-desk/{id}','gtm-action','ok','{"state":"partial","account":1,"steps":[{"name":"第一步检查","state":"confirmed"},{"name":"后续变更","state":"stopped"}]}');`)
	must(t, seedErr)
	ctx, cancel := context.WithTimeout(t.Context(), 140*time.Second)
	defer cancel()
	webui.Register(f.server.Config.Handler.(*http.ServeMux))
	cmd := exec.CommandContext(ctx, "node", "test/cloud.mjs", f.server.URL)
	cmd.Dir = "../../apps/web"
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	must(t, err)
}
