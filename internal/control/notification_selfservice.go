package control

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"net/url"
	"strings"
)

// One-to-one chat only. No user id argument, arbitrary redirect, session
// transfer, checkout or device changes from Telegram.
func botSelfService(ctx context.Context, tx pgx.Tx, bot, identity int64, chat string, cmd string, now int64) (string, error) {
	var plan, expires, total, used, left, origin, language, uid string
	var devices, cap, unread int
	var active bool
	err := tx.QueryRow(ctx, `SELECT a.id,p.name,
 CASE WHEN a.expires>0 THEN to_char(to_timestamp(a.expires) AT TIME ZONE 'Asia/Shanghai','YYYY-MM-DD HH24:MI')||' UTC+8' ELSE '—' END,
 a.expires>$4,notice_data_size(p.quota+a.bonus_bytes),notice_data_size(a.used),notice_data_size(p.quota+a.bonus_bytes-a.used),
 (SELECT count(*) FROM active_devices WHERE account_id=a.id),p.device_limit,
 (SELECT count(*) FROM notification_messages WHERE recipient=a.id AND visible AND audience='user' AND `+inboxOnly+` AND read_at=0 AND ann_inbox(recipient,'',resource,ann_round,$4)),
 coalesce((SELECT coalesce(nullif(urls->>'member',''),urls->>'website') FROM platform_origins WHERE singleton),''),
 coalesce((SELECT config->>'language' FROM notification_preferences WHERE account_id=a.id),'zh')
 FROM notification_bindings b JOIN accounts a ON a.id=b.account_id JOIN account_plans p ON p.account_id=a.id
 WHERE b.bot=$1 AND b.identity_id=$2 AND b.chat=$3 AND NOT a.suspended AND a.closed_at=0`, bot, identity, chat, now).Scan(&uid, &plan, &expires, &active, &total, &used, &left, &devices, &cap, &unread, &origin, &language)
	if errors.Is(err, pgx.ErrNoRows) {
		return "请在 FastCat 个人设置中获取一次性绑定链接。", nil
	}
	if err != nil {
		return "", err
	}
	text := func(zh, en string) string {
		if language == "en" {
			return en
		}
		return zh
	}
	link := func(tab string) string {
		u, err := url.Parse(origin)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(origin, "\n\r\t ") {
			return ""
		}
		href := "\nhttps://" + u.Host + "/#/member"
		if tab != "" {
			href += "?tab=" + tab
		}
		return href
	}
	switch cmd {
	case "/info", "/plan":
		status := text("未生效或已到期", "Inactive or expired")
		if active {
			status = text("有效", "Active")
		}
		return fmt.Sprintf(text("%s · %s\n到期时间 %s\n剩余流量 %s\n授权设备 %d / %d", "%s · %s\nExpires %s\nRemaining %s\nDevices %d / %d"), strings.Join(strings.Fields(plan), " "), status, expires, left, devices, cap), nil
	case "/traffic":
		return fmt.Sprintf(text("本周期已用 %s / %s，剩余 %s。", "Used %s / %s this cycle. Remaining %s."), used, total, left), nil
	case "/devices":
		return fmt.Sprintf(text("授权设备 %d / %d，登录会员中心管理设备。", "Authorized devices %d / %d. Sign in to manage devices."), devices, cap) + link("account"), nil
	case "/renew":
		return text("前往会员中心的套餐商店，选择周期并核对续费金额。", "Open the store to choose a period and confirm the renewal price.") + link("shop"), nil
	case "/orders":
		var pending int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM orders WHERE account_id=$1 AND status='pending' AND expires>$2", uid, now).Scan(&pending); err != nil {
			return "", err
		}
		return fmt.Sprintf(text("待支付订单 %d 笔，登录会员中心查看订单。", "Pending orders %d. Sign in for details."), pending) + link("orders"), nil
	case "/support":
		return text("前往会员中心联系在线客服。", "Contact support in your account.") + link("help"), nil
	case "/settings":
		return text("前往设备与账户，设置通知渠道、语言和免打扰时间。", "Open account settings for channels, language and quiet hours.") + link("account"), nil
	case "/inbox":
		return fmt.Sprintf(text("消息中心还有 %d 条未读，登录查看详情。", "You have %d unread messages. Sign in to view them."), unread) + link(""), nil
	default:
		return text("FastCat 自助服务\n/plan 套餐与到期时间\n/traffic 流量\n/devices 设备数\n/orders 订单\n/renew 续费\n/inbox 未读消息\n/settings 通知偏好\n/support 在线客服\n/unbind 解除绑定", "FastCat\n/plan Plan and expiry\n/traffic Usage\n/devices Devices\n/orders Orders\n/renew Renew\n/inbox Unread\n/settings Notifications\n/support Support\n/unbind Unlink"), nil
	}
}
