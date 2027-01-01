package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/api"
)

func chatStatus(t api.Thread) string {
	switch {
	case t.Closed || t.State == "closed":
		return tr("会话已结束，可以发消息重新咨询")
	case t.Assigned || t.State == "human":
		if t.Owner != "" {
			return t.Owner
		}
		return tr("客服")
	case t.State == "ai":
		return tr("AI 助手接待中")
	case t.State == "new" || t.State == "" && t.Latest == 0:
		return tr("发送消息开始咨询")
	default:
		return tr("等待客服接入")
	}
}

func chatSender(m api.ChatMessage) string {
	switch m.Source {
	case "system":
		return tr("系统")
	case "ai":
		return tr("AI 助手")
	case "user":
		return tr("我")
	}
	if !m.Staff && m.Source != "human" {
		return tr("我")
	}
	if m.Name == "" {
		return tr("客服")
	}
	return m.Name
}

// latest is a timestamp, not a message sequence. Unread can change twice
// within a second, and a seat can take over without posting a message.
func chatChanged(old, next api.Thread) bool {
	return old.AssistRevision != next.AssistRevision || old.ID != next.ID || old.Round != next.Round || old.Latest != next.Latest ||
		old.PeerSeen != next.PeerSeen || old.Unread != next.Unread || old.State != next.State || old.Closed != next.Closed ||
		old.Assigned != next.Assigned || old.OwnerID != next.OwnerID || old.Owner != next.Owner || !bytes.Equal(old.OwnerAvatar, next.OwnerAvatar) ||
		old.RefreshUntil != next.RefreshUntil || old.DiagnoseUntil != next.DiagnoseUntil ||
		next.RefreshID != ""
}

func canRequestHuman(t api.Thread) bool {
	return t.ID != "" && t.Round > 0 && !t.Closed && !t.Assigned && (t.State == "ai" || t.State == "new")
}

type localDraft struct {
	Thread string `json:"thread"`
	Round  int64  `json:"round"`
	Text   string `json:"text"`
}
type localConversation struct {
	api.ChatPage
	Draft *localDraft
}

// The SDK's read-only history path does not refresh the credential vault or
// notify the server. A cached thread is never used to grant access or mark read.
func (a *app) localConversation(before int64) (v localConversation) {
	if a.core == nil || !a.status.Logged || !a.status.Remote.Features.Support {
		return
	}
	key, _ := json.Marshal(api.ChatCursor{Thread: a.chatSnapshot.ID, Before: before})
	if json.Unmarshal([]byte(a.core.Invoke("supportCached", string(key))), &v) != nil {
		return localConversation{}
	}
	return
}

func (a *app) saveDraft(d *localDraft) {
	if d == nil || a.core == nil || !a.status.Logged || !a.status.Remote.Features.Support || strings.HasPrefix(d.Text, "FastCat · ") {
		return
	}
	raw, _ := json.Marshal(d)
	a.core.Invoke("supportDraft", string(raw))
}

func (a *app) previewChat(v localConversation) page {
	p := a.frame(tr(fcSupport))
	p.section, p.chatPreview = "support", true
	p.chat.Thread, p.chatRound = v.Thread.ID, v.Thread.Round
	p.backTo("home")
	if v.Thread.ID != "" {
		chatHeader(&p, v.Thread)
		chatRows(&p, v.ChatPage)
	}
	text := ""
	if d := v.Draft; d != nil && d.Thread == v.Thread.ID && d.Round == v.Thread.Round {
		text = d.Text
	}
	chatComposer(&p, text)
	return p
}

func (a *app) activeChat() bool {
	return a.page == "support" && a.status.Remote.Features.Support && a.chatSnapshot.ID != ""
}

