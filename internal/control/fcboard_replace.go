package control

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Keep original account IDs for historical foreign keys. Never attach old
// sessions, orders or grants to a replacement just because its email matches.
func (job *fcImport) replaceIdentities() error {
	addresses := make([]string, 0, len(job.data.Users))
	numbers := make([]int64, 0, len(job.data.Users))
	for _, u := range job.data.Users {
		if u.ID > 0 {
			numbers = append(numbers, u.ID)
		}
		if job.data.DataOnly && u.Deleted == 0 && email(u.Email) != "" {
			addresses = append(addresses, email(u.Email))
		}
	}
	rows, err := job.tx.Query(job, `SELECT a.id,a.member_no,EXISTS(SELECT FROM fcboard_users u WHERE u.account_id=a.id)
 OR (NOT $3 AND EXISTS(SELECT FROM staff s WHERE s.account_id=a.id AND s.enabled))
 FROM accounts a WHERE a.email=ANY($1) OR a.member_no=ANY($2) ORDER BY a.id FOR UPDATE OF a`, addresses, numbers, job.data.DataOnly)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var uid string
		var number int64
		var alreadyLinked bool
		if err = rows.Scan(&uid, &number, &alreadyLinked); err != nil {
			rows.Close()
			return err
		}
		if alreadyLinked {
			rows.Close()
			job.report.issue(number, "identity_collision")
			return ErrFCBoardConflict
		}
		ids = append(ids, uid)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	// Retire target managers, including those absent from the source. Other
	// staff outside the imported set keep their jobs.
	tag, err := job.tx.Exec(job, `UPDATE staff SET enabled=false,revision=revision+1,extra_roles='{}',employee=false
 WHERE enabled AND (($3 AND role='manager') OR email=ANY($1) OR account_id=ANY($2))`, addresses, ids, job.data.DataOnly)
	if err != nil {
		return err
	}
	job.report.RetiredStaff = int(tag.RowsAffected())
	if _, err = job.tx.Exec(job, `DELETE FROM staff_sessions WHERE staff_id IN (SELECT id FROM staff WHERE NOT enabled AND (role='manager' OR email=ANY($1) OR account_id=ANY($2)))`, addresses, ids); err != nil {
		return err
	}
	if err = retireReplacedMembers(job, job.tx, ids, job.data.Captured); err != nil {
		return err
	}
	job.report.Replaced = len(ids)
	_, err = job.tx.Exec(job, `UPDATE staff SET email='replaced-'||gen_random_uuid()::text||'@migration.invalid' WHERE account_id IS NULL AND email=ANY($1)`, addresses)
	return err
}

func retireReplacedMembers(ctx context.Context, tx pgx.Tx, ids []string, captured int64) error {
	if len(ids) == 0 {
		return nil
	}
	// Retired rows keep only a private reference for existing orders and ledger
	// entries. Release the public number without consuming the signup sequence.
	if _, err := tx.Exec(ctx, `WITH retired AS (
 SELECT id,least(0,(SELECT min(member_no) FROM accounts))-row_number() OVER(ORDER BY id) AS n
 FROM accounts WHERE id=ANY($1))
 UPDATE accounts a SET member_no=r.n,invite_code=DEFAULT,avatar=NULL FROM retired r WHERE a.id=r.id`, ids); err != nil {
		return err
	}
	for _, uid := range ids {
		if err := invalidateIdentity(ctx, tx, uid); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE accounts SET email=$2,secret=$3,suspended=true,closed_at=$4,deleted_at=$4,management_revision=management_revision+1 WHERE id=$1`, uid, "replaced-"+id()+"@migration.invalid", []byte("unavailable:"+id()), captured); err != nil {
			return err
		}
	}
	return nil
}

func (job *fcImport) assignOperator(u FCBoardUser, uid string, hash []byte, ok bool) error {
	role := "support"
	if u.Admin {
		role = "manager"
		job.report.Managers++
		if ok && !strings.HasPrefix(string(hash), fcPasswordPrefix) {
			job.report.LoginManagers++
		}
	}
	_, err := job.tx.Exec(job, `INSERT INTO staff(id,email,name,role,secret,account_id,employee)
 VALUES($1,$2,$3,$4,$5,$6,$7)`, id(), email(u.Email), fmt.Sprintf("成员 %d", u.ID), role, hash, uid, u.Staff)
	return err
}
