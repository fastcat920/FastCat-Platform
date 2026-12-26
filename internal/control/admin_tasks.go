package control

import (
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5"
	"strings"
)

// The audit event is the request identity, not proof of completion. Only
// retain routing keys and a closed vocabulary of results, never the submitted
// credentials, encrypted preview, complete provider replies or error bodies.
type taskContext struct {
	Reference string     `json:"reference,omitempty"`
	Account   int64      `json:"account,omitempty"`
	Project   string     `json:"project,omitempty"`
	Region    string     `json:"region,omitempty"`
	State     string     `json:"state,omitempty"`
	Jobs      []string   `json:"jobs,omitempty"`
	Steps     []taskStep `json:"steps,omitempty"`
}
type taskStep struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

var deskTypes = map[string][2]string{
	"network.create": {"cloudHosts", "创建云网络"}, "instance.create": {"cloudHosts", "创建云主机"}, "instance.reinstall": {"cloudHosts", "重装系统"}, "instance.action": {"cloudHosts", "云主机开关机"}, "instance.refund.submit": {"cloudHosts", "退订云主机"}, "instance.renew.submit": {"cloudHosts", "云主机续费"}, "instance.renewal": {"cloudHosts", "自动续费"},
	"security.group.create": {"cloudHosts", "创建安全组"}, "security.group.template": {"cloudHosts", "应用安全组"}, "security.rule.edit": {"cloudHosts", "安全组规则"},
	"object.upload": {"storage", "上传对象"}, "object.delete": {"storage", "删除对象"},
	"cf.save": {"cf", "更新 CF 记录"}, "cf.delete": {"cf", "删除 CF 记录"},
	"dns.save": {"dns", "更新解析"}, "dns.delete": {"dns", "删除解析"},
	"gtm.action": {"gtm", "变更流量调度"}, "config.publish": {"cloudConfig", "分发配置文件"}, "config.retry": {"cloudConfig", "重试失败目标"},
	"ssl.check": {"certificates", "检查证书"},
}

func deskTask(action string, in, out json.RawMessage, actionErr error) *taskContext {
	if _, ok := deskTypes[action]; !ok {
		return nil
	}
	var k cloudIdentity
	_ = json.Unmarshal(in, &k)
	m := &taskContext{Account: k.account(), State: "submitted"}
	if len(k.Region) <= 100 {
		m.Region = k.Region
	}
	if len(k.Project) <= 100 {
		m.Project = k.Project
	}
	if strings.HasPrefix(action, "instance.") && len(k.Instance) <= 255 {
		m.Reference = k.Instance
	}
	if actionErr != nil {
		m.State = "failed"
		if strings.HasPrefix(action, "dns.") || strings.HasPrefix(action, "cf.") || action == "instance.create" || action == "gtm.action" || action == "instance.refund.submit" || action == "instance.renew.submit" || action == "instance.reinstall" {
			m.State = "verify"
		}
		return m
	}
	switch action {
	case "instance.create":
		var v struct{ Instances []string }
		if json.Unmarshal(out, &v) == nil && len(v.Instances) > 0 && len(v.Instances[0]) <= 255 {
			m.Reference = v.Instances[0]
			m.State = "receipt"
		} else {
			m.State = "verify"
		}
	case "dns.save", "cf.save", "dns.delete", "cf.delete":
		var receipt struct {
			Record string `json:"fcp_record_id"`
			State  string `json:"fcp_verification"`
		}
		m.State = "verify"
		if json.Unmarshal(out, &receipt) == nil && shortName.MatchString(receipt.Record) {
			m.Reference = receipt.Record
			if receipt.State == "confirmed" {
				m.State = "confirmed"
			}
		}
	case "gtm.action":
		type step struct{ Verification string }
		var v struct {
			Verification string
			Steps        []step
			Partial      bool
			TotalSteps   int `json:"total_steps"`
		}
		if json.Unmarshal(out, &v) != nil {
			m.State = "verify"
			break
		}
		if len(v.Steps) == 0 {
			v.Steps = []step{{v.Verification}}
		}
		m.State = "confirmed"
		for i, s := range v.Steps {
			state := "confirmed"
			if s.Verification != "confirmed" {
				state = "verify"
				m.State = "verify"
			}
			m.Steps = append(m.Steps, taskStep{fmt.Sprintf("第 %d 步", i+1), state})
		}
		if v.Partial {
			m.State = "partial"
			if v.TotalSteps == 0 || v.TotalSteps > len(v.Steps) {
				m.Steps = append(m.Steps, taskStep{"后续变更", "stopped"})
			}
		}
	case "config.publish", "config.retry":
		var jobs []struct {
			Target int64 `json:"target_id"`
			Status string
		}
		if json.Unmarshal(out, &jobs) != nil || len(jobs) == 0 {
			m.State = "verify"
			break
		}
		successes := 0
		for _, j := range jobs {
			state := "verify"
			if j.Status == "success" {
				successes++
				state = "confirmed"
			} else if j.Status == "failed" {
				state = "failed"
			}
			m.Steps = append(m.Steps, taskStep{fmt.Sprintf("发布目标 #%d", j.Target), state})
		}
		switch successes {
		case 0:
			m.State = "failed"
		case len(jobs):
			m.State = "confirmed"
		default:
			m.State = "partial"
		}
	}
	return m
}

