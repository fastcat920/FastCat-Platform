package terminal

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

// The local reader has its own lock. Neither an in-flight RPC nor reconnecting
// the tunnel should delay the first frame of a conversation.
const (
	historyLimit  = 200
	historyWindow = 50
	historyAge    = 7 * 24 * time.Hour
	historyBytes  = 4 << 20
)

type memberDraft struct {
	Thread  string           `json:"thread"`
	Round   int64            `json:"round"`
	Text    string           `json:"text"`
	ReplyTo int64            `json:"reply_to,omitempty"`
	Quote   *api.ChatMessage `json:"quote,omitempty"`
}
type memberSnapshot struct {
	api.ChatPage
	Draft   *memberDraft `json:"draft,omitempty"`
	Updated int64        `json:"updated,omitempty"`
}
type memberHistory struct {
	mu          sync.Mutex
	data        memberSnapshot
	file        string
	box         cipher.AEAD
	expires     int64
	generation  uint64
	warm        context.CancelFunc
	pendingSync bool
	photos      map[string]json.RawMessage
	photoOrder  []string
}

func (m *Engine) startHistory(s api.Session, guest bool) {
	if m.options.Desk || s.Token == "" || s.Expires <= time.Now().Unix() {
		return
	}
	h := &memberHistory{expires: s.Expires}
	if !guest && m.options.ChatDir != "" {
		// Session tokens are random, stored only by the platform credential
		// store. A cache file cannot be shared across sessions or servers.
		key := sha256.Sum256([]byte("fastcat/member-chat/v1\x00" + m.sess.Base + "\x00" + m.sess.Device + "\x00" + s.Token))
		block, err := aes.NewCipher(key[:])
		if err == nil {
			h.box, _ = cipher.NewGCMWithRandomNonce(block)
		}
		if h.box != nil {
			h.file = filepath.Join(m.options.ChatDir, "recent.v1")
			h.load()
		}
	}
	if old := m.history.Swap(h); old != nil {
		old.stop(false)
	}
}

func (h *memberHistory) load() {
	f, err := os.Open(h.file)
	if err != nil {
		return
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, historyBytes+1))
	if err != nil || len(b) > historyBytes {
		return
	}
	raw, err := h.box.Open(nil, nil, b, nil)
	if err != nil {
		return
	}
	var d memberSnapshot
	if json.Unmarshal(raw, &d) != nil || d.Thread.ID == "" || len(d.Messages) > historyLimit || !freshHistory(d.Updated) {
		_ = f.Close()
		_ = os.Remove(h.file)
		return
	}
	h.data = d
}

func freshHistory(updated int64) bool {
	age := time.Since(time.Unix(updated, 0))
	return age >= 0 && age < historyAge
}

