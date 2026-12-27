package main

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type deskMessage struct {
	ID, Created, Read, Received              int64
	Kind, Title, Body, Destination, Resource string
}
type desktopNotices struct {
	retry          time.Time
	lastID         string
	shown          int64
	stamp          string
	banner         desktopAnnouncement
	unified        bool
	ids            []int64
	unread         int
	latest, before int64
	next           time.Time
	prefs          noticeProfile
}
type noticeProfile struct {
	Revision int64 `json:"revision"`
	Prefs    struct {
		Marketing  bool     `json:"announcementMarketing"`
		Language   string   `json:"language"`
		Disabled   []string `json:"disabled"`
		Muted      []string `json:"muted"`
		QuietStart int      `json:"quietStart"`
		QuietEnd   int      `json:"quietEnd"`
		Offset     int      `json:"offset"`
	} `json:"preferences"`
}

func (a *app) noticeTick(p page) (page, error) {
	if !a.status.Logged || a.page == "update" || time.Now().Before(a.alerts.next) {
		return p, nil
	}
	a.alerts.next = time.Now().Add(15 * time.Second)
	var r struct {
		Unread              int
		Rewards             bool
		Latest              int64
		Alerts              []int64
		AnnouncementVersion string
		Announcement        desktopAnnouncement
	}
	if err := a.call("noticeSync", map[string]any{"platform": a.target.Platform, "local": true}, &r); err != nil {
		if !a.status.Logged {
			return a.open("login")
		}
		if a.core == nil || errors.Is(err, errVault) {
			return p, err
		}
		return p, nil
	}
	changed := a.alerts.stamp != r.AnnouncementVersion || a.alerts.unified != r.Rewards || a.alerts.unread != r.Unread || a.alerts.latest != r.Latest
	if r.Announcement.ID != a.alerts.banner.ID || r.Announcement.Revision != a.alerts.banner.Revision {
		a.alerts.retry = time.Time{}
	}
	a.alerts.stamp = r.AnnouncementVersion
	a.alerts.banner = r.Announcement
	a.alerts.unified = r.Rewards
	a.alerts.unread, a.alerts.latest = r.Unread, r.Latest
	if changed && p.keep {
		switch a.page {
		case "home":
			fresh, err := a.home()
			if err != nil {
				return p, err
			}
			fresh.notice = p.notice
			p = fresh
		case "profile":
			fresh := a.profile()
			fresh.notice = p.notice
			p = fresh
		case "noticePrompt":
			if a.alerts.banner.ID != a.alerts.lastID {
				return a.open("home")
			}
		case "noticeAnnouncements":
			return a.announcements("")
		case "inbox":
			if a.alerts.before == 0 {
				return a.inbox(0)
			}
		}
	}
	if len(r.Alerts) > 0 && a.page != "inbox" && a.page != "notice" {
		p.alert = true
		if len(r.Alerts) == 1 {
			p.alertID = r.Alerts[0]
		}
		if p.notice == "" {
			p.notice = tr("消息中心") + " · " + tr("消息已更新")
		}
	}
	return p, nil
}
func (a *app) noticesButton(p *page) {
	n := a.alerts.unread
	if !a.alerts.unified {
		n += a.overview.Marketing.Unread
	}
	label := tr(fcInbox)
	if n > 0 {
		label += " · " + strconv.Itoa(n)
	}
	p.shortcut = item{kind: "button", text: label, id: "inbox"}
}
func (a *app) deskMessages(before, id int64, read bool) ([]deskMessage, error) {
	var feed struct {
		Items   []deskMessage
		Unread  int
		Rewards bool
	}
	if err := a.call("noticePage", map[string]any{"before": before, "message": id}, &feed); err != nil {
		return nil, err
	}
	ids := []int64{}
	for _, m := range feed.Items {
		// The signed article and the focused chat acknowledge their own
		// content after rendering. Opening an alert is not a read receipt.
		if read && (m.Destination == "announcement" && m.Resource != "" || a.supportNotice(m)) {
			continue
		}
		if read && m.Read == 0 || !read && m.Received == 0 {
			ids = append(ids, m.ID)
		}
	}
	if len(ids) > 0 {
		if err := a.call("noticeReceipt", map[string]any{"ids": ids, "read": read}, nil); err != nil {
			return nil, err
		}
		if read {
			feed.Unread = max(0, feed.Unread-len(ids))
		}
	}
	a.alerts.unified = feed.Rewards
	a.alerts.unread = feed.Unread
	return feed.Items, nil
}
func (a *app) inbox(before int64) (page, error) {
	if err := a.ensureAnnouncementVersion(); err != nil {
		return page{}, err
	}
	items, err := a.deskMessages(before, 0, false)
	if err != nil {
		return page{}, err
	}
	a.page = "inbox"
	a.alerts.before = before
	a.alerts.ids = nil
	for _, m := range items {
		if m.Read == 0 {
			a.alerts.ids = append(a.alerts.ids, m.ID)
		}
	}
	p := a.frame(tr("消息中心"))
	p.heading(tr("未读") + " · " + strconv.Itoa(a.alerts.unread))
	p.button(tr("全部公告"), "noticeAnnouncements")
	p.button(tr("通知偏好"), "noticeSettings")
	if v := a.overview.Marketing; !a.alerts.unified && len(v.Items) > 0 {
		p.button(tr("旧版权益消息")+" · "+strconv.Itoa(v.Unread), "news")
	}
	if before > 0 {
		p.button(tr("查看最新消息"), "inbox")
	}
	if slices.ContainsFunc(items, func(m deskMessage) bool { return m.Read == 0 }) {
		p.primary(tr("本页标为已读"), "noticeMark")
	}
	if len(items) == 0 {
		p.note(tr("暂无记录"))
	}
	for _, m := range items {
		p.button(yn(m.Read == 0, "● ", "")+m.Title+" · "+date(m.Created), "notice:"+strconv.FormatInt(m.ID, 10))
	}
	if len(items) == 50 {
		p.button(tr("下一页"), "noticeNext:"+strconv.FormatInt(items[len(items)-1].ID, 10))
	}
	p.button(tr("返回"), "profile")
	return p, nil
}
func (a *app) noticeTarget(dest string) string {
	switch dest {
	case "orders", "devices", "coupons", "home", "store", "invite":
		return dest
	case "support":
		if a.status.Remote.Features.Support {
			return dest
		}
	case "gifts":
		return "giftHistory"
	}
	return ""
}
func (a *app) supportNotice(m deskMessage) bool {
	return m.Kind == "support.reply" && m.Destination == "support" && a.status.Remote.Features.Support
}

