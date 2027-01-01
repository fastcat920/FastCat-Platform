package main

import (
	"fmt"
	"strings"
	"time"

	"fastcat.local/platform/sdk/plantext"
)

type desktopAnnouncement struct {
	TitleEN                                     string `json:"title_en"`
	BodyEN                                      string `json:"body_en"`
	Pinned                                      bool
	ID, Title, Body, Level                      string
	Seen                                        int64
	Revision, Round, Starts, Ends, Read, Opened int64
}

func (b desktopAnnouncement) title() string {
	return localized(b.Title, b.TitleEN)
}

func (b desktopAnnouncement) heading() string {
	switch b.Level {
	case "urgent":
		return tr("紧急公告")
	case "important":
		return tr("重要公告")
	case "maintenance":
		return tr("节点维护")
	case "marketing":
		return tr("优惠活动")
	}
	return tr("普通公告")
}

func (a *app) announcementBanner(p *page) {
	b := a.alerts.banner
	if a.page == "store" {
		b = a.alerts.storeBanner
	}
	if b.ID != "" && (b.Ends == 0 || b.Ends > time.Now().Unix()) {
		p.add("button", b.heading()+" · "+strings.Join(strings.Fields(b.title()), " "), "noticeArticle:"+b.ID, "banner-title")
		p.add("button", tr("收起公告"), "noticeDismiss:"+b.ID, "banner-close")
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

type desktopArticle struct {
	desktopAnnouncement
	Runs   []plantext.Run
	RunsEN []plantext.Run `json:"runs_en"`
}

// Retries retain the original route. Only known back actions are accepted.
func articleParent(from, previous string) string {
	if from == "noticeArticle" {
		switch previous {
		case "home", "store", "noticeAnnouncements", "noticeBack":
			return previous
		default:
			return "inbox"
		}
	}
	switch from {
	case "home", "store", "noticeAnnouncements":
		return from
	case "noticePrompt":
		return "home"
	case "inbox", "noticeBack":
		return "noticeBack"
	default:
		return "inbox"
	}
}

func (a *app) announcements(id string) (page, error) {
	if id == "" {
		if err := a.ensureAnnouncementVersion(); err != nil {
			return page{}, err
		}
		var list []desktopAnnouncement
		if err := a.call("noticeAnnouncements", nil, &list); err != nil {
			return page{}, err
		}
		a.page = "noticeAnnouncements"
		p := a.frame(tr("消息中心"))
		p.inboxTabs("noticeAnnouncements")
		if len(list) == 0 {
			p.note(tr("暂无公告"))
		}
		for _, b := range list {
			p.noticeEntry(b.Read == 0, b.title(), b.heading()+" · "+date(b.Starts), "noticeArticle:"+b.ID)
		}
		p.backTo("home")
		return p, nil
	}
	return a.openArticle(id, articleParent(a.page, a.alerts.articleParent))
}

func (a *app) openArticle(id, parent string) (page, error) {
	a.alerts.articleParent = parent
	a.alerts.awaiting = nil
	a.page = "noticeArticle"
	var list []desktopArticle
	err := a.ensureAnnouncementVersion()
	if err == nil {
		err = a.call("noticeArticle", map[string]string{"id": id}, &list)
	}
	if err != nil {
		p := a.frame(tr("公告"))
		p.note(message(err))
		p.button(tr("重试"), "noticeArticle:"+id)
		p.backTo(parent)
		return p, nil
	}
	if len(list) != 1 || list[0].ID != id || list[0].Ends > 0 && list[0].Ends <= time.Now().Unix() {
		return a.displayArticle(nil, false), nil
	}
	return a.displayArticle(&list[0], false), nil
}

func (a *app) displayArticle(b *desktopArticle, retry bool) page {
	p := a.frame(tr("公告"))
	p.backTo(a.alerts.articleParent)
	if b == nil {
		p.note(tr("公告已下架或不可见"))
	} else {
		p.heading(b.title())
		p.note(b.heading() + " · " + date(b.Starts))
		runs := b.Runs
		if useEnglish.Load() && b.RunsEN != nil {
			runs = b.RunsEN
		}
		if len(runs) > 0 {
			var text strings.Builder
			for _, r := range runs {
				text.WriteString(r.Text)
			}
			p.rows = append(p.rows, item{kind: "planText", detail: "article", text: text.String(), runs: runs})
		} else if runs == nil {
			p.label(localized(b.Body, b.BodyEN))
		}
		if retry {
			p.note(tr("已读状态同步失败"))
			p.button(tr("重试"), "noticeArticle:"+b.ID)
		} else if b.Opened == 0 || b.Read == 0 {
			a.alerts.awaiting = b
			p.articleID = b.ID
		}
	}
	if p.shortcut.id != "noticeAnnouncements" {
		p.button(tr("全部公告"), "noticeAnnouncements")
	}
	return p
}

// The UI sends this only after displaying the page in the foreground.
// Its exact round and revision come exclusively from the fetched article.
func (a *app) acknowledgeArticle(id string) (page, error) {
	p := page{keep: true}
	b := a.alerts.awaiting
	if a.page != "noticeArticle" || b == nil || b.ID != id {
		return p, nil
	}
	a.alerts.awaiting = nil
	if b.Ends > 0 && b.Ends <= time.Now().Unix() {
		return a.displayArticle(nil, false), nil
	}
	if err := a.call("noticeArticleRead", map[string]any{"id": b.ID, "round": b.Round, "revision": b.Revision, "read": true}, nil); err != nil {
		return a.displayArticle(b, true), nil
	}
	matches := func(v desktopAnnouncement) bool {
		return v.ID == b.ID && v.Round == b.Round && v.Revision == b.Revision
	}
	for i, c := range a.alerts.cards {
		if matches(c) {
			a.alerts.cards[i].Seen = time.Now().Unix()
		}
	}
	if matches(a.alerts.banner) {
		a.alerts.banner = desktopAnnouncement{}
	}
	if matches(a.alerts.storeBanner) {
		a.alerts.storeBanner = desktopAnnouncement{}
	}
	a.alerts.next = time.Time{}
	return p, nil
}

// Only an actually displayed home banner can request the single account
// prompt. Background polling and other pages must not steal it.
func (a *app) showAnnouncement(p page, displayed string) page {
	b := a.alerts.banner
	if a.page == "store" {
		b = a.alerts.storeBanner
	}
	if a.page == "home" && displayed != "" {
		if b.Level == "urgent" && b.Seen == 0 && a.alerts.lastID != b.ID {
			displayed = b.ID
		} else {
			for _, card := range a.alerts.cards {
				if card.ID == displayed {
					b = card
					break
				}
			}
		}
	}
	if !p.keep || displayed == "" || (a.page != "home" && a.page != "store") || b.ID != displayed || a.alerts.shown == b.Revision && a.alerts.lastID == b.ID || time.Now().Before(a.alerts.retry) {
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
	if !result.Prompt || a.page != "home" || b.Level != "urgent" {
		return p
	}
	a.page = "noticePrompt"
	prompt := a.frame(tr("紧急公告"))
	prompt.heading(b.title())
	prompt.primary(tr("查看公告"), "noticeArticle:"+b.ID)
	prompt.button(tr("稍后查看"), "home")
	return prompt
}

func (s homeSlide) rows() []item {
	heading := s.article.heading()
	if s.fresh() {
		heading += "   NEW"
	}
	return []item{
		{kind: "heading", text: heading, homeCard: true},
		{kind: "button", text: s.title(), id: "noticeArticle:" + s.article.ID, detail: "banner-title", homeCard: true},
		{kind: "button", text: fmt.Sprintf("%d/%d ›", s.index+1, s.count), id: "noticeAnnouncements", detail: "banner-close", homeCard: true},
	}
}

func (a *app) homeNews(p *page) bool {
	now := time.Now()
	x := a.overview.Account
	if a.status.Connected || a.status.Recovering || !a.restoreAt.IsZero() || x.Expires-now.Unix() <= 3*86400 || x.Used >= x.Quota {
		return false
	}
	cards := a.alerts.cards
	if len(cards) == 0 {
		cards = []desktopAnnouncement{a.alerts.banner}
	}
	var live []desktopAnnouncement
	for _, c := range cards {
		if c.ID != "" && (c.Pinned || c.Seen == 0 && c.Read == 0) && (c.Ends == 0 || c.Ends > now.Unix()) {
			live = append(live, c)
		}
	}
	n := len(live)
	if n == 0 {
		return false
	}
	i := (a.alerts.position%n + n) % n
	a.alerts.position = i
	c := live[i]
	p.slide = &homeSlide{article: c, index: i, count: n}
	p.rows = append(p.rows, p.slide.rows()...)
	if v, ok := a.alerts.previews[c.ID]; ok && v.matches(c) {
		p.slide.preview = v
	}
	return true
}
