package main

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/sdk/client"
)

func (p page) homePage() bool { return p.root && p.section == "home" }

const (
	desktopWidth     = 860
	desktopHeight    = 680
	homeWidth        = 520
	homeInfoHeight   = 146
	homePowerSize    = 168
	homeSegmentWidth = 260
	slideInterval    = 3 * time.Second
)

type homeOption struct {
	id, title, hint string
	checked, locked bool
}

func (a *app) homeOptions() []homeOption {
	if !a.status.Logged {
		return nil
	}
	var menu []homeOption
	if !a.lab {
		locked := a.status.Connected || a.status.Recovering || !a.restoreAt.IsZero()
		menu = append(menu, homeOption{"full-tunnel", tr("系统隧道 (TUN)"), tr("接管系统流量，连接失败时不切换到代理。"), a.fullTunnel, locked})
		if !a.fullTunnel {
			menu = append(menu, homeOption{"adapter", tr("虚拟网卡 · 指定网段"), tr("仅处理已配置的网段。系统默认路由不变。"), a.adapter, locked})
		}
	}
	if a.status.Connected && !a.adapter && a.status.Proxy != "" {
		menu = append(menu, homeOption{id: "copy:proxy", title: tr("本地 HTTP 代理    ") + a.status.Proxy, hint: a.status.Proxy})
	}
	return append(menu, homeOption{id: "home", title: tr("刷新账户")})
}

// Re-check live state on the worker. Selecting a stale option must never
// discard a pending restore or change the transport of a running tunnel.
func (a *app) canChangeTransport(id string) bool {
	if id != "full-tunnel" && id != "adapter" {
		return false
	}
	for _, option := range a.homeOptions() {
		if option.id == id && !option.locked {
			return true
		}
	}
	return false
}

type homeLatency struct {
	version string
	samples map[string]client.Latency
}

// Use results already collected by the route picker. No probe on render.
func (a *app) homeDelay() string {
	n := a.overview.Network
	if a.homeSamples.version != n.Version || len(a.homeSamples.samples) == 0 {
		return ""
	}
	report := latencyReport{Lines: a.homeSamples.samples}
	id := a.selected
	if a.status.Connected && !a.status.Recovering {
		id = a.status.Line
	} else if a.group != "" {
		for _, g := range client.RouteDirectory(n).Sections {
			if g.ID == a.group {
				for _, key := range g.Lines {
					if _, ok := report.Lines[key]; ok {
						return a.groupLatency(report, g)
					}
				}
			}
		}
		return ""
	}
	for _, l := range n.Lines {
		if l.ID == id {
			if _, ok := report.Lines[id]; ok {
				return a.latencyText(report, id)
			}
		}
	}
	return ""
}

type homePreview struct {
	id, text        string
	round, revision int64
	english         bool
	retry           time.Time
}

func (v homePreview) matches(c desktopAnnouncement) bool {
	return v.id == c.ID && v.round == c.Round && v.revision == c.Revision && v.english == useEnglish.Load()
}

type homeSlide struct {
	article      desktopAnnouncement
	preview      homePreview
	index, count int
}

func (s homeSlide) text() string {
	if s.preview.text != "" {
		return s.preview.text
	}
	return tr("查看公告")
}
func (s homeSlide) title() string {
	return strings.Join(strings.Fields(s.article.title()), " ")
}
func (s homeSlide) fresh() bool { return s.article.Seen == 0 && s.article.Read == 0 }
func (s homeSlide) dateLabel() string {
	if s.article.Starts <= 0 {
		return tr("全部公告") + "  ›"
	}
	return date(s.article.Starts) + "  ›"
}

func (v *homePreview) load(b desktopArticle) {
	if !v.matches(b.desktopAnnouncement) {
		return
	}
	runs := b.Runs
	if v.english && b.RunsEN != nil {
		runs = b.RunsEN
	}
	var body strings.Builder
	if runs == nil {
		body.WriteString(localized(b.Body, b.BodyEN))
	}
	for _, r := range runs {
		body.WriteString(r.Text)
		if body.Len() >= 1024 {
			break
		}
	}
	text := []rune(strings.Join(strings.Fields(body.String()), " "))
	if len(text) > 200 {
		text = append(text[:199], '…')
	}
	v.text = string(text)
	v.retry = time.Time{}
}

