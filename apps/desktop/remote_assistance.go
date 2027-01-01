package main

import (
	"errors"
	"strings"
	"time"

	"fastcat.local/platform/api"
)

// Reuse the chat window's foreground-only three-second prompt. A cached
// preview has no remote state, and history pagination cannot trigger it.
func (a *app) remoteCard(p *page, batch api.ChatPage) {
	state := batch.Remote
	if state == nil || len(state.Grants) == 0 || !batch.Thread.Member || batch.Thread.Closed {
		return
	}
	text := tr("协助记录")
	if len(state.Tasks) > 0 {
		text = localized(state.Tasks[0].Title, state.Tasks[0].TitleEN)
	}
	for _, g := range state.Grants {
		if !g.Current {
			continue
		}
		if g.State == "pending" || g.State == "later" {
			text = localized(g.Title, g.TitleEN)
			if g.State == "pending" && g.Seq > 0 && len(batch.Messages) > 0 && batch.Messages[len(batch.Messages)-1].Seq >= g.Seq {
				p.promptSeq = g.Seq
				p.promptAction = "assist-view:" + g.ID
			}
			break
		}
	}
	p.button(tr("远程协助")+" · "+text, "assist-view:")
}

// The manual refresh button remains on the assistance page while the
// initial three-second consent delay elapses. A scheduled prompt can only
// originate from the latest live chat, never from this secondary page.
func (a *app) mayOpenAssistance(request string) bool {
	return a.status.Logged && a.status.Remote.Features.Support &&
		a.chatSnapshot.Member && !a.chatSnapshot.Closed && a.chatSnapshot.ID != "" && a.chatSnapshot.Round > 0 &&
		(a.page == "support" && a.before == 0 || a.page == "assist" && request == "")
}

func (a *app) remoteView(request string) (page, error) {
	if !a.mayOpenAssistance(request) {
		return page{}, errors.New("forbidden")
	}
	c := api.AssistCommand{Thread: a.chatSnapshot.ID, Round: a.chatSnapshot.Round, Action: "state"}
	var state api.AssistState
	if e := a.call("supportRemote", c, &state); e != nil {
		return page{}, e
	}
	if request != "" {
		pending := false
		for _, g := range state.Grants {
			if g.ID == request && g.Current && g.State == "pending" {
				pending = true
			}
		}
		if !pending {
			return a.chat(0)
		}
	}
	a.page = "assist"
	p := a.frame(tr("远程协助"))
	p.backTo("support")
	for _, g := range state.Grants {
		if g.State != "pending" && g.State != "later" && g.State != "granted" {
			continue
		}
		p.heading(g.Name + " · " + g.Target[:min(6, len(g.Target))] + " · " + localized(g.Title, g.TitleEN))
		p.label(localized(g.Explanation, g.ExplanationEN))
		p.label(tr("授权到期") + " " + time.Unix(g.Expires, 0).Local().Format("15:04"))
		if g.Current && g.State != "granted" {
			if state.Now >= g.Created+3 {
				p.primary(tr("允许本次操作"), "assist-decide:allow:"+g.ID)
			} else {
				p.button(tr("刷新"), "assist-view:")
			}
			p.button(tr("拒绝"), "assist-decide:decline:"+g.ID)
			p.button(tr("稍后处理"), "assist-decide:later:"+g.ID)
		} else {
			p.button(tr("撤销授权"), "assist-decide:revoke:"+g.ID)
		}
	}
	for _, j := range state.Tasks {
		p.heading(localized(j.Title, j.TitleEN))
		if j.Source != "" {
			p.label(j.Source)
		}
		if j.Detail != "" {
			p.label(localized(j.Detail, j.DetailEN))
		}
	}
	p.heading(tr("协助记录"))
	for _, e := range state.Events {
		p.label(time.Unix(e.At, 0).Local().Format("15:04") + "  " + localized(e.Title, e.TitleEN))
	}
	return p, nil
}

func (a *app) remoteChoice(arg string) (page, error) {
	action, request, ok := strings.Cut(arg, ":")
	if !ok || a.page != "assist" || !a.mayOpenAssistance("") || len(request) != 48 {
		return page{}, errors.New("forbidden")
	}
	c := api.AssistCommand{Thread: a.chatSnapshot.ID, Round: a.chatSnapshot.Round, Request: request, Action: action}
	if err := a.call("supportRemote", c, nil); err != nil {
		return page{}, err
	}
	return a.open("support")
}
