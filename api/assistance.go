package api

// Remote assistance is scoped to a single signed login. Target is an opaque
// session alias, never a session credential, a device id, or a network address.
type AssistCommand struct {
	Thread    string `json:"thread,omitempty"`
	Round     int64  `json:"round"`
	Action    string `json:"action"`
	Target    string `json:"target,omitempty"`
	Scope     string `json:"scope,omitempty"`
	Operation string `json:"operation,omitempty"`
	Request   string `json:"request,omitempty"`
	Key       string `json:"key,omitempty"`
	Version   int    `json:"version,omitempty"`
}

type AssistDevice struct {
	Target   string `json:"target"`
	Platform string `json:"platform"`
	Seen     int64  `json:"seen"`
}

type AssistGrant struct {
	Seq           int64  `json:"seq"`
	Title         string `json:"title" db:"-"`
	TitleEN       string `json:"title_en" db:"-"`
	Explanation   string `json:"explanation" db:"-"`
	ExplanationEN string `json:"explanation_en" db:"-"`
	ID            string `json:"id"`
	Target        string `json:"target"`
	Actor         string `json:"actor"`
	Name          string `json:"name"`
	Scope         string `json:"scope"`
	Operation     string `json:"operation,omitempty"`
	State         string `json:"state"`
	Created       int64  `json:"created"`
	Expires       int64  `json:"expires"`
	Current       bool   `json:"current"`
}

type AssistEvent struct {
	Title     string `json:"title" db:"-"`
	TitleEN   string `json:"title_en" db:"-"`
	Request   string `json:"request"`
	At        int64  `json:"at"`
	By        string `json:"by"`
	Event     string `json:"event"`
	Scope     string `json:"scope"`
	Operation string `json:"operation,omitempty"`
}
type AssistState struct {
	Scopes  []string       `json:"scopes,omitempty"`
	Tasks   []AssistTask   `json:"tasks,omitempty"`
	Now     int64          `json:"now"`
	Devices []AssistDevice `json:"devices,omitempty"`
	Grants  []AssistGrant  `json:"grants,omitempty"`
	Events  []AssistEvent  `json:"events,omitempty"`
}

// Task ownership is tested with the signed device and a one-run ticket.
// The ticket is returned only by claim, never by state, cache or chat.
// Ephemeral position in an authenticated response. Not retained as a
// client identifier and never used to select the destination of a probe.
type AssistProbe struct {
	Version  string `json:"version"`
	Position int    `json:"position"`
}
type AssistFinding struct {
	Service   []AssistCheck `json:"service,omitempty"`
	Issue     string        `json:"issue"`
	Summary   string        `json:"summary"`
	SummaryEN string        `json:"summary_en"`
	Guide     string        `json:"guide,omitempty"`
}
type AssistTask struct {
	Source    string         `json:"source,omitempty" db:"-"`
	Finding   *AssistFinding `json:"finding,omitempty"`
	Title     string         `json:"title" db:"-"`
	TitleEN   string         `json:"title_en" db:"-"`
	Detail    string         `json:"detail,omitempty" db:"-"`
	DetailEN  string         `json:"detail_en,omitempty" db:"-"`
	Report    *AssistReport  `json:"report,omitempty"`
	ID        string         `json:"id"`
	Request   string         `json:"request"`
	Scope     string         `json:"scope"`
	Operation string         `json:"operation,omitempty"`
	State     string         `json:"state"`
	Created   int64          `json:"created"`
	Finished  int64          `json:"finished,omitempty"`
	Current   bool           `json:"current"`
}
type AssistTaskCommand struct {
	Probe  *AssistProbe  `json:"probe,omitempty"`
	Report *AssistReport `json:"report,omitempty"`
	Thread string        `json:"thread"`
	Round  int64         `json:"round"`
	Action string        `json:"action"`
	Task   string        `json:"task"`
	Ticket string        `json:"ticket,omitempty"`
	Result string        `json:"result,omitempty"`
}
type AssistTicket struct {
	Ticket    string `json:"ticket"`
	Until     int64  `json:"until"`
	Scope     string `json:"scope"`
	Operation string `json:"operation,omitempty"`
}
