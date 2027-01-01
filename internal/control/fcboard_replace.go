package control

import "strings"

// Keep original account IDs for historical foreign keys. Never attach old
// sessions, orders or grants to a replacement just because its email matches.
func (job *fcImport) replaceIdentities() error {
	addresses := make([]string, 0, len(job.data.Users))
	for _, u := range job.data.Users {
		if u.Deleted == 0 && email(u.Email) != "" {
			addresses = append(addresses, email(u.Email))
		}
	}
	rows, err := job.tx.Query(job, `SELECT id FROM accounts WHERE email=ANY($1) ORDER BY id FOR UPDATE`, addresses)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var uid string
		if err = rows.Scan(&uid); err != nil {
			rows.Close()
			return err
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
 WHERE enabled AND (role='manager' OR email=ANY($1) OR account_id=ANY($2))`, addresses, ids)
	if err != nil {
		return err
	}
	job.report.RetiredStaff = int(tag.RowsAffected())
	if _, err = job.tx.Exec(job, `DELETE FROM staff_sessions WHERE staff_id IN (SELECT id FROM staff WHERE NOT enabled AND (role='manager' OR email=ANY($1) OR account_id=ANY($2)))`, addresses, ids); err != nil {
		return err
	}
	for _, uid := range ids {
		if err = invalidateIdentity(job, job.tx, uid); err != nil {
			return err
		}
		if _, err = job.tx.Exec(job, `UPDATE accounts SET email=$2,secret=$3,suspended=true,closed_at=$4,deleted_at=$4,management_revision=management_revision+1 WHERE id=$1`, uid, "replaced-"+id()+"@migration.invalid", []byte("unavailable:"+id()), job.data.Captured); err != nil {
			return err
		}
	}
	job.report.Replaced = len(ids)
	_, err = job.tx.Exec(job, `UPDATE staff SET email='replaced-'||gen_random_uuid()::text||'@migration.invalid' WHERE account_id IS NULL AND email=ANY($1)`, addresses)
	return err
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
 VALUES($1,$2,$3,$4,$5,$6,$7)`, id(), email(u.Email), "成员 "+uid[:8], role, hash, uid, u.Staff)
	return err
}