func (a *app) viewNotice(id int64, alert bool) (page, error) {
	items, err := a.deskMessages(0, id, !alert)
	if err != nil {
		return page{}, err
	}
	if len(items) != 1 || items[0].ID != id {
		return a.inbox(0)
	}
	m := items[0]
	if a.supportNotice(m) {
		// Never trust a native payload or an old resource as a thread ID.
		// Always resolve the signed-in member's current conversation.
		return a.open("support")
	}
	if alert {
		return a.inbox(0)
	}
	if m.Kind == "client.update" {
		return a.handle(event{action: "check"})
	}
	if m.Destination == "announcement" && m.Resource != "" {
		return a.announcements(m.Resource)
	}
	a.page = "notice"
	p := a.frame(tr("消息中心"))
	p.heading(m.Title)
	p.note(time.Unix(m.Created, 0).Format("2006-01-02 15:04"))
	p.label(m.Body)
	if target := a.noticeTarget(m.Destination); target != "" {
		p.primary(tr(map[string]string{"orders": "订单记录", "devices": "设备管理", "coupons": "优惠券", "home": "首页", "store": "商店", "invite": "邀请", "support": "在线客服", "giftHistory": "礼品卡记录"}[target]), target)
	}
	p.button(tr("返回消息中心"), "noticeBack")
	return p, nil
}

type noticeOption struct {
	label   string
	values  []string
	channel bool
}

