//go:build web

package control_test

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"

	webui "fastcat.local/platform/apps/web"
)

func TestNotificationBrowser(t *testing.T) {
	if os.Getenv("FCP_NOTIFICATION_BROWSER") != "1" {
		t.Skip("run tools/test-web.sh")
	}
	flag := mockCloud(t)
	f := newFixture(t, time.Minute)
	testPushConfig(t, f)
	f.staffAccount(t, "notifyadmin", "manager")
	webui.Register(f.server.Config.Handler.(*http.ServeMux))
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	done := make(chan struct{})
	go func() { defer close(done); f.svc.RunCloudMonitoring(ctx) }()
	notifyDone := make(chan struct{})
	go func() { defer close(notifyDone); f.svc.RunNotifications(ctx) }()
	defer func() { cancel(); <-notifyDone }()
	defer func() { cancel(); <-done }()
	cmd := exec.CommandContext(ctx, "node", "test/notifications.mjs", f.server.URL, flag)
	cmd.Dir = "../../apps/web"
	out, e := cmd.CombinedOutput()
	t.Logf("%s", out)
	must(t, e)
}
