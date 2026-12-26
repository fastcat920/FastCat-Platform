package control

import "github.com/jackc/pgx/v5"

// Only record the explicitly selected public origins, switches and revision
// numbers. Do not serialize request bodies, provider replies or template text.
type auditChange struct {
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
}

func switchChange(label string, before, after bool) auditChange {
	values := map[bool]string{true: "开启", false: "关闭"}
	return auditChange{label, values[before], values[after]}
}
func auditChanges(q *request, tx pgx.Tx, target, reason string, changes ...auditChange) error {
	diff := make([]auditChange, 0, len(changes))
	for _, c := range changes {
		if c.Before != c.After {
			diff = append(diff, c)
		}
	}
	_, err := tx.Exec(q, "UPDATE audit_events SET target=$2,reason=$3,changes=$4 WHERE id=$1", q.auditID, target, reason, diff)
	return err
}
