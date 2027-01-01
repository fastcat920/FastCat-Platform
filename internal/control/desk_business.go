package control

import (
	"context"
	"fastcat.local/platform/api"
	"fmt"
	"github.com/jackc/pgx/v5"
	"regexp"
	"strings"
	"time"
)

// Match the entire normalized request. Unknown qualifiers, identifiers and
// requests to modify data must not be interpreted as self-service lookups.
var queryLead = regexp.MustCompile(`^(?:你好|您好|麻烦|麻烦你|请问|请|我想知道|我想查一下|我想问一下|能不能|可以|帮我|给我|查一下|查查|查询一下|看看|看一下|那|那么|还有|再|现在|目前|这个|，|,){0,8}`)
var queryEnd = regexp.MustCompile(`(?:了|呢|啊|呀|吗|嘛|吧|谢谢|可以吗|一下|，|,)+$`)
var planLookup = regexp.MustCompile(`^(?:我的?|当前|现在的|这个|本月|这月|剩余的?)*(?:套餐|会员|订阅|流量)(?:的|还|剩余|现在|目前|能|有|剩|用|可以|有效期|是|到|再|使用|只)*(?:多少(?:天|流量|个?月|GB|G)?|多久|哪天|什么时候|几天|几号|啥时候|到期时间|用完|过期|到期|截止日期)(?:能用|可以用|可用|到期|过期|失效|结束|用完|才到期|了)?$`)
var deviceLookup = regexp.MustCompile(`^(?:我|我的|当前|套餐|我的套餐|这个套餐|现在|最多|总共|还能|还|能|同时|可以|支持|允许|已经|已|使用|登录|绑定|连接|用)*(?:几台|多少台?|多少个)(?:设备|手机|电脑|终端)$`)
var orderLookup = regexp.MustCompile(`^(?:我的?|最近|最新|最后|的|一笔|一个|上笔|这笔|当前)*(?:订单)(?:现在|的|到|是|什么|怎么样|什么情况|进度|状态|哪一步|如何|完成|成功|到哪了)*$`)

func shortInquiry(text string) string {
	if len(text) > 240 {
		return ""
	}
	s := strings.Trim(strings.Join(strings.Fields(text), ""), "？?。！!")
	s = queryEnd.ReplaceAllString(s, "")
	return queryLead.ReplaceAllString(s, "")
}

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
	s := shortInquiry(text)
	switch {
	case planLookup.MatchString(s):
		return "plan"
	case deviceLookup.MatchString(s):
		return "devices"
	case orderLookup.MatchString(s):
		return "order"
	}
	switch s {
	case "我的套餐", "我的流量", "剩余流量", "流量余额", "流量还够不够", "流量还能用多少", "套餐还剩多长时间":
		return "plan"
	case "我的设备", "设备上限", "设备数量":
		return "devices"
	case "我能用哪些节点", "我有多少个节点", "有多少节点可以用", "可用节点":
		return "nodes"
	}
	return ""
}
func deskFollow(text string) string {
	switch shortInquiry(text) {
	case "几天到期", "还剩几天", "多久到期", "还要多久到期", "还能用多少天", "什么时候过期", "到几号", "哪天到期", "流量", "还剩多少G", "剩多少", "剩多少流量":
		return "plan"
	case "可以同时用几台", "还能用几台", "可以登录几台", "能同时连几台", "设备":
		return "devices"
	case "节点", "线路":
		return "nodes"
	}
	switch strings.Trim(strings.TrimSpace(text), "？?！!。") {
	case "什么时候到期", "还有多久", "还有多久到期", "那什么时候到期", "到期时间呢", "流量呢", "那流量呢", "还剩多少", "还剩多少流量呢", "剩余流量呢", "那我的套餐呢":
		return "plan"
	case "设备呢", "那设备呢", "能用几台", "可以用几台设备":
		return "devices"
	case "节点呢", "那节点呢":
		return "nodes"
	case "订单呢", "那订单呢", "订单状态呢":
		return "order"
	}
	return ""
}
func deskInputRisk(text string) string {
	if deskIntent(text) != "" || deskFollow(text) != "" {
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
			if len(p.Offer.Periods) == 0 {
				continue
			}
			v := p.Offer.Periods[0]
			if v.Months == 0 {
				lines = append(lines, fmt.Sprintf("%s · %.2f 元 / 流量重置", p.Name, float64(v.Total)/100))
				continue
			}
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
		e = s.DB.QueryRow(ctx, "SELECT CASE WHEN status='pending' AND expires<=$2 THEN 'expired' ELSE status END FROM orders WHERE account_id=$1 ORDER BY created DESC,id DESC LIMIT 1", account, time.Now().Unix()).Scan(&status)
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
		e = s.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM active_devices WHERE account_id=a.id),p.device_limit FROM accounts a JOIN account_plans p ON p.account_id=a.id WHERE a.id=$1`, account).Scan(&n, &limit)
		return fmt.Sprintf("当前已使用 %d 台设备，设备上限 %d 台。", n, limit), e
	case "nodes":
		var n int
		e = s.DB.QueryRow(ctx, `SELECT count(distinct l.id) FROM accounts a JOIN account_plans p ON p.account_id=a.id JOIN authorized_account_lines b ON b.account_id=a.id JOIN available_lines l ON l.id=b.line_id JOIN agents g ON g.id=l.agent_id AND g.enabled WHERE a.id=$1 AND a.expires>$2 AND a.used<p.quota+a.bonus_bytes AND a.plan_id<>'未开通'`, account, time.Now().Unix()).Scan(&n)
		return fmt.Sprintf("面板当前显示您有 %d 个可用节点。实际连接质量请查看客户端节点列表。", n), e
	case "plan":
		var name string
		var expiry, remaining int64
		var none bool
		e = s.DB.QueryRow(ctx, `SELECT p.name,a.expires,greatest(0,p.quota+a.bonus_bytes-a.used),a.plan_id='未开通' FROM accounts a JOIN account_plans p ON p.account_id=a.id WHERE a.id=$1`, account).Scan(&name, &expiry, &remaining, &none)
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