// Both the dashboard count and task search use this whitelist. Queries,
// previews, uploads of individual chunks and ordinary edits stay in audit.
func taskKinds(q *request) string {
	operations := q.staff.HasRole("ops")
	publishing := q.staff.HasRole("publisher")
	rows := []string{"('','','','')"}
	if operations {
		rows = append(rows,
			"('POST /v1/admin/maintenance/apply','','servers','服务器维护')",
			"('POST /v1/admin/routes/apply','','lines','部署节点')",
			"('POST /v1/admin/routes/batch/apply','','lines','批量部署节点')",
			"('POST /v1/admin/cloud/confirm','','cloudHosts','资源变更')",
			"('POST /v1/admin/cloud/change/apply','','cloudHosts','资源变更')",
			"('POST /v1/admin/cloud-hosts/{id}','','servers','云主机关联')")
		for k, v := range deskTypes {
			rows = append(rows, fmt.Sprintf("('POST /v1/admin/cloud-desk/{id}','%s','%s','%s')", strings.ReplaceAll(k, ".", "-"), v[0], v[1]))
		}
	}
	if publishing {
		rows = append(rows, "('POST /v1/admin/releases','','config','发布远程配置')", "('POST /v1/admin/releases/apply','','versions','客户端发布')", "('POST /v1/admin/announcements','','library','公告发布')", "('POST /v1/admin/content','','documents','文档发布')", "('POST /v1/admin/site','','site','官网更新')")
	}
	return "(VALUES " + strings.Join(rows, ",") + ") k(action,operation,page,title) ON e.action=k.action AND (k.operation='' OR e.target=k.operation) AND e.outcome<>'denied'" +
		" AND NOT (e.action='POST /v1/admin/site' AND e.reason='draft')" +
		" AND NOT (e.action='POST /v1/admin/announcements' AND e.reason IN ('draft','pin'))" +
		" AND (e.action<>'POST /v1/admin/content' OR e.reason='guide-publish' OR e.reason='' AND EXISTS(SELECT FROM articles a WHERE a.id=e.target AND a.kind='guide'))"
}
func taskSource(q *request) string {
	return `SELECT e.id,e.actor,coalesce(nullif(s.name,''),e.actor) operator,e.action,e.target,e.outcome,e.occurred sort_key,
 floor(extract(epoch FROM e.occurred))::bigint created,k.title,k.page,
 coalesce(e.task->>'reference',e.target) reference,
 coalesce(e.task->>'state',CASE e.outcome WHEN 'ok' THEN 'submitted' WHEN 'failed' THEN 'failed' ELSE 'running' END) result
 FROM audit_events e JOIN ` + taskKinds(q) + `
 LEFT JOIN staff s ON s.id=e.actor`
}

func (s *Server) searchTasks(q *request) (any, error) {
	return s.searchHistory(q, taskSource(q), "sort_key DESC,id DESC", map[string]filterColumn{
		"id": {"id", "text"}, "title": {"title", "text"}, "actor": {"operator", "text"}, "page": {"page", "choice"}, "object": {"reference", "text"}, "result": {"result", "choice"}, "created": {"created", "date"},
	})
}

func (s *Server) taskDetail(q *request) (any, error) {
	var item json.RawMessage
	e := s.DB.QueryRow(q, `WITH current_task AS (
 SELECT t.*,e.task FROM (`+taskSource(q)+`) t JOIN audit_events e ON e.id=t.id WHERE t.id=$1
 ), steps AS (
 SELECT m.id,m.host_id object,m.target->>'name' label,m.state,m.reason,m.seq AS position
 FROM current_task c JOIN maintenance_tasks m ON c.action='POST /v1/admin/maintenance/apply' AND c.outcome='ok' AND m.batch=c.reference
 UNION ALL SELECT j.id,j.line_id,coalesce(l.name,j.plan->'input'->>'name'),j.state,j.reason,ref.idx
 FROM current_task c CROSS JOIN LATERAL jsonb_array_elements_text(c.task->'jobs') WITH ORDINALITY ref(job,idx)
 JOIN route_jobs j ON j.id=ref.job LEFT JOIN lines l ON l.id=j.line_id WHERE c.outcome='ok'
 )
 SELECT to_jsonb(c)-'sort_key'||jsonb_build_object('items',coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY position) FROM steps x),'[]'::jsonb))
 FROM current_task c`, q.r.PathValue("id")).Scan(&item)
	if e == pgx.ErrNoRows {
		return nil, bad
	}
	return item, e
}
