package control

import (
	"net/netip"
	"strconv"
	"strings"

	"fastcat.local/platform/internal/clouddesk"
)

// Match the names stored in the panel, never resolve an input or contact a
// customer domain. Read the configured topology so even an offline entry is
// included. Server credentials, node credentials and account data stay private.
const cloudReferences = `WITH entries AS (
 SELECT j.plan,j.line_id, j.state FROM route_jobs j WHERE j.state IN ('pending','active')
),refs AS (
 SELECT 'node' kind,id,name,enabled,'节点地址' usage,address FROM lines WHERE retired_at IS NULL
 UNION ALL
 SELECT 'node',l.id,l.name,l.enabled,
 CASE WHEN coalesce(j.plan->'input'->>'managed_dns','false')='true' THEN '面板管理 GTM' ELSE '外部调度域名' END,j.plan->'input'->>'gtm_domain'
 FROM entries j JOIN lines l ON j.line_id=l.id AND l.retired_at IS NULL
 UNION ALL
 SELECT 'node',l.id,l.name,l.enabled,CASE j.state WHEN 'pending' THEN '部署中' ELSE '当前路径' END,n->>'address'
 FROM entries j JOIN lines l ON j.line_id=l.id AND l.retired_at IS NULL
 CROSS JOIN LATERAL jsonb_array_elements(j.plan->'nodes') n
 UNION ALL
 SELECT 'server',id,name,enabled,'托管服务器',address FROM machines WHERE archived_at IS NULL
 UNION ALL
 SELECT 'site',key,CASE key WHEN 'website' THEN '官网' WHEN 'member' THEN '会员中心' WHEN 'admin' THEN '管理后台'
 WHEN 'api' THEN '应用接口' WHEN 'payment' THEN '支付回跳' WHEN 'agent' THEN 'Agent 分发' END,true,'平台设置',split_part(value,'://',2)
 FROM platform_origins o CROSS JOIN LATERAL jsonb_each_text(o.urls) WHERE $2 AND value<>''
 ),named AS (
 SELECT kind,id,name,enabled,usage,lower(rtrim(trim(both '[]' from CASE WHEN address LIKE '[%' OR length(address)-length(replace(address,':',''))=1 THEN regexp_replace(address,':[0-9]+$','') ELSE address END),'.')) domain
 FROM refs WHERE coalesce(address,'')<>''
 )
 SELECT DISTINCT * FROM named WHERE domain=ANY($1::text[]) ORDER BY domain,kind,id,usage`

func (s *Server) cloudReferences(q *request) (any, error) {
	var in struct {
		Domains     []string `json:"domains"`
		Certificate int64    `json:"certificate"`
	}
	if q.decode(&in) != nil || len(in.Domains) < 1 || len(in.Domains) > 4 || in.Certificate < 0 {
		return nil, bad
	}
	for i, raw := range in.Domains {
		host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
		if addr, e := netip.ParseAddr(host); e == nil && addr.Zone() == "" {
			host = addr.String()
		} else if len(host) == 0 || len(host) > 253 || strings.ContainsAny(host, "/\\:?#@[] \n\t\r\x00") {
			return nil, bad
		}
		in.Domains[i] = host
	}
	links, err := projection(q, s.DB, cloudReferences, in.Domains, q.staff.HasRole("manager"))
	if err != nil {
		return nil, err
	}
	_, certs, err := clouddesk.Monitors(q, s.DB, s.Key.Seed())
	if err != nil {
		return nil, err
	}
	out := map[string]any{"links": links}
	var monitored []string
	for _, c := range certs {
		for _, domain := range in.Domains {
			if !strings.EqualFold(strings.TrimSuffix(c.Domain, "."), domain) {
				continue
			}
			monitored = append(monitored, domain)
			if in.Certificate == c.ID {
				cfg, err := s.monitorConfig(q)
				if err != nil {
					return nil, err
				}
				out["days"] = cfg.Config.CertDays
				var incident string
				if err = s.DB.QueryRow(q, `SELECT coalesce((SELECT 'incident-'||id FROM notification_incidents WHERE source='certificate' AND kind='ops.certificate' AND subject=$1 AND raised>0 ORDER BY (closed=0) DESC, id DESC LIMIT 1),'')`, strconv.FormatInt(c.ID, 10)+"/"+c.Domain).Scan(&incident); err != nil {
					return nil, err
				}
				out["incident"] = incident
			}
			break
		}
	}
	out["certificates"] = monitored
	return out, nil
}
