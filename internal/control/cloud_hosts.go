package control

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/clouddesk"
	"github.com/jackc/pgx/v5"
)

// Data is derived from authenticated provider reads. The browser may only
// select an observed identity, never create one by submitting an address.
const cloudProjection = `SELECT c.id,c.provider,c.account_id,c.account_name,c.project,c.region,c.instance,c.name,c.address,c.checked,c.revision,c.inventory_page,
 c.id||'/'||c.revision||'/'||encode(sha256(convert_to(paths.members::text,'UTF8')),'hex') impact_version,paths.nodes,
 coalesce(c.machine_id,'') machine,coalesce(h.name,he.quick->>'name','') machine_name,
 (h.id IS NOT NULL AND h.enabled AND coalesce(h.seen>=now()-interval '30 seconds',false)) online
 FROM cloud_instances c LEFT JOIN machines h ON h.id=c.machine_id AND h.archived_at IS NULL
 LEFT JOIN host_enrollments he ON he.id=c.machine_id AND he.scope='host'
 CROSS JOIN LATERAL (
 SELECT coalesce(array_agg(DISTINCT l.name ORDER BY l.name),'{}') nodes,
 coalesce(jsonb_agg(jsonb_build_array(l.id,l.name,j.id,j.state) ORDER BY l.id,j.id),'[]') members
 FROM route_slots s JOIN route_jobs j ON j.id=s.job JOIN lines l ON l.id=j.line_id
 WHERE s.host_id=c.machine_id AND s.enabled AND j.state IN ('active','pending') AND l.retired_at IS NULL) paths`

func (s *Server) listCloudHosts(q *request) (any, error) {
	return projection(q, s.DB, cloudProjection+` WHERE c.machine_id IS NOT NULL OR c.checked>=extract(epoch FROM now())-86400 ORDER BY c.checked DESC,c.id`)
}

func changeCloudHost(q *request, tx pgx.Tx, key, host string, revision int64) error {
	tag, err := tx.Exec(q, `UPDATE cloud_instances SET machine_id=nullif($2,''),revision=revision+1
 WHERE id=$1 AND revision=$3 AND (($2='' AND machine_id IS NOT NULL)
 OR ($2<>'' AND machine_id IS NULL AND checked>=extract(epoch FROM now())-86400 AND
 (EXISTS(SELECT FROM machines WHERE id=$2 AND archived_at IS NULL)
 OR EXISTS(SELECT FROM host_enrollments WHERE id=$2 AND scope='host' AND (expires>extract(epoch FROM now()) OR quick->>'prepared'='true')))))`, key, host, revision)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return conflict
	}
	_, err = tx.Exec(q, "UPDATE audit_events SET target=$2,reason=$3 WHERE id=$1", q.auditID, key, map[bool]string{true: "解除云主机关联", false: "关联服务器 " + host}[host == ""])
	return err
}
func (s *Server) linkCloudHost(q *request) (any, error) {
	var in struct {
		Machine  string
		Revision int64
		Unlink   bool
	}
	if q.decode(&in) != nil || in.Revision < 1 || in.Unlink != (in.Machine == "") || len(in.Machine) > 128 {
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if err := lockPlan(q, tx); err != nil {
			return err
		}
		return changeCloudHost(q, tx, q.r.PathValue("id"), in.Machine, in.Revision)
	})
	return api.Result{OK: err == nil}, err
}

type cloudIdentity struct {
	Account                                     json.Number `json:"account_id"`
	ID                                          json.Number `json:"id"`
	Region, Project, Instance, Token, Operation string
	Page                                        int
	Impact                                      string `json:"impact_version"`
}

func (c cloudIdentity) account() int64 {
	n, _ := strconv.ParseInt(c.Account.String(), 10, 64)
	return n
}
func cloudFault(msg string) error { return &clouddesk.Fault{Status: 409, Message: msg} }

func (s *Server) rememberCloudHosts(ctx context.Context, q *request, key cloudIdentity, raw json.RawMessage) (json.RawMessage, error) {
	var result struct {
		Provider    string
		AccountName string `json:"account_name"`
		Items       []map[string]any
		Total       int
	}
	if json.Unmarshal(raw, &result) != nil || key.account() < 1 || key.Region == "" || result.Provider == "" || len(result.Items) > 500 {
		return nil, cloudFault("云主机身份不完整，请刷新")
	}
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		for _, row := range result.Items {
			instance, _ := row["id"].(string)
			name, _ := row["name"].(string)
			addr, _ := row["ip"].(string)
			if instance == "" || len(instance) > 255 {
				continue
			}
			var keyID string
			err := tx.QueryRow(ctx, `INSERT INTO cloud_instances(id,provider,account_id,account_name,region,project,instance,name,address,checked,inventory_page)
    VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
    ON CONFLICT(account_id,region,project,instance) DO UPDATE SET
    name=excluded.name,inventory_page=excluded.inventory_page,address=excluded.address,checked=excluded.checked,account_name=excluded.account_name,
    revision=cloud_instances.revision+CASE WHEN (cloud_instances.name,cloud_instances.address) IS DISTINCT FROM (excluded.name,excluded.address) THEN 1 ELSE 0 END
    WHERE excluded.provider=cloud_instances.provider RETURNING id`, id(), result.Provider, key.account(), result.AccountName, key.Region, key.Project, instance, name, addr, time.Now().Unix(), max(1, key.Page)).Scan(&keyID)
			if err != nil {
				return err
			}
			var detail json.RawMessage
			if err = tx.QueryRow(ctx, "SELECT to_jsonb(h) FROM ("+cloudProjection+" WHERE c.id=$1) h", keyID).Scan(&detail); err != nil {
				return err
			}
			row["association"] = detail
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"items": result.Items, "total": result.Total})
}

