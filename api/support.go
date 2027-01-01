package api

type Thread struct {
	AssistRevision int64  `json:"assist_revision,omitempty"`
	Note           string `json:"note,omitempty"`
	Preview        string `json:"preview,omitempty"`
	Awaiting       bool   `json:"awaiting,omitempty"`
	Overdue        bool   `json:"overdue,omitempty"`
	Subject        string `json:"subject,omitempty"`
	Progress       string `json:"progress,omitempty"`
	Priority       int    `json:"priority"`
	Due            int64  `json:"due,omitempty"`
	DeskRevision   int64  `json:"desk_revision,omitempty"`
	Rating         int    `json:"rating,omitempty"`
	CanRate        bool   `json:"can_rate,omitempty"`
	State          string `json:"state"`
	Channel        string `json:"channel"`
	Round          int64  `json:"round"`
	WaitingSince   int64  `json:"waiting_since,omitempty"`
	ID             string `json:"id"`
	Member         bool   `json:"member"`
	Avatar         []byte `json:"avatar,omitempty"`
	Label          string `json:"label"`
	OwnerAvatar    []byte `json:"owner_avatar,omitempty"`
	OwnerID        string `json:"owner_id,omitempty"`
	Owner          string `json:"owner"`
	Assigned       bool   `json:"assigned"`
	Mine           bool   `json:"mine"`
	Closed         bool   `json:"closed"`
	Latest         int64  `json:"latest"`
	Unread         int64  `json:"unread"`
	Seen           int64  `json:"seen"`
	PeerSeen       int64  `json:"peer_seen"`
	DiagnoseUntil  int64  `json:"diagnose_until"`
	RefreshUntil   int64  `json:"refresh_until"`
	RefreshID      string `json:"refresh_id,omitempty"`
}
type ChatPost struct {
	ReplyTo int64  `json:"reply_to,omitempty"`
	Round   int64  `json:"round,omitempty"`
	Thread  string `json:"thread"`
	Key     string `json:"key"`
	Text    string `json:"text"`
	Image   []byte `json:"image,omitempty"`
}
type ChatMessage struct {
	Source string `json:"source"`
	Actor  string `json:"actor,omitempty"`
	Round  int64  `json:"round"`
	Seq    int64  `json:"seq"`
	Staff  bool   `json:"staff"`
	Name   string `json:"name"`
	Text   string `json:"text"`
	At     int64  `json:"at"`
	File   string `json:"file,omitempty"`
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
	Remote        *AssistState           `json:"remote,omitempty"`
	Quotes        map[string]ChatMessage `json:"quotes,omitempty"`
	Assistance    string                 `json:"assistance,omitempty"`
	AssistanceSeq int64                  `json:"assistance_seq,omitempty"`
	// Sender references are page-local sequence numbers, never staff IDs.
	Speakers  map[string]string `json:"speakers,omitempty"`
	Portraits map[string][]byte `json:"portraits,omitempty"`
	OwnKeys   map[string]string `json:"own_keys,omitempty"`
	Thread    Thread            `json:"thread"`
	Messages  []ChatMessage     `json:"messages"`
	More      bool              `json:"more"`
}
type ChatRead struct {
	Thread string `json:"thread"`
	Seq    int64  `json:"seq"`
}
type Consent struct {
	Round   int64  `json:"round,omitempty"`
	Thread  string `json:"thread"`
	Scope   string `json:"scope"`
	Seconds int64  `json:"seconds"`
	Owner   string `json:"owner,omitempty"`
}
type ServiceReport struct {
	RefreshState    string `json:"refresh_state,omitempty"`
	Plan            string `json:"plan"`
	Expires         int64  `json:"expires"`
	Quota           int64  `json:"quota"`
	Used            int64  `json:"used"`
	Devices         int    `json:"devices"`
	Limit           int    `json:"limit"`
	Lines           int    `json:"lines"`
	Available       int    `json:"available"`
	LastOrder       string `json:"last_order,omitempty"`
	Remaining       int64  `json:"remaining"`
	ResetAt         int64  `json:"reset_at"`
	Enabled         int    `json:"enabled"`
	ManualOnly      bool   `json:"manual_only"`
	CheckedAt       int64  `json:"checked_at"`
	AuthorizedUntil int64  `json:"authorized_until"`
	Issue           string `json:"issue"`
	Finding         string `json:"finding"`
	Advice          string `json:"advice"`
	Reply           string `json:"reply"`
}

type DraftRequest struct {
	Thread   string `json:"thread"`
	Article  string `json:"article"`
	Revision int64  `json:"revision"`
}
type Suggestion struct {
	Score int `json:"score,omitempty"`
	Article
	CanDraft bool `json:"can_draft,omitempty"`
}
