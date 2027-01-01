package control

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

// Local, bounded intent recognition runs after the desk's existing payment,
// account safety, attachment and explicit hand-off rules. Free-form model
// output never authorizes a device action or selects a target.
var assistIntent = regexp.MustCompile(`(?i)(连不上|无法连[上接]|连接(不上|失败|超时|异常|不稳定)|一直在连接|频繁断线|经常掉线|无法上网|网速(慢|很慢)|节点(消失|不可用|超时|加载失败)|没[有了]?(可用)?(节点|线路)|线路(异常|丢失|无法加载|不可用)|无法(读取|获取)服务配置|vpn.{0,8}(慢|断开|不通)|\b(can.t connect|cannot connect|connection (failed|timed out)|no (servers|internet)|vpn keeps disconnecting)\b)`)
var refuseAssist = regexp.MustCompile(`(?i)(不需要|不用|别再|不要|拒绝|不允许|无需|已经解决|已恢复|已正常|好了|do not|don.t|fixed|resolved)`)

func offerAIAssistance(ctx context.Context, tx pgx.Tx, thread string, seq int64, policy deskPolicy, text string, now int64) (bool, error) {
	q, ok := ctx.(*request)
	if !ok || q.account == "" || q.device == "" || q.staff.ID != "" || q.r == nil || q.r.Header.Get("X-FCP-Assist") != "1" ||
		len(text) > 800 || !assistIntent.MatchString(text) || refuseAssist.MatchString(text) || deskRisk(text) != "" {
		return false, nil
	}
	config, err := getAssistPolicy(q, tx)
	if err != nil || !config.permits("ai", "basic") {
		return false, err
	}
	if err = registerAssistance(q, tx, now); err != nil {
		return false, err
	}
	var target string
	var revision int64
	err = tx.QueryRow(q, `SELECT e.target,a.revision FROM assist_endpoints e JOIN support_ai_agents a ON a.id=$2 AND a.enabled
 WHERE e.login=$1`, q.token, policy.AgentID).Scan(&target, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	t, err := threadFor(q, tx, thread)
	if err != nil {
		return false, err
	}
	if t.State != "ai" {
		return false, nil
	}
	// At most one automatic basic request per device per round. Suppress
	// follow-ups after refusal, manual intervention or a pending request.
	var offered bool
	if err = tx.QueryRow(q, `SELECT EXISTS(SELECT FROM assist_grants WHERE thread_id=$1 AND round_no=$2 AND (target=$3 OR state IN ('declined','revoked','pending','later')))`, thread, t.Round, target).Scan(&offered); err != nil || offered {
		return false, err
	}
	if err = aiPermission(q, tx, t, target, "basic", "", policy.AgentID, revision, policy.Revision, now); err != nil {
		return false, err
	}
	// A prior inference lease must not answer the same or a superseded turn.
	if _, err = tx.Exec(ctx, "DELETE FROM desk_ai_jobs WHERE thread_id=$1", thread); err != nil {
		return false, err
	}
	_, err = tx.Exec(ctx, `UPDATE support_threads SET staff_seen=greatest(staff_seen,$2) WHERE id=$1`, thread, seq)
	return true, err
}

func aiPermission(q *request, tx pgx.Tx, t api.Thread, target, scope, op, agent string, revision, policy, now int64) error {
	key := "auto-" + id()
	err := requestAssistance(q, tx, t, api.AssistCommand{Scope: scope, Target: target, Operation: op, Key: key}, now)
	if err != nil {
		return err
	}
	_, err = tx.Exec(q, `UPDATE assist_grants SET agent_id=$3,agent_revision=$4,policy_revision=$5 WHERE thread_id=$1 AND op_key=$2`, t.ID, key, agent, revision, policy)
	return err
}

func classifyAssistance(r *api.AssistReport) (api.AssistFinding, string) {
	checks := map[string]string{}
	for _, c := range r.Checks {
		checks[c.Code] = c.State
	}
	badCheck := func(k string) bool { return checks[k] == "failed" || checks[k] == "timeout" || checks[k] == "blocked" }
	f := api.AssistFinding{}
	hint := ""
	switch {
	case badCheck("config"):
		f.Issue = "config"
		hint = "服务配置"
		f.Summary = "本机服务配置可能已过期。请先检查系统时间，再重新获取配置。"
		f.SummaryEN = "The app configuration may have expired. Check the system clock and reload the configuration."
	case badCheck("plan"):
		f.Issue = "plan"
		hint = "套餐"
		f.Summary = "当前套餐不可用，请先在个人中心核对到期时间和剩余流量。"
		f.SummaryEN = "Check the plan expiry and remaining data in your account."
	case badCheck("dns"):
		f.Issue = "dns"
		hint = "域名解析"
		f.Summary = "设备未能解析服务地址。请切换网络后重试，暂时无需修改系统 DNS。"
		f.SummaryEN = "The panel name did not resolve. Try another network before changing DNS."
	case badCheck("api") || badCheck("network"):
		f.Issue = "panel"
		hint = "连接超时"
		f.Summary = "业务接口或线路列表请求失败。请切换网络后再试。"
		f.SummaryEN = "A panel request failed. Try another network."
	case badCheck("selection"):
		f.Issue = "selection"
		hint = "切换节点"
		f.Summary = "当前选择没有可用线路，请核对线路列表和套餐权限。"
		f.SummaryEN = "No server is available for this selection. Check the server list and plan access."
	case badCheck("handshake"):
		f.Issue = "handshake"
		hint = "切换节点"
		f.Summary = "本次线路握手未成功。请尝试其他线路或网络，单次超时还无法确定故障位置。"
		f.SummaryEN = "The sampled handshake failed. Try another server or network. One failure does not identify the cause."
	case checks["handshake"] == "ok":
		f.Issue = "reachable"
		f.Summary = "抽查线路握手成功，尚未验证实际业务流量。若仍有异常可转人工继续排查。"
		f.SummaryEN = "The sampled handshake worked. Application traffic was not tested. Ask an agent if issues persist."
	default:
		f.Issue = "inconclusive"
		f.Summary = "现有检查未能定位原因。可继续检查 DNS 和线路握手，或转人工。"
		f.SummaryEN = "These checks were inconclusive. Check DNS and handshake or contact an agent."
	}
	return f, hint
}

func findAssistGuide(q *request, tx pgx.Tx, t api.Thread, grant string, f api.AssistFinding, hint string) (*api.AssistFinding, error) {
	if hint == "" || t.State != "ai" {
		return &f, nil
	}
	var agent string
	var revision int64
	err := tx.QueryRow(q, "SELECT agent_id,agent_revision FROM assist_grants WHERE id=$1 AND actor='ai'", grant).Scan(&agent, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return &f, nil
	}
	if err != nil {
		return nil, err
	}
	// Reuse the agent's enabled, auto-reply knowledge scope. Only locally
	// selected topic words are searched. No log, account or chat goes to a model.
	rows, err := tx.Query(q, `SELECT title,body FROM (`+deskSourcesSQL+`) src
 WHERE (title LIKE $3 OR body LIKE $3) AND length(body)<=300
 ORDER BY (title LIKE $3) DESC,updated DESC,ref LIMIT 8`, agent, revision, "%"+hint+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var title, body string
		if err = rows.Scan(&title, &body); err != nil {
			return nil, err
		}
		if utf8.RuneCountInString(title) > 80 || deskRisk(title+" "+body) != "" || strings.TrimSpace(body) == "" {
			continue
		}
		f.Guide = strings.TrimSpace(title) + " · " + strings.TrimSpace(body)
		break
	}
	return &f, rows.Err()
}

// Offer at most one next step. This function can only create another prompt,
// never an executable job. A cancelled/deferred/declined step ends this flow.
func nextAIAssistance(q *request, tx pgx.Tx, t api.Thread, grant, job, scope string, r *api.AssistReport, f *api.AssistFinding, now int64) error {
	var agent, target string
	var revision, policy int64
	err := tx.QueryRow(q, `SELECT agent_id,agent_revision,policy_revision,target FROM assist_grants
 WHERE id=$1 AND actor='ai' AND state='granted'`, grant).Scan(&agent, &revision, &policy, &target)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// Retain no diagnosis details in the long-lived chat transcript.
	if err = deskSystemText(q, tx, t, "assist-result-"+job, "诊断已完成，可在本次协助记录中查看结果和建议。", now); err != nil {
		return err
	}
	if scope != "basic" {
		return nil
	}
	for _, c := range r.Checks {
		if c.Code != "selection" && c.Code != "vpn" && c.State != "ok" {
			return nil
		}
	}
	next, op := "", ""
	switch {
	case f.Issue == "selection" && r.CanReset:
		next, op = "repair", "reset_selection"
	case f.Issue == "inconclusive" && r.StaleList:
		next, op = "repair", "refresh_routes"
	case f.Issue == "inconclusive" && r.Checks[4].State == "ok":
		next = "deep"
	default:
		return nil
	}
	p, err := getAssistPolicy(q, tx)
	if err != nil || !p.permits("ai", next) {
		return err
	}
	var block bool
	if err = tx.QueryRow(q, `SELECT EXISTS(SELECT FROM assist_grants WHERE thread_id=$1 AND round_no=$2 AND id<>$3
 AND (scope=$4 OR state IN('pending','later','declined','revoked','cancelled')))`, t.ID, t.Round, grant, next).Scan(&block); err != nil || block {
		return err
	}
	return aiPermission(q, tx, t, target, next, op, agent, revision, policy, now)
}
