package control

import (
	"context"
	_ "embed"
	"errors"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

//go:embed notifications.sql
var notificationSchema string

//go:embed notifications_user.sql
var userNotificationSchema string

//go:embed notifications_desk.sql
var deskNotificationSchema string

type noticeText struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}
type noticeSpec struct {
	Name        string     `json:"name"`
	Audience    string     `json:"audience"`
	Destination string     `json:"destination"`
	ZH          noticeText `json:"zh"`
	EN          noticeText `json:"en"`
	Fields      []string   `json:"fields"`
}
type noticeRule struct {
	saved      bool
	Enabled    bool     `json:"enabled"`
	Channels   []string `json:"channels"`
	Mode       string   `json:"mode"`
	Delay      int64    `json:"delay"`
	Cooldown   int64    `json:"cooldown"`
	QuietStart int      `json:"quietStart"`
	QuietEnd   int      `json:"quietEnd"`
	Groups     []int64  `json:"groups"`
	Members    []string `json:"members"`
}
type noticePreferences struct {
	MessageSound *bool    `json:"messageSound,omitempty"`
	SupportSound *bool    `json:"supportSound,omitempty"`
	Marketing    *bool    `json:"announcementMarketing,omitempty"`
	Language     string   `json:"language"`
	Disabled     []string `json:"disabled"`
	Muted        []string `json:"muted"`
	QuietStart   int      `json:"quietStart"`
	QuietEnd     int      `json:"quietEnd"`
	Offset       int      `json:"offset"`
}

var noticeCatalog = map[string]noticeSpec{
	"system.test": {"通知测试", "user", "inbox", noticeText{"通知测试", "这是一条渠道测试消息。"}, noticeText{"Notification test", "Your notification channel is ready."}, []string{}},
}

type noticeEvent struct {
	ID, Created       int64
	Kind, Ref, Target string
	Fields            map[string]string
}

func defaultNoticeRule(k string) noticeRule {
	r := noticeRule{Enabled: true, Channels: []string{"inbox"}, Mode: "parallel", Delay: 300, Groups: []int64{}, Members: []string{}}
	switch k {
	case "system.failed":
		r.Channels = []string{"inbox", "telegram", "mail"}
	case "system.ok", "desktop.alert", "discovery.alert", "rules.alert":
		r.Channels = []string{"inbox", "telegram"}
	case "client.update":
		r.Channels = []string{"inbox", "push"}
	case "announcement.important":
		r.Mode = "unread"
		r.Delay = 600
		r.Channels = []string{"inbox", "push", "telegram"}
	case "announcement.urgent":
		r.Delay = 900
		r.Channels = []string{"inbox", "push", "telegram", "mail"}
	case "announcement.marketing":
		r.Channels = []string{"inbox", "push"}
	case "desk.message", "desk.new", "support.reply", "desk.handoff":
		r.Cooldown = 30
	}
	return r
}

// A tap can only open an authenticated inbox record. System banners do
// not carry business content or a separate, unprotected template.
func (r noticeRule) withInbox() noticeRule {
	if slices.Contains(r.Channels, "push") && !slices.Contains(r.Channels, "inbox") {
		r.Channels = append([]string{"inbox"}, r.Channels...)
	}
	return r
}
func readNoticeRule(ctx context.Context, db channelReader, k string) (r noticeRule, rev int64, err error) {
	err = db.QueryRow(ctx, "SELECT config,revision FROM notification_rules WHERE kind=$1", k).Scan(&r, &rev)
	if errors.Is(err, pgx.ErrNoRows) {
		return defaultNoticeRule(k), 0, nil
	}
	r.saved = true
	return r.withInbox(), rev, err
}

// Older clients could mute chat replies. Respect channel and quiet-hour
// preferences, but never suppress chat delivery via the retired topic.
func (p *noticePreferences) normalizeTopics() {
	p.Muted = slices.DeleteFunc(p.Muted, func(k string) bool { return k == "support.reply" })
}

