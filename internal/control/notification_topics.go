package control

type memberTopic struct {
	Label string   `json:"label"`
	Kinds []string `json:"kinds"`
}

var memberTopics = []memberTopic{
	{"账号与安全", []string{"account.welcome", "account.device", "account.revoked", "account.security", "account.rights"}},
	{"套餐与流量", []string{"plan.changed", "plan.expiring", "plan.expired", "traffic.low", "traffic.empty", "traffic.reset"}},
	{"订单与支付", []string{"order.paid", "order.refund"}},
	{"奖励与权益", []string{"marketing.update", "marketing.gift", "marketing.coupon", "marketing.expiry", "marketing.referral"}},
	{"系统与公告", []string{"announcement.normal", "announcement.important", "announcement.maintenance", "announcement.urgent", "client.update", "account.broadcast"}},
	{"营销推广", []string{"marketing.promotion", "announcement.marketing"}},
}

// Support delivery remains configurable by operators, not by individual users.
var adminTopics = append(memberTopics[:len(memberTopics):len(memberTopics)], memberTopic{"在线客服", []string{"support.reply"}})

var memberTriggers = map[string]string{"plan.expiring": "提前 7 天仅站内，3 天、1 天按规则", "plan.expired": "到期时", "traffic.low": "使用 80% 仅站内，90% 按规则", "traffic.empty": "流量耗尽", "traffic.reset": "新计费周期", "support.reply": "收到客服回复"}

func preferenceOwner(uid, audience string) string {
	if audience == "support" || audience == "admin" {
		return "work/" + uid
	}
	return uid
}
func retainServiceRecord(kind string) bool {
	switch kind {
	case "account.device", "account.revoked", "account.security", "account.rights", "order.paid", "order.refund", "plan.changed", "plan.expiring", "plan.expired", "traffic.low", "traffic.empty", "traffic.reset", "marketing.gift", "marketing.referral", "marketing.update":
		return true
	}
	return false
}
