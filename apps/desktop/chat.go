package main

import (
	"errors"
	"runtime"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/api"
)

type chatQuery struct{ id, label string }

func chatQueries() [3]chatQuery {
	return [3]chatQuery{{"query-plan", tr("当前套餐")}, {"query-data", tr("剩余流量")}, {"query-orders", tr("订单记录")}}
}

// Handle locally, preserving the native composer even during background refresh.
func queryDraft(id string, fields map[string]string) (string, bool) {
	for _, q := range chatQueries() {
		if id == q.id {
			if fields["text"] != "" || fields["file"] != "" {
				return "", true
			}
			return q.label, true
		}
	}
	return "", false
}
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
	return old.ID != next.ID || old.Round != next.Round || old.Latest != next.Latest ||
		old.Rating != next.Rating || old.CanRate != next.CanRate ||
		old.PeerSeen != next.PeerSeen || old.Unread != next.Unread || old.State != next.State || old.Closed != next.Closed ||
		old.Assigned != next.Assigned || old.OwnerID != next.OwnerID || old.Owner != next.Owner ||
		old.RefreshUntil != next.RefreshUntil || old.DiagnoseUntil != next.DiagnoseUntil ||
		next.RefreshID != ""
}

func canRequestHuman(t api.Thread) bool {
	return t.ID != "" && t.Round > 0 && !t.Closed && !t.Assigned && (t.State == "ai" || t.State == "new")
}

func (a *app) chat(before int64) (page, error) {
	if !a.status.Remote.Features.Support {
		return page{}, errors.New("disabled")
	}
	id := a.chatSnapshot.ID
	if id == "" {
		var thread api.Thread
		if err := a.call("supportOpen", nil, &thread); err != nil {
			return page{}, err
		}
		id = thread.ID
	}
	var batch api.ChatPage
	if err := a.call("supportMessages", api.ChatCursor{Thread: id, Before: before}, &batch); err != nil {
		return page{}, err
	}
	p := a.renderChat(batch, before)
	if request := batch.Thread.RefreshID; request != "" {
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
	p.relabel = a.chatSnapshot.ID == t.ID
	if !p.relabel || t.Round != a.chatSnapshot.Round || !canRequestHuman(t) {
		a.humanKey = ""
	}
	a.chatSnapshot = t
	a.before = before
	a.visibleSeq = 0
	a.unread = t.Unread
	p.heading(chatStatus(t))
	if before == 0 && (t.State == "ai" || t.State == "new") {
		for _, q := range chatQueries() {
			p.button(q.label, q.id)
		}
	}
	if before == 0 && canRequestHuman(t) {
		p.button(tr("转人工"), "chat-human")
	}
	if t.Closed && before == 0 {
		if t.Rating > 0 {
			p.note(strings.Replace(tr("本次评价 · {0}/5"), "{0}", strconv.Itoa(t.Rating), 1))
		} else if t.CanRate {
			round := strconv.FormatInt(t.Round, 10)
			p.field(tr("服务评分（1–5 分，提交后不可修改）"), "score-"+round)
			p.button(tr("提交评价"), "rate-chat:"+round)
		}
	}
	if t.Assigned && !t.Closed {
		now := time.Now().Unix()
		for _, option := range []struct {
			scope, label string
			end          int64
		}{{"diagnose", tr("查看诊断摘要"), t.DiagnoseUntil}, {"refresh", tr("刷新一次线路"), t.RefreshUntil}} {
			p.button(yn(option.end > now, tr("撤销授权 · "), tr("限时授权 · "))+option.label, "consent:"+option.scope+":"+t.OwnerID+":"+yn(option.end > now, "0", "300"))
		}
	}
	if before == 0 {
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
		if side == "incoming" {
			if i == 0 || newDay || batch.Messages[i-1].Source != m.Source || batch.Messages[i-1].Actor != m.Actor || batch.Messages[i-1].Name != m.Name || m.At-batch.Messages[i-1].At >= 300 {
				if portrait := batch.Portraits[batch.Speakers[strconv.FormatInt(m.Seq, 10)]]; len(portrait) > 0 && len(portrait) <= 65536 {
					p.rows = append(p.rows, item{kind: "image", image: portrait, detail: "speaker"})
				}
				p.add("note", chatSender(m), "", side)
			}
		}
		if m.Text != "" {
			p.add("label", m.Text, "", side)
		}
		if m.File != "" {
			p.button(tr("查看图片"), "image:"+m.File)
		}
		meta := stamp.Format("15:04")
		if side == "outgoing" {
			meta += yn(m.Seq > 0 && m.Seq <= t.PeerSeen, "  ✓✓ "+tr("已读"), "  ✓ "+tr("已发送"))
		}
		p.add("note", meta, "", side)
	}
	p.button(tr("刷新消息"), "support")
	p.field(tr("消息"), "text")
	if runtime.GOOS == "windows" {
		p.button("☺ "+tr("表情"), "chat-emoji")
	}
	p.field(tr("附图路径（选填，PNG 或 JPEG，最多 512 KB）"), "file")
	p.primary(tr("发送"), "send")
	return p
}

func (a *app) requestHuman() (page, error) {
	t := a.chatSnapshot
	if !a.status.Logged || !a.status.Remote.Features.Support || a.page != "support" || a.before != 0 || !canRequestHuman(t) {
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

func (a *app) rateChat(round, score string) (page, error) {
	t := a.chatSnapshot
	if !t.Closed || !t.CanRate || strconv.FormatInt(t.Round, 10) != round {
		return a.chat(0)
	}
	n, err := strconv.Atoi(strings.TrimSpace(score))
	if err != nil || n < 1 || n > 5 {
		return page{}, errors.New("invalid_input")
	}
	if err = a.call("supportRating", map[string]any{"thread": t.ID, "round": t.Round, "rating": n}, nil); err != nil && err.Error() != "conflict" {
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
	p, err := a.chat(0)
	p.relabel = false
	return p, err
}