func (a *app) chat(before int64) (page, error) {
	if !a.status.Remote.Features.Support {
		return page{}, errors.New("disabled")
	}
	recent := a.localConversation(before)
	id := a.chatSnapshot.ID
	if before == 0 && recent.Thread.ID != "" {
		id = recent.Thread.ID
	}
	if id == "" {
		var thread api.Thread
		if err := a.call("supportOpen", nil, &thread); err != nil {
			return page{}, err
		}
		id = thread.ID
	}
	if before > 0 && recent.Thread.ID == id && recent.Thread.Round == a.chatSnapshot.Round && len(recent.Messages) > 0 {
		recent.Thread = a.chatSnapshot
		return a.renderChat(recent.ChatPage, before), nil
	}
	seek := api.ChatCursor{Thread: id, Before: before}
	if before == 0 && len(recent.Messages) > 0 {
		seek.After = recent.Messages[len(recent.Messages)-1].Seq
	}
	var batch api.ChatPage
	if err := a.call("supportMessages", seek, &batch); err != nil {
		return page{}, err
	}
	if seek.After > 0 {
		// A large backlog or an invalidated local history needs a new tail.
		merged := a.localConversation(0)
		if !batch.More && merged.Thread.ID == batch.Thread.ID && len(merged.Messages) > 0 {
			batch.Messages, batch.More, batch.Quotes = merged.Messages, merged.More, merged.Quotes
		} else {
			batch = api.ChatPage{}
			if err := a.call("supportMessages", api.ChatCursor{Thread: id}, &batch); err != nil {
				return page{}, err
			}
		}
	}
	p := a.renderChat(batch, before)
	if request := batch.Thread.RefreshID; a.status.Logged && request != "" {
		var fresh api.Network
		if err := a.call("supportAssist", map[string]string{"id": request}, &fresh); err == nil {
			a.applyLines(fresh)
			p.notice = tr("已按本次授权刷新线路列表。")
		}
	}
	return p, nil
}

func (a *app) renderChat(batch api.ChatPage, before int64) page {
	t := batch.Thread
	p := a.frame(tr(fcSupport))
	p.backTo(yn(a.status.Logged, "home", "login"))
	p.relabel = a.chatSnapshot.ID == t.ID && a.chatSnapshot.Round == t.Round
	if !p.relabel || t.Round != a.chatSnapshot.Round || !canRequestHuman(t) {
		a.humanKey = ""
	}
	a.chatSnapshot = t
	a.before = before
	a.visibleSeq = 0
	if a.status.Logged {
		a.unread = t.Unread
	}
	chatHeader(&p, t)
	if a.status.Logged && before == 0 {
		a.remoteCard(&p, batch)
	}
	if before == 0 && canRequestHuman(t) {
		p.button(tr("转人工"), "chat-human")
	}
	if a.status.Logged && t.Assigned && !t.Closed && before == 0 {
		now := time.Now().Unix()
		for _, option := range []struct {
			scope, label string
			end          int64
		}{{"diagnose", tr("查看诊断摘要"), t.DiagnoseUntil}, {"refresh", tr("刷新一次线路"), t.RefreshUntil}} {
			if option.end > now {
				p.button(tr("撤销授权 · ")+option.label, "consent:"+option.scope+":"+t.OwnerID+":0")
			} else if t.Member && batch.Assistance == option.scope && batch.AssistanceSeq > 0 {
				p.promptSeq = batch.AssistanceSeq
				p.promptAction = "consent:" + option.scope + ":" + t.OwnerID + ":300"
			}
		}
	}
	if before == 0 {
		p.chatContact = t.OwnerID
		p.chat.Thread = t.ID
		p.chatRound = t.Round
		if n := len(batch.Messages); n > 0 {
			a.visibleSeq = batch.Messages[n-1].Seq
			if t.Seen < a.visibleSeq {
				p.chat.Seq = a.visibleSeq
			}
		}
	}
	if batch.More && len(batch.Messages) > 0 {
		p.button(tr("查看较早的消息"), "earlier:"+strconv.FormatInt(batch.Messages[0].Seq, 10))
	}
	chatRows(&p, batch)
	chatComposer(&p, "")
	return p
}

func chatHeader(p *page, t api.Thread) {
	if t.Assigned && !t.Closed && len(t.OwnerAvatar) > 0 && len(t.OwnerAvatar) <= 65536 {
		p.rows = append(p.rows, item{kind: "image", image: t.OwnerAvatar, detail: "speaker"})
	}
	p.heading(chatStatus(t))
}

func sameChatGroup(a, b api.ChatMessage) bool {
	return a.Source == b.Source && a.Round == b.Round && a.Staff == b.Staff && a.Name == b.Name &&
		(a.Actor == "" || b.Actor == "" || a.Actor == b.Actor) && time.Unix(a.At, 0).Format("2006-01-02") == time.Unix(b.At, 0).Format("2006-01-02")
}

