package control

import (
	"context"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"net/http"
)

const orderPolicySQL = `SELECT revision,allow_change,credit,method,surplus,downgrade,reset_on_renew
 FROM order_policy WHERE singleton`

type policyReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func readPolicy(ctx context.Context, db policyReader) (api.OrderPolicy, error) {
	return queryPolicy(ctx, db, " FOR SHARE")
}
func queryPolicy(ctx context.Context, db policyReader, lock string) (api.OrderPolicy, error) {
	var p api.OrderPolicy
	err := db.QueryRow(ctx, orderPolicySQL+lock).Scan(&p.Revision, &p.AllowChange, &p.Credit, &p.Method, &p.Surplus, &p.Downgrade, &p.ResetOnRenew)
	return p, err
}

func (s *Server) orderPolicy(q *request) (any, error) {
	if q.r.Method == http.MethodGet {
		return readPolicy(q, s.DB)
	}
	var p api.OrderPolicy
	if q.decode(&p) != nil || p.Revision < 1 || (p.Method != "combined" && p.Method != "time") || (p.Surplus != "wallet" && p.Surplus != "cap") {
		return nil, bad
	}
	tag, err := s.DB.Exec(q, `UPDATE order_policy SET revision=revision+1,allow_change=$1,credit=$2,method=$3,surplus=$4,downgrade=$5,reset_on_renew=$6 WHERE singleton AND revision=$7`, p.AllowChange, p.Credit, p.Method, p.Surplus, p.Downgrade, p.ResetOnRenew, p.Revision)
	if err == nil && tag.RowsAffected() != 1 {
		return nil, conflict
	}
	return api.Result{OK: err == nil}, err
}