var noticeOptions = []noticeOption{
	{"客户端推送", []string{"push"}, true}, {"邮件通知", []string{"mail"}, true}, {"Telegram 私聊", []string{"telegram"}, true},
	{"安全与设备", []string{"account.security", "account.device", "account.revoked", "account.welcome", "account.rights"}, false},
	{"套餐与流量", []string{"plan.expiring", "plan.expired", "plan.changed", "traffic.low", "traffic.empty", "traffic.reset"}, false},
	{"订单与支付", []string{"order.paid", "order.refund"}, false}, {"在线客服", []string{"support.reply"}, false},
	{"公告提醒", []string{"announcement.normal", "announcement.important", "announcement.urgent"}, false},
	{"权益与活动", []string{"marketing.coupon", "marketing.gift", "marketing.referral", "marketing.promotion", "marketing.expiry", "marketing.update"}, false},
}

func (o noticeOption) on(p *noticeProfile) bool {
	vals := p.Prefs.Muted
	if o.channel {
		vals = p.Prefs.Disabled
	}
	return slices.ContainsFunc(o.values, func(v string) bool { return !slices.Contains(vals, v) })
}
func (o noticeOption) toggle(p *noticeProfile) {
	dst := &p.Prefs.Muted
	if o.channel {
		dst = &p.Prefs.Disabled
	}
	on := o.on(p)
	*dst = slices.DeleteFunc(slices.Clone(*dst), func(v string) bool { return slices.Contains(o.values, v) })
	if on {
		*dst = append(*dst, o.values...)
	}
}
func noticeHM(n int) string { return fmt.Sprintf("%02d:%02d", n/60, n%60) }
func noticeMinute(s string, old int) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return old, nil
	}
	d, err := time.Parse("15:04", s)
	if err != nil || d.Format("15:04") != s {
		return 0, errors.New("invalid_input")
	}
	return d.Hour()*60 + d.Minute(), nil
}
func (a *app) noticeSettings() (page, error) {
	var v noticeProfile
	if err := a.call("noticePreferences", nil, &v); err != nil {
		return page{}, err
	}
	var bot struct{ Enabled, Linked bool }
	if err := a.call("noticeBot", nil, &bot); err != nil && (!a.status.Logged || a.core == nil) {
		return page{}, err
	}
	a.alerts.prefs = v
	a.page = "noticeSettings"
	p := a.frame(tr("通知偏好"))
	for i, o := range noticeOptions {
		if i == 0 {
			p.heading(tr("接收通知"))
		}
		if i == 3 {
			p.heading(tr("消息类型"))
		}
		p.button(tr(o.label)+" · "+yn(o.on(&v), tr("已开启"), tr("已关闭")), "noticeToggle:"+strconv.Itoa(i))
	}
	z := v.Prefs
	p.button(tr("接收营销公告提醒")+" · "+yn(z.Marketing, tr("已开启"), tr("已关闭")), "noticeCampaign")
	p.button(tr("通知语言")+" · "+yn(z.Language == "en", "English", "简体中文"), "noticeLang")
	p.button(tr("免打扰")+" · "+noticeHM(z.QuietStart)+" – "+noticeHM(z.QuietEnd)+" UTC"+fmt.Sprintf("%+.2f", float64(z.Offset)/60), "noticeQuiet")
	if bot.Linked {
		p.button(tr("解除 Telegram 绑定"), "noticeDisconnect")
	} else if bot.Enabled {
		p.button(tr("绑定 Telegram"), "noticeLink")
	}
	p.button(tr("返回消息中心"), "inbox")
	return p, nil
}
func (a *app) noticeAction(op, arg string, f map[string]string) (page, error) {
	bad := errors.New("invalid_input")
	if !a.status.Logged {
		return page{}, bad
	}
	v := a.alerts.prefs
	z := &v.Prefs
	switch op {
	case "inbox":
		return a.inbox(0)
	case "noticeAnnouncements":
		return a.announcements("")
	case "noticeArticle":
		if arg == "" {
			return page{}, bad
		}
		return a.announcements(arg)
	case "noticeSettings":
		return a.noticeSettings()
	case "noticeBack":
		return a.inbox(a.alerts.before)
	case "notice", "noticeNext", "noticeAlert":
		id, err := strconv.ParseInt(arg, 10, 64)
		if err != nil || id <= 0 {
			return page{}, bad
		}
		if op == "noticeNext" {
			return a.inbox(id)
		}
		return a.viewNotice(id, op == "noticeAlert")
	case "noticeMark":
		if a.page != "inbox" {
			return page{}, bad
		}
		if len(a.alerts.ids) > 0 {
			if err := a.call("noticeReceipt", map[string]any{"ids": a.alerts.ids, "read": true}, nil); err != nil {
				return page{}, err
			}
		}
		return a.inbox(a.alerts.before)
	}
	if a.page != "noticeSettings" && !(op == "noticeSave" && a.page == "noticeQuiet") && !(op == "noticeUnlink" && a.page == "noticeDisconnect") {
		return page{}, bad
	}
	switch op {
	case "noticeQuiet":
		a.page = op
		p := a.frame(tr("免打扰"))
		p.note(tr("时间相同时关闭免打扰，消息中心仍会保留提醒。"))
		p.field(tr("开始时间")+" · "+noticeHM(z.QuietStart)+" (HH:MM)", "start")
		p.field(tr("结束时间")+" · "+noticeHM(z.QuietEnd)+" (HH:MM)", "end")
		p.primary(tr("保存设置"), "noticeSave")
		p.button(tr("使用本机时区"), "noticeSave:local")
		p.button(tr("返回"), "noticeSettings")
		return p, nil
	case "noticeCampaign":
		z.Marketing = !z.Marketing
	case "noticeToggle":
		i, err := strconv.Atoi(arg)
		if err != nil || i < 0 || i >= len(noticeOptions) {
			return page{}, bad
		}
		noticeOptions[i].toggle(&v)
	case "noticeSave":
		if a.page != "noticeQuiet" {
			return page{}, bad
		}
		var err error
		if z.QuietStart, err = noticeMinute(f["start"], z.QuietStart); err != nil {
			return page{}, err
		}
		if z.QuietEnd, err = noticeMinute(f["end"], z.QuietEnd); err != nil {
			return page{}, err
		}
		if arg == "local" {
			_, offset := time.Now().Zone()
			z.Offset = offset / 60
		}
	case "noticeLang":
		z.Language = yn(z.Language == "en", "zh", "en")
	case "noticeDisconnect":
		a.page = op
		p := a.frame(tr("解除 Telegram 绑定"))
		p.primary(tr("确认解绑"), "noticeUnlink")
		p.button(tr("返回"), "noticeSettings")
		return p, nil
	case "noticeLink", "noticeUnlink":
		if op == "noticeUnlink" && a.page != "noticeDisconnect" {
			return page{}, bad
		}
		var res struct{ URL string }
		var out any
		if op == "noticeLink" {
			out = &res
		}
		if err := a.call(op, map[string]bool{"confirmed": true}, out); err != nil {
			return page{}, err
		}
		if op == "noticeUnlink" {
			return a.noticeSettings()
		}
		u, err := url.Parse(res.URL)
		if err != nil || u.Host != "t.me" || u.Query().Get("start") == "" {
			return page{}, bad
		}
		if err := site(res.URL); err != nil {
			return page{}, err
		}
		p, err := a.noticeSettings()
		p.notice = tr("请在 5 分钟内通过 Telegram 确认绑定。")
		return p, err
	default:
		return page{}, bad
	}
	if err := a.call("noticeSave", v, nil); err != nil {
		return page{}, err
	}
	p, err := a.noticeSettings()
	p.notice = tr("接收设置已保存")
	return p, err
}

// Never replace drafts or dispatch a click while a conflicting action is in flight.
func (w *window) followAlert() {
	if w.pending || w.closing || len(w.current.tabs) == 0 {
		return
	}
	for _, row := range w.current.rows {
		switch row.kind {
		case "entry", "password", "secret":
			return
		}
	}
	if w.current.tracking || w.current.section == "confirm" {
		return
	}
	if w.alertID > 0 {
		w.send("noticeAlert:"+strconv.FormatInt(w.alertID, 10), nil)
		return
	}
	w.send("inbox", nil)
}
