package control

import (
	"context"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"time"
)

func (s *Server) GrantForTest(ctx context.Context, uid, ref string, b api.Bonus) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if e := lockAccount(&request{Context: ctx}, tx, uid); e != nil {
			return e
		}
		return grantBonus(ctx, tx, uid, "test", ref, b, time.Now().Unix())
	})
}
