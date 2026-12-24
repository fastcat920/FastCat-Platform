package client

import (
	"context"

	"fastcat.local/platform/api"
)

// SupportPush uses the existing signed session. The host app supplies its own
// installation ID and native APNs/FCM token; only the server owns signing keys.
type SupportPush struct {
	Client Client
	Staff  bool
}

func (p SupportPush) request(ctx context.Context, path string, input any) (api.PushStatus, error) {
	prefix := "/v1/support/push/"
	if p.Staff {
		prefix = "/v1/admin/support/push/"
	}
	method := "POST"
	if path == "status" {
		method = "GET"
	}
	var result api.PushStatus
	err := p.Client.Do(ctx, method, prefix+path, input, &result)
	return result, err
}
func (p SupportPush) Register(ctx context.Context, v api.PushRegistration) (api.PushStatus, error) {
	return p.request(ctx, "register", v)
}
func (p SupportPush) Status(ctx context.Context) (api.PushStatus, error) {
	return p.request(ctx, "status", nil)
}
func (p SupportPush) Presence(ctx context.Context, v api.PushPresence) (api.PushStatus, error) {
	return p.request(ctx, "presence", v)
}
func (p SupportPush) Unregister(ctx context.Context, device string) (api.PushStatus, error) {
	return p.request(ctx, "unregister", map[string]string{"device_id": device})
}