func noticePrefs(ctx context.Context, db channelReader, uid string) (p noticePreferences, rev int64, err error) {
	err = db.QueryRow(ctx, "SELECT config,revision FROM notification_preferences WHERE account_id=$1", uid).Scan(&p, &rev)
	p.normalizeTopics()
	if errors.Is(err, pgx.ErrNoRows) {
		return noticePreferences{Language: "zh", Muted: []string{}, Disabled: []string{}, Offset: 480}, 0, nil
	}
	return
}
func noticeAllowed(ctx context.Context, db channelReader, uid, audience string) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `SELECT EXISTS(SELECT FROM accounts a LEFT JOIN staff s ON s.account_id=a.id
 WHERE a.id=$1 AND NOT a.suspended AND a.closed_at=0 AND ($2='user' OR (s.enabled AND
 (($2='admin' AND s.role='manager') OR ($2='support' AND (s.role='manager' OR (s.employee AND s.role='support')) AND NOT EXISTS(SELECT FROM notification_duty d WHERE d.staff_id=s.id AND NOT d.seat_enabled))))))`, uid, audience).Scan(&ok)
	return ok, err
}
func noticeTemplate(ctx context.Context, db channelReader, k, channel, lang string) (n noticeText, rev int64, err error) {
	err = db.QueryRow(ctx, "SELECT title,body,revision FROM notification_templates WHERE kind=$1 AND channel=$2 AND language=$3", k, channel, lang).Scan(&n.Title, &n.Body, &rev)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && n.Title == "" {
		n = noticeCatalog[k].ZH
		if lang == "en" {
			n = noticeCatalog[k].EN
		}
		err = nil
	}
	return
}
func fillNotice(n noticeText, spec noticeSpec, data map[string]string) noticeText {
	pairs := []string{}
	for _, key := range spec.Fields {
		val := strings.Join(strings.Fields(data[key]), " ")
		if val == "" {
			val = "—"
		}
		if runes := []rune(val); len(runes) > 300 {
			val = string(runes[:300])
		}
		pairs = append(pairs, "{"+key+"}", val)
	}
	r := strings.NewReplacer(pairs...)
	if data["preview"] == "yes" {
		n.Title = "[测试] " + n.Title
	}
	return noticeText{r.Replace(n.Title), r.Replace(n.Body)}
}

func quietUntil(ts int64, start, end, offset int) int64 {
	if start == end {
		return ts
	}
	day := (ts + int64(offset)*60) % 86400
	a, b := int64(start)*60, int64(end)*60
	if (a < b && day >= a && day < b) || (a > b && (day >= a || day < b)) {
		return ts + (b-day+86400)%86400
	}
	return ts
}
func noticeDue(ts int64, r noticeRule, p noticePreferences) int64 {
	for range 4 {
		next := quietUntil(quietUntil(ts, r.QuietStart, r.QuietEnd, 480), p.QuietStart, p.QuietEnd, p.Offset)
		if ts == next {
			break
		}
		ts = next
	}
	return ts
}

func noticeRecipients(ctx context.Context, tx pgx.Tx, e noticeEvent, spec noticeSpec, r noticeRule) ([]string, error) {
	if e.Target != "" {
		return []string{e.Target}, nil
	}
	if spec.Audience == "user" {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT account_id FROM staff WHERE enabled AND account_id IS NOT NULL AND
 (($1='admin' AND role='manager') OR ($1='support' AND (role='manager' OR (employee AND role='support')) AND NOT EXISTS(SELECT FROM notification_duty d WHERE d.staff_id=staff.id AND NOT d.seat_enabled))) ORDER BY id`, spec.Audience)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// Consume the outbox in a short transaction. Fan-out, inbox and queue all
// commit together, including the decision to suppress an event.
func (s *Server) expandNotice(ctx context.Context, now int64) (bool, error) {
	var found bool
	var eventID int64
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var e noticeEvent
		var raw []byte
		err := tx.QueryRow(ctx, `SELECT id,kind,ref,target,fields,created FROM notification_events WHERE processed=0 AND due<=$1
 ORDER BY due,id FOR UPDATE SKIP LOCKED LIMIT 1`, now).Scan(&e.ID, &e.Kind, &e.Ref, &e.Target, &raw, &e.Created)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		eventID = e.ID
		finish := func(code string) error {
			_, err := tx.Exec(ctx, "UPDATE notification_events SET processed=$2,outcome=$3 WHERE id=$1", e.ID, now, code)
			return err
		}
		spec, ok := noticeCatalog[e.Kind]
		if !ok {
			return finish("unsupported")
		}
		if !e.decode(raw) {
			return finish("invalid")
		}
		rule, _, err := readNoticeRule(ctx, tx, e.Kind)
		if err != nil {
			return err
		}
		if !rule.Enabled {
			return finish("disabled")
		}
		// Only fold default informational notices into the payment receipt.
		// Preserve separately configured channels and standalone adjustments.
		if key := e.Fields["purchase_tx"]; key != "" && !rule.saved && (e.Kind == "plan.changed" || e.Kind == "traffic.reset") {
			paid, _, err := readNoticeRule(ctx, tx, "order.paid")
			if err != nil {
				return err
			}
			if paid.Enabled && slices.Contains(paid.Channels, "inbox") && paid.Cooldown == 0 {
				pref, _, err := noticePrefs(ctx, tx, e.Target)
				if err != nil {
					return err
				}
				if !slices.Contains(pref.Muted, "order.paid") {
					var linked bool
					if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM notification_events WHERE kind='order.paid' AND target=$1 AND fields->>'purchase_tx'=$2)`, e.Target, key).Scan(&linked); err != nil {
						return err
					}
					if linked {
						return finish("merged")
					}
				}
			}
		}
		if hold, err := holdConversation(ctx, tx, e, now); hold || err != nil {
			return err
		}
		users, err := noticeRecipients(ctx, tx, e, spec, rule)
		if err != nil {
			return err
		}
		var routes map[string]string
		if spec.Audience == "admin" && slices.Contains(rule.Channels, "telegram") && e.Target == "" {
			routes, err = s.groupRoutes(ctx, tx, e, rule.Groups)
			if err != nil {
				return err
			}
			for uid := range routes {
				users = append(users, uid)
			}
		}
		count := 0
		for _, uid := range users {
			yes, err := s.fanOutNotice(ctx, tx, e, spec, rule, uid, routes[uid], now)
			if err != nil {
				return err
			}
			if yes {
				count++
			}
		}
		if count == 0 {
			return finish("suppressed")
		}
		return finish("expanded")
	})
	// A transient dependency or a bad saved rule must not pin the head
	// of the queue. Fan-out has rolled back. Another replica may already
	// have succeeded or rescheduled it, so compare the current state.
	if err != nil && eventID != 0 && ctx.Err() == nil {
		_, _ = s.DB.Exec(ctx, `UPDATE notification_events SET due=$2,outcome='retrying'
 WHERE id=$1 AND processed=0 AND due<=$3`, eventID, now+30, now)
	}
	if found && err == nil {
		wakeQueue(s.deliveryWake)
	}
	return found, err
}