func (h *memberHistory) save() {
	h.data.Updated = time.Now().Unix()
	if h.file == "" {
		return
	}
	if h.data.Thread.ID == "" {
		_ = os.Remove(h.file)
		return
	}
	raw, err := json.Marshal(h.data)
	if err != nil || len(raw)+h.box.Overhead() > historyBytes {
		_ = os.Remove(h.file)
		return
	}
	dir := filepath.Dir(h.file)
	if os.MkdirAll(dir, 0700) != nil {
		return
	}
	f, err := os.CreateTemp(dir, ".recent-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	_, err = f.Write(h.box.Seal(nil, nil, raw, nil))
	if closeErr := f.Close(); err == nil && closeErr == nil {
		_ = os.Rename(f.Name(), h.file)
	}
}

func (h *memberHistory) stop(erase bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expires = 0
	h.reset(erase)
}

// Called with the history lock held. An expired data set may not be made
// current again by a status-only response or by a late prefetch.
func (h *memberHistory) reset(erase bool) {
	h.pendingSync = false
	h.generation++
	if h.warm != nil {
		h.warm()
	}
	h.data = memberSnapshot{}
	h.photos = nil
	h.photoOrder = nil
	if erase && h.file != "" {
		_ = os.Remove(h.file)
	}
}

func (h *memberHistory) valid() bool {
	if h.expires == 0 {
		return false
	}
	if h.expires <= time.Now().Unix() {
		h.expires = 0
		h.reset(true)
		return false
	}
	if h.data.Thread.ID != "" && !freshHistory(h.data.Updated) {
		h.reset(true)
	}
	return true
}

// Whitelist display fields. Permission windows, refresh IDs, operator notes,
// send keys and one-shot prompts are never restored from a local snapshot.
func displayThread(t api.Thread) api.Thread {
	return api.Thread{ID: t.ID, Round: t.Round, Member: t.Member, Label: t.Label, Owner: t.Owner,
		OwnerAvatar: t.OwnerAvatar, Assigned: t.Assigned, Closed: t.Closed, State: t.State,
		Latest: t.Latest, Unread: t.Unread, Seen: t.Seen, PeerSeen: t.PeerSeen, Rating: t.Rating}
}

func displayPage(thread api.Thread, messages []api.ChatMessage, more bool, pages ...api.ChatPage) api.ChatPage {
	p := api.ChatPage{Thread: displayThread(thread), Messages: slices.Clone(messages), More: more, Quotes: map[string]api.ChatMessage{}}
	for i, m := range p.Messages {
		p.Messages[i].Actor = ""
		k := strconv.FormatInt(m.Seq, 10)
		for _, src := range pages {
			if q, ok := src.Quotes[k]; ok {
				q.Actor = ""
				p.Quotes[k] = q
				break
			}
		}
	}
	return p
}

func (h *memberHistory) local(op string, b json.RawMessage) (any, error) {
	if h == nil {
		return memberSnapshot{}, nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.valid() || h.data.Thread.ID == "" || !freshHistory(h.data.Updated) {
		return memberSnapshot{}, nil
	}
	d := h.data
	if op == "supportDraft" {
		var draft memberDraft
		if json.Unmarshal(b, &draft) != nil || draft.Thread != d.Thread.ID || draft.Round != d.Thread.Round || len(draft.Text) > 24000 || draft.ReplyTo < 0 {
			return nil, invalid
		}
		var next *memberDraft
		if draft.Text != "" || draft.ReplyTo != 0 {
			supplied := draft.Quote
			draft.Quote = nil
			for _, msg := range d.Messages {
				if msg.Seq == draft.ReplyTo && msg.Round == draft.Round {
					draft.Quote = &msg
					break
				}
			}
			if draft.Quote == nil && d.Draft != nil && draft.ReplyTo == d.Draft.ReplyTo {
				draft.Quote = d.Draft.Quote
			}
			// The user can quote an older page outside our 200-row window.
			// Store only a display snippet, never accept it as message identity.
			if draft.Quote == nil && supplied != nil && d.More && len(d.Messages) > 0 &&
				draft.ReplyTo > 0 && draft.ReplyTo < d.Messages[0].Seq && supplied.Seq == draft.ReplyTo &&
				supplied.Round == draft.Round && supplied.Source != "system" {
				text := []rune(supplied.Text)
				supplied.Text = string(text[:min(len(text), 160)])
				supplied.Actor = ""
				draft.Quote = supplied
			}
			if draft.ReplyTo > 0 && draft.Quote == nil {
				draft.ReplyTo = 0
			}
			next = &draft
		}
		if !reflect.DeepEqual(d.Draft, next) {
			h.data.Draft = next
			h.save()
		}
		return true, nil
	}
	var seek api.ChatCursor
	if json.Unmarshal(b, &seek) != nil || seek.Before < 0 {
		return nil, invalid
	}
	end := len(d.Messages)
	if seek.Before > 0 {
		if seek.Thread != d.Thread.ID {
			return memberSnapshot{}, nil
		}
		end = slices.IndexFunc(d.Messages, func(v api.ChatMessage) bool { return v.Seq == seek.Before })
		if end <= 0 {
			return memberSnapshot{}, nil
		}
		d.Draft = nil
	}
	start := max(0, end-historyWindow)
	d.ChatPage = displayPage(d.Thread, d.Messages[start:end], start > 0 || d.More, d.ChatPage)
	return d, nil
}

func (h *memberHistory) setThread(t api.Thread) {
	if h.data.Thread.ID != t.ID {
		h.pendingSync = false
		h.data = memberSnapshot{}
		h.photos = nil
		h.photoOrder = nil
	} else if t.Round != h.data.Thread.Round {
		h.data.Draft = nil
	}
	h.data.Thread = displayThread(t)
}

// Sequence numbers are global, not contiguous within a thread. A page may
// extend the window only at a known cursor or by overlapping the old page.
func (h *memberHistory) merge(c api.ChatCursor, p api.ChatPage) {
	if !h.valid() || p.Thread.ID == "" || p.Thread.ID != c.Thread {
		return
	}
	old := h.data.ChatPage
	if old.Thread.ID != p.Thread.ID {
		old = api.ChatPage{}
	}
	joined := p.Messages
	more := p.More
	if c.Before > 0 {
		i := slices.IndexFunc(old.Messages, func(m api.ChatMessage) bool { return m.Seq == c.Before })
		if i < 0 {
			return
		}
		joined = slices.Concat(p.Messages, old.Messages[i:])
		if len(p.Messages) > 0 && i > 0 && old.Messages[0].Seq < p.Messages[0].Seq && p.More {
			return
		}
	} else if c.After > 0 {
		i := slices.IndexFunc(old.Messages, func(m api.ChatMessage) bool { return m.Seq == c.After })
		// Revalidating an unread prompt starts immediately before the
		// first visible sequence. The preceding global number may belong
		// to a different account. Only accept a proven overlap.
		if i < 0 {
			if len(p.Messages) == 0 || p.Messages[0].Seq <= c.After {
				return
			}
			match := slices.IndexFunc(old.Messages, func(m api.ChatMessage) bool { return m.Seq == p.Messages[0].Seq })
			if match < 0 || match > 0 && old.Messages[match-1].Seq > c.After {
				return
			}
			i = match - 1
		}
		more = old.More
		joined = slices.Concat(old.Messages[:i+1], p.Messages)
		if len(old.Messages) > 0 && old.Messages[len(old.Messages)-1].Seq > joined[len(joined)-1].Seq {
			return
		}
	} else if p.More && len(p.Messages) > 0 {
		if i := slices.IndexFunc(old.Messages, func(m api.ChatMessage) bool { return m.Seq == p.Messages[0].Seq }); i >= 0 {
			joined = slices.Concat(old.Messages[:i], p.Messages)
			more = old.More
		}
	}
	for i, m := range joined {
		if m.Seq <= 0 || i > 0 && joined[i-1].Seq >= m.Seq {
			return
		}
	}
	if len(joined) > historyLimit {
		joined = joined[len(joined)-historyLimit:]
		more = true
	}
	if c.Before == 0 {
		h.pendingSync = c.After > 0 && p.More
	}
	if len(p.Messages) == 0 && c.After > 0 && reflect.DeepEqual(old.Thread, displayThread(p.Thread)) {
		return
	}
	h.generation++
	h.setThread(p.Thread)
	h.data.ChatPage = displayPage(p.Thread, joined, more, p, old)
	h.save()
}

// The foreground unread poll is also our prefetch trigger. This only reads
// an existing thread. Never open, acknowledge, grant or execute anything here.
func (h *memberHistory) status(c client.Client, t api.Thread, preload bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.valid() {
		return
	}
	d := h.data
	if !reflect.DeepEqual(d.Thread, displayThread(t)) {
		h.generation++
		h.setThread(t)
		h.save()
	}
	if !preload || t.ID == "" || t.Latest == 0 {
		return
	}
	rows := h.data.Messages
	// Retain the retry bit across equal timestamps and status polls. Multiple
	// messages may share a second; a failed background read must not mask one.
	if len(rows) == 0 || rows[len(rows)-1].At < t.Latest || d.Thread.Unread < t.Unread || d.Thread.Round != t.Round {
		h.pendingSync = true
	}
	if h.warm != nil || !h.pendingSync {
		return
	}
	seek := api.ChatCursor{Thread: t.ID}
	if len(rows) > 0 {
		seek.After = rows[len(rows)-1].Seq
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	h.warm = cancel
	// Background prefetch must not silence an unseen request or act on one.
	c.LiveAssistance = false
	version := h.generation
	go func() {
		defer cancel()
		var p api.ChatPage
		err := c.Do(ctx, "POST", "/v1/support/messages", seek, &p)
		if err == nil && seek.After > 0 && p.More {
			// Large gap: fetch just the newest window instead of replaying it.
			seek.After = 0
			p = api.ChatPage{}
			err = c.Do(ctx, "POST", "/v1/support/messages", seek, &p)
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		h.warm = nil
		if version != h.generation {
			return
		}
		if err == nil {
			h.merge(seek, p)
		} else if lostMemberChat(err) {
			h.reset(true)
		}
	}()
}

func lostMemberChat(err error) bool {
	return errors.Is(err, api.Error{Code: "forbidden"}) || errors.Is(err, api.Error{Code: "not_found"}) || errors.Is(err, api.Error{Code: "unauthorized"}) || errors.Is(err, api.Error{Code: "disabled"})
}

func (h *memberHistory) acknowledged(v api.ChatRead) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.valid() || v.Thread != h.data.Thread.ID || v.Seq <= h.data.Thread.Seen {
		return
	}
	// A skipped global sequence is not a missing message in this thread.
	// Drop only proven receipts from the unread count.
	n := int64(0)
	for _, m := range h.data.Messages {
		if m.Seq > v.Seq {
			break
		}
		if m.Seq > h.data.Thread.Seen && m.Staff {
			n++
		}
	}
	h.data.Thread.Seen = v.Seq
	h.data.Thread.Unread = max(0, h.data.Thread.Unread-n)
	h.generation++
	h.save()
}

func (m *Engine) memberRequest(ctx context.Context, c client.Client, op string, b json.RawMessage, ident string) (any, error) {
	c.LiveAssistance = true
	h := m.history.Load()
	if h != nil && op == "supportImage" && id.MatchString(ident) {
		h.mu.Lock()
		ok := h.valid()
		photo := h.photos[ident]
		h.mu.Unlock()
		if ok && photo != nil {
			return photo, nil
		}
	}
	if h != nil && op == "supportMessages" {
		h.mu.Lock()
		if h.warm != nil {
			h.generation++
			h.warm()
		}
		h.mu.Unlock()
	}
	out, err := supportRequest(ctx, c, op, b, ident)
	if err == nil && op == "supportMessages" {
		var page api.ChatPage
		if raw, ok := out.(json.RawMessage); ok && json.Unmarshal(raw, &page) == nil && page.Remote != nil {
			m.syncAssistance(page.Thread.ID, page.Thread.Round, *page.Remote, "")
		}
	}
	if h == nil {
		return out, err
	}
	if err != nil {
		if errors.Is(err, api.Error{Code: "unauthorized"}) || (op == "supportMessages" || op == "supportStatus" || op == "supportOpen") && lostMemberChat(err) {
			h.stop(true)
			m.history.CompareAndSwap(h, nil)
		}
		return out, err
	}
	raw, ok := out.(json.RawMessage)
	if !ok {
		return out, nil
	}
	switch op {
	case "supportRead":
		var v api.ChatRead
		if json.Unmarshal(b, &v) == nil {
			h.acknowledged(v)
		}
	case "supportOpen", "supportStatus":
		var t api.Thread
		if json.Unmarshal(raw, &t) == nil {
			h.status(c, t, op == "supportStatus")
		}
	case "supportMessages":
		var p api.ChatPage
		var seek api.ChatCursor
		if json.Unmarshal(raw, &p) == nil && json.Unmarshal(b, &seek) == nil {
			h.mu.Lock()
			h.merge(seek, p)
			h.mu.Unlock()
		}
	case "supportImage":
		h.mu.Lock()
		if h.valid() && len(raw) <= 768<<10 {
			if h.photos == nil {
				h.photos = map[string]json.RawMessage{}
			}
			if len(h.photoOrder) >= 12 {
				delete(h.photos, h.photoOrder[0])
				h.photoOrder = h.photoOrder[1:]
			}
			h.photoOrder = append(h.photoOrder, ident)
			h.photos[ident] = raw
		}
		h.mu.Unlock()
	}
	return out, nil
}