func (r item) chatBubble() bool {
	return r.kind == "label" && (r.detail == "incoming" || r.detail == "outgoing")
}

func chatRows(p *page, batch api.ChatPage) {
	t := batch.Thread
	var day string
	for i, m := range batch.Messages {
		stamp := time.Unix(m.At, 0)
		date := stamp.Format("2006-01-02")
		newDay := day != date
		if newDay {
			day = date
			p.add("note", day, "", "notice")
		}
		side := "incoming"
		if !m.Staff && m.Source != "system" && m.Source != "ai" {
			side = "outgoing"
		}
		if m.Source == "system" {
			side = "notice"
		}
		if side == "incoming" && (i == 0 || !sameChatGroup(batch.Messages[i-1], m)) {
			p.add("note", chatSender(m), "", side)
		}
		if q, ok := batch.Quotes[strconv.FormatInt(m.Seq, 10)]; ok {
			text := q.Text
			if text == "" && q.File != "" {
				text = tr("附件")
			}
			p.add("note", "↪ "+chatSender(q)+" · "+text, "", side)
		}
		body := m.Text
		if body == "" && m.File != "" {
			body = tr("附件")
		}
		if body != "" {
			p.add("label", body, "", side)
			p.rows[len(p.rows)-1].bubbleTail = side != "notice" && (i+1 == len(batch.Messages) || !sameChatGroup(m, batch.Messages[i+1]))
		}
		if m.File != "" && !p.chatPreview {
			p.button(tr("查看附件"), "image:"+m.File)
		}
		meta := stamp.Format("15:04")
		if side == "outgoing" {
			meta += yn(m.Seq > 0 && m.Seq <= t.PeerSeen, "  ✓✓ "+tr("已读"), "  ✓ "+tr("已发送"))
		}
		p.add("note", meta, "", side)
	}
}

func chatComposer(p *page, text string) {
	p.button(tr("刷新消息"), "support")
	p.button(tr("添加图片"), "chat-photo")
	p.add("entry", tr("消息"), "text", text)
	if runtime.GOOS == "windows" {
		p.button("☺ "+tr("表情"), "chat-emoji")
	}
	p.field(tr("附图路径（选填，PNG 或 JPEG，最多 512 KB）"), "file")
	if !p.chatPreview {
		p.primary(tr("发送"), "send")
	}
}

func (a *app) requestHuman() (page, error) {
	t := a.chatSnapshot
	if !a.activeChat() || a.before != 0 || !canRequestHuman(t) {
		return page{}, errors.New("invalid_input")
	}
	// Retry a lost acknowledgement with the same key. The command never
	// consumes the user's text or attachment and is bound to this round.
	if a.humanKey == "" {
		a.humanKey = nonce()
	}
	v := api.ChatPost{Thread: t.ID, Round: t.Round, Key: a.humanKey, Text: "转人工"}
	if err := a.call("supportSend", v, nil); err != nil && err.Error() != "conflict" {
		return page{}, err
	}
	return a.chat(0)
}

func (a *app) send(fields map[string]string) (page, error) {
	v := api.ChatPost{Thread: a.chatSnapshot.ID, Key: nonce(), Text: strings.TrimSpace(fields["text"])}
	if path := strings.TrimSpace(fields["file"]); path != "" {
		var err error
		v.Image, err = readLocalPhoto(path)
		if err != nil {
			return page{}, err
		}
	}
	if v.Text == "" && len(v.Image) == 0 {
		return page{}, errors.New("invalid_input")
	}
	fingerprint := api.Hash([]byte(v.Thread + "|" + strconv.FormatInt(a.chatSnapshot.Round, 10) + "|" + api.Hash(v.Image) + "|" + v.Text))
	if a.chatRetryHash == fingerprint && a.chatRetryKey != "" {
		v.Key = a.chatRetryKey
	}
	a.chatRetryHash, a.chatRetryKey = fingerprint, v.Key
	if e := a.call("supportSend", v, nil); e != nil {
		return page{}, e
	}
	a.chatRetryHash, a.chatRetryKey = "", ""
	a.saveDraft(&localDraft{Thread: v.Thread, Round: a.chatSnapshot.Round})
	p, err := a.chat(0)
	p.relabel = false
	return p, err
}
