package control

import (
	"context"
	"fastcat.local/platform/api"
	"fmt"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

// Only closed-form requests can use this path. No model-supplied arguments,
// account IDs, SQL or free text can be passed into a lookup.
func deskIntent(text string) string {
	switch strings.Trim(strings.TrimSpace(text), "？?。！!") {
	case "套餐信息", "套餐价格", "有哪些套餐", "在售套餐", "查看套餐", "套餐有哪些", "套餐多少钱":
		return "store"
	case "Current plan", "Data remaining", "我的套餐", "当前套餐", "我的套餐什么时候到期", "剩余流量", "我的流量", "还剩多少流量", "我的套餐还有多久到期", "我的套餐还有多久到期呢", "流量查询", "套餐到期时间", "我的套餐还有多少流量":
		return "plan"
	case "Orders", "订单记录", "我的订单", "最近订单", "订单状态", "查询订单", "查询订单状态":
		return "order"
	case "我的设备", "设备数量", "设备使用情况", "设备上限":
		return "devices"
	case "可用节点", "我的节点", "有哪些可用节点", "节点状态":
		return "nodes"
	case "客户端版本", "最新版本", "客户端下载", "下载地址":
		return "versions"
	}
	return ""
}
func deskInputRisk(text string) string {
	if deskIntent(text) != "" {
		return ""
	}
	return deskRisk(text)
}
func (s *Server) businessReply(ctx context.Context, thread, intent string) (string, error) {
	switch intent {
	case "versions":
		files, e := s.publicFiles(ctx)
		if e != nil {
			return "", e
		}
		if len(files) == 0 {
			return "当前暂无公开发布的客户端版本。", nil
		}
		lines := []string{"官网公开下载版本"}
		for _, x := range files {
			lines = append(lines, x.Platform+" · "+x.Version)
		}
		return strings.Join(lines, "\n") + "\n请前往官网下载中心选择对应平台。", nil
	case "store":
		data, e := s.publicCatalog(&request{Context: ctx})
		if e != nil {
			return "", e
		}
		plans := data.([]api.PublicPlan)
		if len(plans) == 0 {
			return "当前暂无在售套餐。", nil
		}
		lines := []string{"在售套餐（公开价格）"}
		for _, p := range plans[:min(len(plans), 8)] {
			v := p.Offer.Periods[0]
			lines = append(lines, fmt.Sprintf("%s · %.2f 元 / %d 个月 · %d 台设备", p.Name, float64(v.Total)/100, v.Months, p.Devices))
		}
		return strings.Join(lines, "\n") + "\n个人优惠及完整列表请查看商店。", nil
	}
	if thread == "" {
		return "请登录会员账号后查询。", nil
	}
	var account string
	e := s.DB.QueryRow(ctx, "SELECT coalesce(account_id,'') FROM support_threads WHERE id=$1 AND NOT closed", thread).Scan(&account)
	if e != nil {
		return "", e
	}
	if account == "" {
		return "请登录会员账号后查询。", nil
	}
	switch intent {
	case "order":
		var status string
		e = s.DB.QueryRow(ctx, "SELECT status FROM orders WHERE account_id=$1 ORDER BY created DESC,id DESC LIMIT 1", account).Scan(&status)
		if e == pgx.ErrNoRows {
			return "暂未查到您的订单。", nil
		}
		if e != nil {
			return "", e
		}
		state := map[string]string{"paid": "已完成", "pending": "待付款", "cancelled": "已取消", "canceled": "已取消", "expired": "已过期"}[status]
		if state == "" {
			return "请在我的订单中查看最新进度。", nil
		}
		return "最近一笔订单状态为「" + state + "」。如有扣款异常，请联系人工客服。", nil
	case "devices":
		var n, limit int
		e = s.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM devices WHERE account_id=a.id AND NOT revoked),p.device_limit FROM accounts a JOIN plans p ON p.id=a.plan_id WHERE a.id=$1`, account).Scan(&n, &limit)
		return fmt.Sprintf("当前已使用 %d 台设备，设备上限 %d 台。", n, limit), e
	case "nodes":
		var n int
		e = s.DB.QueryRow(ctx, `SELECT count(distinct l.id) FROM accounts a JOIN plans p ON p.id=a.plan_id JOIN authorized_account_lines b ON b.account_id=a.id JOIN available_lines l ON l.id=b.line_id JOIN agents g ON g.id=l.agent_id AND g.enabled WHERE a.id=$1 AND a.expires>$2 AND a.used<p.quota+a.bonus_bytes AND a.plan_id<>'未开通'`, account, time.Now().Unix()).Scan(&n)
		return fmt.Sprintf("面板当前显示您有 %d 个可用节点。实际连接质量请查看客户端节点列表。", n), e
	case "plan":
		var name string
		var expiry, remaining int64
		var none bool
		e = s.DB.QueryRow(ctx, `SELECT p.name,a.expires,greatest(0,p.quota+a.bonus_bytes-a.used),a.plan_id='未开通' FROM accounts a JOIN plans p ON p.id=a.plan_id WHERE a.id=$1`, account).Scan(&name, &expiry, &remaining, &none)
		if e != nil {
			return "", e
		}
		if none {
			return "您还未开通套餐。", nil
		}
		state := "有效"
		if expiry <= time.Now().Unix() {
			state = "已到期"
		} else if remaining == 0 {
			state = "流量已用完"
		}
		return fmt.Sprintf("当前套餐 · %s（%s）\n剩余流量 · %.2f GB\n到期时间 · %s（北京时间）", name, state, float64(remaining)/(1<<30), time.Unix(expiry, 0).In(time.FixedZone("CST", 8*3600)).Format("2006-01-02 15:04")), nil
	}
	return "", bad
}
