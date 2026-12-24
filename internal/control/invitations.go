package control

import (
	"strings"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

// A qualifying purchase is counted once per direct invitee. This is
// independent of commission settlement and is shared with staff and wallet.
const validInvitation = `EXISTS (SELECT 1 FROM orders o WHERE o.account_id=c.id AND o.status='paid'
 AND o.quote->>'action'='purchase' AND (o.quote->>'final')::bigint>coalesce((o.quote->>'reused')::bigint,0)
 +coalesce((SELECT sum(amount) FROM refunds WHERE order_id=o.id),0))`

func maskedInvite(email string) string {
	local, domain, ok := strings.Cut(email, "@")
	if !ok || domain == "" || strings.Contains(domain, "@") {
		return "***"
	}
	r := []rune(local)
	n := min(2, max(0, (len(r)-1)/2))
	return string(r[:n]) + "***" + string(r[len(r)-n:]) + "@" + domain
}

func (s *Server) invitePage(q *request) (any, error) {
	var req api.InviteQuery
	if q.decode(&req) != nil || req.Page < 1 || req.Page > 1000000 {
		return nil, bad
	}
	const size = 20
	// registered_at is recorded by the invite-bearing registration itself.
	// Unverified historical dates stay at zero and sort last.
	rows, err := s.DB.Query(q, `SELECT CASE WHEN c.closed_at>0 THEN '' ELSE c.email END,c.registered_at,c.closed_at>0,`+validInvitation+`
 FROM accounts c WHERE c.inviter=$1 ORDER BY c.registered_at DESC,c.id DESC LIMIT $2 OFFSET $3`, q.account, size+1, (req.Page-1)*size)
	if err != nil {
		return nil, err
	}
	data, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.InviteRow, error) {
		var v api.InviteRow
		var raw string
		if err := r.Scan(&raw, &v.Registered, &v.Closed, &v.Valid); err != nil {
			return v, err
		}
		if !v.Closed {
			v.Email = maskedInvite(raw)
		}
		return v, nil
	})
	if err != nil {
		return nil, err
	}
	return api.InvitePage{Items: data[:min(len(data), size)], More: len(data) > size}, nil
}