func (s *Server) fanOutNotice(ctx context.Context, tx pgx.Tx, e noticeEvent, spec noticeSpec, r noticeRule, uid, groupTag string, now int64) (bool, error) {
	group := strings.HasPrefix(uid, "group:")
	if !group {
		ok, err := noticeAllowed(ctx, tx, uid, spec.Audience)
		if err != nil || !ok || len(r.Members) > 0 && !slices.Contains(r.Members, uid) {
			return false, err
		}
	}
	if ok, err := freshIncident(ctx, tx, e.Kind, uid, e.Fields); err != nil || !ok {
		return false, err
	}
	if ok, err := freshConversation(ctx, tx, e.Kind, uid, e.Fields, now); err != nil || !ok {
		return false, err
	}
	if ok, err := userNoticeFresh(ctx, tx, e.Kind, uid, e.Fields, now); err != nil || !ok {
		return false, err
	}
	p, _, err := noticePrefs(ctx, tx, preferenceOwner(uid, spec.Audience))
	if err != nil {
		return false, err
	}
	if slices.Contains(p.Muted, e.Kind) {
		if !retainServiceRecord(e.Kind) || !slices.Contains(r.Channels, "inbox") {
			return false, nil
		}
		r.Channels = []string{"inbox"}
	}
	if r.Cooldown > 0 && e.Fields["preview"] != "yes" {
		if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "notify/"+e.Kind+"/"+uid); err != nil {
			return false, err
		}
		recent, err := recentNotice(ctx, tx, e, uid, now-r.Cooldown)
		if err != nil || recent {
			return false, err
		}
	}
	var readAt int64
	var annRound any
	var publication announcement
	if isAnn(e.Kind, e.Fields) {
		a, seen, ok, err := prepareAnn(ctx, tx, e, uid, now)
		if err != nil || !ok {
			return false, err
		}
		if !a.matchesEvent(e.Kind) {
			return false, nil
		}
		publication = a
		e.Fields["headline"] = a.headline(p.Language)
		r = a.Policy.delivery(r)
		if err := a.campaign(ctx, tx, uid, now, p, &r); err != nil {
			return false, err
		}
		annRound = a.Round
		readAt = seen
	}
	var rewardID any
	target := spec.Destination
	if raw := e.Fields["reward_id"]; raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 1 {
			return false, nil
		}
		ok, err := s.currentReward(ctx, tx, uid, e.Fields, now, &readAt)
		if err != nil || !ok {
			return false, err
		}
		rewardID = id
		if err := tx.QueryRow(ctx, "SELECT notice_reward_target($1)", e.Fields["topic"]).Scan(&target); err != nil {
			return false, err
		}
	}
	n, _, err := noticeTemplate(ctx, tx, e.Kind, "inbox", p.Language)
	if err != nil {
		return false, err
	}
	n = fillNotice(n, spec, e.Fields)
	visible := !group && slices.Contains(r.Channels, "inbox") && !slices.Contains(p.Disabled, "inbox")
	if e.Fields["early"] == "yes" {
		if !visible {
			return false, nil
		}
		r.Channels = []string{"inbox"}
	}
	var mid int64
	err = tx.QueryRow(ctx, `INSERT INTO notification_messages(event_id,recipient,audience,title,body,destination,resource,visible,language,created,reward_id,read_at,received,ann_round)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$12,$13) ON CONFLICT DO NOTHING RETURNING id`, e.ID, uid, spec.Audience, n.Title, n.Body, target, e.Fields["resource"], visible, p.Language, e.Created, rewardID, readAt, annRound).Scan(&mid)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	pos := 0
	for _, channel := range r.Channels {
		if readAt > 0 && channel != "inbox" || group && channel != "telegram" || slices.Contains(p.Disabled, channel) {
			continue
		}
		endpoints := []string{""}
		tag := ""
		state, code, due := "queued", "", now
		if channel == "inbox" {
			state, code, due = "accepted", "STORED", now
		} else {
			pos++
			due = noticeChannelDue(now, r, p, pos, visible)
			if publication.ID != "" {
				due = annDeliveryTime(now, r, p, publication.Policy.Level, channel, pos)
			}
			if channel == "mail" {
				_, tag, err = s.mailTarget(ctx, tx, uid)
				if err != nil {
					return false, err
				}
				ok, err := claimReminder(ctx, tx, e, uid)
				if err != nil {
					return false, err
				}
				if !ok {
					state, code = "skipped", "ALREADY_QUEUED"
				}
			}
			if channel == "push" {
				if e.Kind == "client.update" && e.Fields["preview"] != "yes" {
					endpoints, err = releaseEndpoints(ctx, tx, e.Fields, uid, now)
					if err != nil {
						return false, err
					}
				} else if publication.ID != "" {
					endpoints, err = publication.Policy.endpoints(ctx, tx, uid, now)
					if err != nil {
						return false, err
					}
				} else {
					endpoints, err = noticeBindings(ctx, tx, uid, spec.Audience, now, r.Mode)

					if err != nil {
						return false, err
					}
				}
				if len(endpoints) == 0 {
					state, code, endpoints = "skipped", "NO_DEVICE", []string{""}
				}
			}
			if channel == "telegram" {
				if group {
					endpoints = []string{strings.TrimPrefix(uid, "group:")}
					tag = groupTag
				} else {
					bot, linked, chat, err := boundTelegram(ctx, tx, uid)
					if errors.Is(err, pgx.ErrNoRows) {
						state, code = "skipped", "NOT_BOUND"
					} else if err != nil {
						return false, err
					} else {
						tag = s.noticeTarget("telegram", chat)
						endpoints = []string{strconv.FormatInt(bot, 10) + "/" + strconv.FormatInt(linked, 10)}
					}
				}
			}
		}
		for _, ep := range endpoints {
			if _, err = tx.Exec(ctx, `INSERT INTO notification_deliveries(message_id,channel,endpoint,position,mode,state,due,updated,code,address_tag)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT DO NOTHING`, mid, channel, ep, pos, r.Mode, state, due, now, code, tag); err != nil {
				return false, err
			}
		}
	}
	return true, nil
}

