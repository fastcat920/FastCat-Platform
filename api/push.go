package api

// PushRegistration binds an installation to the signed-in support session.
// Support requires a thread. Account registrations use the current user directly.
type PushRegistration struct {
	DeviceID    string `json:"device_id"`
	Platform    string `json:"platform,omitempty"`
	Thread      string `json:"thread,omitempty"`
	Provider    string `json:"provider"`
	Token       string `json:"token"`
	Environment string `json:"environment"`
	Language    string `json:"language"`
	Enabled     bool   `json:"enabled"`
	ChatPreview bool   `json:"chat_preview,omitempty"`
}
type PushPresence struct {
	DeviceID   string `json:"device_id"`
	Thread     string `json:"thread,omitempty"`
	Foreground bool   `json:"foreground"`
}
type PushStatus struct {
	ChatPreviewSupported bool            `json:"chat_preview_supported,omitempty"`
	APNsTopic            string          `json:"apns_topic,omitempty"`
	Configured           map[string]bool `json:"configured"`
	Unread               int             `json:"unread_count"`
}
