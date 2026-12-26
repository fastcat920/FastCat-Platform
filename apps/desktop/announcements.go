package main

import "time"

type desktopAnnouncement struct {
	ID, Title, Body, Level                      string
	Revision, Round, Starts, Ends, Read, Opened int64
}

func (b desktopAnnouncement) heading() string {
	switch b.Level {
	case "urgent":
		return tr("紧急公告")
	case "important":
		return tr("重要公告")
	}
	return tr("公告")
}

func (a *app) announcementBanner(p *page) {
	b := a.alerts.banner
	if b.ID != "" && (b.Ends == 0 || b.Ends > time.Now().Unix()) {
		p.button("● "+b.heading()+" · "+b.Title, "noticeArticle:"+b.ID)
	}
}

// An immediate trip to the inbox may precede the first foreground tick.
// Register the running build without consuming pending local alerts.
func (a *app) ensureAnnouncementVersion() error {
	if a.alerts.stamp != "" {
		return nil
	}
	var r struct{ AnnouncementVersion string }
	if err := a.call("noticeSync", map[string]any{"platform": a.target.Platform, "local": false}, &r); err != nil {
		return err
	}
	a.alerts.stamp = r.AnnouncementVersion
	return nil
}

func (a *app) announcements(id string) (page, error) {
	if err := a.ensureAnnouncementVersion(); err != nil {
		return page{}, err
	}
	var list []desktopAnnouncement
	op := "noticeAnnouncements"
	var args any
	if id != "" {
		op = "noticeArticle"
		args = map[string]string{"id": id}
	}
	if err := a.call(op, args, &list); err != nil {
		return page{}, err
	}
	a.page = op
	title := tr("全部公告")
	if id != "" {
		title = tr("公告")
	}
	p := a.frame(title)
	if len(list) == 0 {
		p.note(yn(id == "", tr("暂无公告"), tr("公告已下架或不可见")))
	}
	for _, b := range list {
		if id == "" {
			p.button(yn(b.Read == 0, "● ", "")+b.Title+" · "+date(b.Starts), "noticeArticle:"+b.ID)
			continue
		}
		if b.ID != id {
			continue
		}
		p.heading(b.Title)
		p.note(b.heading() + " · " + date(b.Starts))
		p.label(b.Body)
		if b.Opened == 0 {
			if err := a.call("noticeArticleRead", map[string]any{"id": b.ID, "round": b.Round, "revision": b.Revision, "read": true}, nil); err != nil {
				if b.Read == 0 {
					p.note(tr("已读状态同步失败"))
					p.button(tr("重试"), "noticeArticle:"+id)
				}
			} else {
				if a.alerts.banner.ID == b.ID {
					a.alerts.banner = desktopAnnouncement{}
				}
				a.alerts.next = time.Time{}
			}
		}
	}
	if id != "" {
		p.button(tr("全部公告"), "noticeAnnouncements")
	}
	p.button(tr("返回消息中心"), "inbox")
	return p, nil
}

// Only an actually displayed home banner can request the single account
// prompt. Background polling and other pages must not steal it.
func (a *app) showAnnouncement(p page, displayed string) page {
	b := a.alerts.banner
	if !p.keep || displayed == "" || a.page != "home" || b.ID != displayed || a.alerts.shown == b.Revision && a.alerts.lastID == b.ID || time.Now().Before(a.alerts.retry) {
		return p
	}
	var result struct {
		Prompt bool
		Retry  int64
	}
	if err := a.call("noticeArticleView", map[string]any{"id": b.ID, "round": b.Round, "revision": b.Revision}, &result); err != nil {
		a.alerts.retry = time.Now().Add(30 * time.Second)
		return p
	}
	if result.Retry > 0 {
		a.alerts.retry = time.Unix(result.Retry, 0)
		return p
	}
	a.alerts.shown, a.alerts.lastID = b.Revision, b.ID
	if !result.Prompt {
		return p
	}
	a.page = "noticePrompt"
	prompt := a.frame(tr("紧急公告"))
	prompt.heading(b.Title)
	prompt.primary(tr("查看公告"), "noticeArticle:"+b.ID)
	prompt.button(tr("稍后查看"), "home")
	return prompt
}