// A repeated submission of a paid create uses the original provider receipt.
// If the provider times out, require the operator to inspect inventory first.
// Never retry a remote mutation automatically.
func (s *Server) executeDeskChange(ctx context.Context, q *request, action string, in json.RawMessage, execute func() (json.RawMessage, error)) (json.RawMessage, error) {
	var k cloudIdentity
	switch action {
	case "instances", "account.delete", "instance.action", "instance.reinstall", "instance.refund.submit", "instance.create":
		if json.Unmarshal(in, &k) != nil {
			return nil, cloudFault("云操作标识不正确")
		}
		k.Region = strings.TrimSpace(k.Region)
		k.Project = strings.TrimSpace(k.Project)
		k.Instance = strings.TrimSpace(k.Instance)
	default:
		return execute()
	}
	switch action {
	case "instances":
		raw, err := execute()
		if err != nil {
			return nil, err
		}
		return s.rememberCloudHosts(ctx, q, k, raw)
	case "account.delete":
		acct, _ := k.ID.Int64()
		var bound bool
		if e := s.DB.QueryRow(ctx, "SELECT EXISTS(SELECT FROM cloud_instances WHERE account_id=$1 AND machine_id IS NOT NULL)", acct).Scan(&bound); e != nil {
			return nil, e
		}
		if bound {
			return nil, cloudFault("该云账号下仍有关联服务器，请先解除关联")
		}
		out, err := execute()
		if err == nil {
			_, _ = s.DB.Exec(ctx, "DELETE FROM cloud_instances WHERE account_id=$1 AND machine_id IS NULL", acct)
		}
		return out, err
	case "instance.action", "instance.reinstall", "instance.refund.submit":
		if action == "instance.action" && k.Operation == "start" {
			return execute()
		}
		var blocked bool
		err := s.DB.QueryRow(ctx, `SELECT EXISTS(SELECT FROM (`+cloudProjection+` WHERE c.account_id=$1 AND c.region=$2 AND c.instance=$3 AND (c.project=$4 OR $4='') AND c.machine_id IS NOT NULL) h WHERE h.impact_version<>$5)`, k.account(), k.Region, k.Instance, k.Project, k.Impact).Scan(&blocked)
		if err != nil {
			return nil, err
		}
		if blocked {
			return nil, cloudFault("服务器关联已变化，请刷新云主机列表，核对受影响节点后再操作")
		}
		return execute()
	}
	if len(k.Token) < 8 || len(k.Token) > 64 || k.account() < 1 || k.Region == "" {
		return nil, cloudFault("请重新核价后提交")
	}
	key := api.Hash([]byte(k.Account.String() + "|" + k.Region + "|" + k.Token))
	// Bind one provider token to one payload without storing SSH passwords or keys.
	var data map[string]json.RawMessage
	if json.Unmarshal(in, &data) != nil {
		return nil, bad
	}
	canonical, err := json.Marshal(data)
	if err != nil {
		return nil, bad
	}
	mac := hmac.New(sha256.New, s.Key.Seed())
	mac.Write([]byte("cloud-create-v1\x00"))
	mac.Write(canonical)
	payloadTag := mac.Sum(nil)
	tag, err := s.DB.Exec(ctx, `INSERT INTO cloud_create_receipts(operation_key,request_id,account_id,region,status,created,payload_tag) VALUES($1,$2,$3,$4,'submitted',$5,$6)
 ON CONFLICT DO NOTHING`, key, q.auditID, k.account(), k.Region, time.Now().Unix(), payloadTag)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		var raw json.RawMessage
		if err = s.DB.QueryRow(ctx, "SELECT result FROM cloud_create_receipts WHERE operation_key=$1 AND status='confirmed' AND payload_tag=$2", key, payloadTag).Scan(&raw); err == nil {
			return raw, nil
		}
		return nil, cloudFault("上次创建结果待核实，请先刷新云主机列表，避免重复创建")
	}
	raw, err := execute()
	state := "confirmed"
	var payload json.RawMessage
	if err == nil {
		payload = raw
	} else {
		state = "verify"
	}
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if _, saveErr := s.DB.Exec(finish, "UPDATE cloud_create_receipts SET status=$2,result=$3 WHERE operation_key=$1", key, state, payload); saveErr != nil && err == nil {
		return nil, cloudFault("创建回执保存失败，请先核对云主机列表")
	}
	return raw, err
}
