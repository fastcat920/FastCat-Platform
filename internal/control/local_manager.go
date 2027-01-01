package control

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

// ResetLocalManager is only invoked from the local container CLI.
func (s *Server) ResetLocalManager(ctx context.Context, addr, password string) error {
	addr = email(addr)
	if addr == "" || len(password) < 12 || len(password) > 72 {
		return errors.New("invalid email or password length")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var uid string
		if err := tx.QueryRow(ctx, `UPDATE accounts a SET secret=$1,rekey=false,management_revision=management_revision+1
 WHERE a.email=$2 AND NOT a.suspended AND a.closed_at=0 AND EXISTS
 (SELECT FROM staff s WHERE s.account_id=a.id AND s.enabled AND s.role='manager') RETURNING a.id`, hash, addr).Scan(&uid); err != nil {
			return err
		}
		if err := invalidateIdentity(ctx, tx, uid); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO audit_events(id,actor,role,action,target,outcome) VALUES($1,'local-console','manager','manager.password.reset',$2,'ok')`, id(), uid)
		return err
	})
}