// Keep scheduling and inbox visibility independent of network latency.
// Each transport has a dedicated worker plus one shared overflow worker.
// Multiple replicas coordinate with the same short SKIP LOCKED claims.
func (s *Server) RunNotifications(ctx context.Context) {
	var wg sync.WaitGroup
	for _, run := range []func(context.Context){s.scheduleNotifications, s.scheduleOffers, s.runNoticeCloud, s.runTelegram} {
		wg.Go(func() { run(ctx) })
	}
	wg.Go(func() { noticeWorker(ctx, "announcement", nil, s.issueAnnouncement) })
	wg.Go(func() { noticeWorker(ctx, "outbox", s.noticeWake, s.expandNotice) })
	for _, channel := range []string{"mail", "telegram", "push", ""} {
		wg.Go(func() {
			var wake <-chan struct{}
			if channel == "push" {
				wake = s.deliveryWake
			}
			noticeWorker(ctx, "delivery", wake, func(ctx context.Context, now int64) (bool, error) {
				return s.deliverNoticeChannel(ctx, now, channel)
			})
		})
	}
	wg.Wait()
}

// Coalesce bursts. Workers drain durable jobs and retain their periodic recovery scan.
func wakeQueue(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func noticeWorker(ctx context.Context, label string, wake <-chan struct{}, work func(context.Context, int64) (bool, error)) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		for range 100 {
			yes, err := work(ctx, time.Now().Unix())
			if err != nil && ctx.Err() == nil {
				log.Printf("notification %s unavailable (%T)", label, err)
			}
			if err != nil || !yes || ctx.Err() != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-tick.C:
		}
	}
}