// Only the signed detail response can supply an excerpt. A preview never
// updates the article receipt, navigation stack or saved credentials.
func (a *app) previewSlide(id string) (page, error) {
	p := page{keep: true}
	if !a.status.Logged || a.page != "home" {
		return p, nil
	}
	var info page
	if !a.homeNews(&info) {
		return a.home()
	}
	s := info.slide
	c := s.article
	if c.ID != id {
		p.slide = s
		return p, nil
	}
	v := s.preview
	if !v.matches(c) || (!v.retry.IsZero() && !time.Now().Before(v.retry)) {
		v = homePreview{id: c.ID, round: c.Round, revision: c.Revision, english: useEnglish.Load(), retry: time.Now().Add(time.Minute)}
		var list []desktopArticle
		err := a.call("noticeArticle", map[string]string{"id": id}, &list)
		if !a.status.Logged {
			return a.open("login")
		}
		if err != nil && (a.core == nil || errors.Is(err, errVault)) {
			return page{}, err
		}
		if err == nil && len(list) == 1 {
			v.load(list[0])
		}
		if a.alerts.previews == nil {
			a.alerts.previews = make(map[string]homePreview)
		}
		a.alerts.previews[id] = v
		s.preview = v
	}
	p.slide = s
	return p, nil
}

func validSlideAction(arg string) bool {
	i, err := strconv.Atoi(arg)
	return arg == "next" || arg == "prev" || (err == nil && i >= 0 && i < 5)
}
func (a *app) rotateHome(direction string) (page, error) {
	var p page
	if !a.homeNews(&p) {
		return a.home()
	}
	switch direction {
	case "next":
		a.alerts.position++
	case "prev":
		a.alerts.position--
	default:
		i, err := strconv.Atoi(direction)
		if err != nil || i < 0 || i >= p.slide.count {
			return page{keep: true}, nil
		}
		a.alerts.position = i
	}
	var updated page
	if !a.homeNews(&updated) || updated.slide.count != p.slide.count {
		return a.home()
	}
	return page{keep: true, slide: updated.slide}, nil
}

func homeNewsAction(id string) bool {
	return strings.HasPrefix(id, "@homePreview:") || strings.HasPrefix(id, "noticeRotate:")
}
func (w *window) scheduleSlide() {
	w.changeSlide = time.Time{}
	if s := w.current.slide; s != nil && (s.count > 1 || s.article.Ends > 0) {
		w.changeSlide = time.Now().Add(slideInterval)
	}
}
func (w *window) advanceSlide(now time.Time) {
	s := w.current.slide
	if s == nil {
		return
	}
	if !w.changeSlide.IsZero() && !now.Before(w.changeSlide) {
		w.changeSlide = now.Add(slideInterval)
		if s.count > 1 || (s.article.Ends > 0 && s.article.Ends <= now.Unix()) {
			w.send("noticeRotate:next", nil)
			return
		}
	}
	if !s.preview.matches(s.article) || (!s.preview.retry.IsZero() && !now.Before(s.preview.retry)) {
		w.send("@homePreview:"+s.article.ID, nil)
	}
}

// Each page indicator is a native control. Rebuild only if an expiry has
// changed the number of controls. Normal rotations keep focus and scroll.
func (w *window) updateSlide(s *homeSlide) {
	rows := s.rows()
	update := func(p *page) bool {
		if p.slide == nil || len(p.rows) < len(rows) {
			return false
		}
		p.slide = s
		copy(p.rows, rows)
		return true
	}
	if r := w.current.roots; r != nil {
		home := r.views["home"]
		if update(&home) {
			r.views["home"] = home
		}
	}
	previous := w.current.slide
	if update(&w.current) {
		w.scheduleSlide()
		if previous.count != s.count {
			w.ui.display(w.current)
			return
		}
		w.ui.display(page{keep: true, slide: s, badges: w.current.badges})
	}
}
