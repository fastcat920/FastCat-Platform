package api

type Thread struct {
	Ticket        string `json:"ticket"`
	Topic         string `json:"topic"`
	Urgent        bool   `json:"urgent"`
	ID            string `json:"id"`
	Member        bool   `json:"member"`
	Label         string `json:"label"`
	OwnerID       string `json:"owner_id,omitempty"`
	Owner         string `json:"owner"`
	Assigned      bool   `json:"assigned"`
	Mine          bool   `json:"mine"`
	Closed        bool   `json:"closed"`
	Latest        int64  `json:"latest"`
	Unread        int64  `json:"unread"`
	Seen          int64  `json:"seen"`
	PeerSeen      int64  `json:"peer_seen"`
	DiagnoseUntil int64  `json:"diagnose_until"`
	RefreshUntil  int64  `json:"refresh_until"`
	RefreshID     string `json:"refresh_id,omitempty"`
}
type ChatPost struct {
	Thread string `json:"thread"`
	Key    string `json:"key"`
	Text   string `json:"text"`
	Image  []byte `json:"image,omitempty"`
}
type ChatMessage struct {
	Seq   int64  `json:"seq"`
	Staff bool   `json:"staff"`
	Name  string `json:"name"`
	Text  string `json:"text"`
	At    int64  `json:"at"`
	File  string `json:"file,omitempty"`
}
type ChatPhoto struct {
	Type  string `json:"type"`
	Image []byte `json:"image"`
}
type ChatCursor struct {
	Thread string `json:"thread"`
	Before int64  `json:"before,omitempty"`
	After  int64  `json:"after,omitempty"`
}
type ChatPage struct {
	Thread   Thread        `json:"thread"`
	Messages []ChatMessage `json:"messages"`
	More     bool          `json:"more"`
}
type ChatRead struct {
	Thread string `json:"thread"`
	Seq    int64  `json:"seq"`
}
type Consent struct {
	Thread  string `json:"thread"`
	Scope   string `json:"scope"`
	Seconds int64  `json:"seconds"`
	Owner   string `json:"owner,omitempty"`
}
type ServiceReport struct {
	Plan      string `json:"plan"`
	Expires   int64  `json:"expires"`
	Quota     int64  `json:"quota"`
	Used      int64  `json:"used"`
	Devices   int    `json:"devices"`
	Limit     int    `json:"limit"`
	Lines     int    `json:"lines"`
	Available int    `json:"available"`
	LastOrder string `json:"last_order"`
}

type TicketUpdate struct {
	Thread string `json:"thread"`
	Key    string `json:"key"`
	Ticket string `json:"ticket,omitempty"`
	Topic  string `json:"topic,omitempty"`
	Urgent bool   `json:"urgent,omitempty"`
}
type DraftRequest struct {
	Thread   string `json:"thread"`
	Article  string `json:"article"`
	Revision int64  `json:"revision"`
}
type Suggestion struct {
	Article
	CanDraft bool `json:"can_draft,omitempty"`
}
