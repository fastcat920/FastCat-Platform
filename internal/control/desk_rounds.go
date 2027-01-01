package control

import (
	"context"
	_ "embed"
	"strconv"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

//go:embed desk_rounds.sql
var deskRoundsSchema string

func chatChannel(q *request) string {
	if q.visitor != "" {
		return "guest"
	}
	if q.device != "" {
		return "client"
	}
	return "member"
}

// sendMessage holds the thread lock and has already checked the idempotency key.
func startRound(q *request, tx pgx.Tx, t *api.Thread, now int64) error {
	if t.Closed {
		t.Round++
	}
	t.Channel = chatChannel(q)
	_, err := tx.Exec(q, `UPDATE support_threads SET desk_subject='',desk_priority=1,desk_progress='active',desk_due=0,desk_revision=desk_revision+1,round_no=$2,channel=$3,closed=false,ai_active=false,human_only=false,last_seat='',moved_at=0 WHERE id=$1`, t.ID, t.Round, t.Channel)
	if err != nil {
		return err
	}
	_, err = tx.Exec(q, "INSERT INTO support_rounds(thread_id,round_no,channel,started) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING", t.ID, t.Round, t.Channel, now)
	return err
}

// Welcome and queue notices belong to the transcript. They do not acknowledge
// a customer's question, affect assignment, or send a staff notification.
func deskSystemText(q context.Context, tx pgx.Tx, t api.Thread, key, text string, now int64) error {
	if text == "" {
		return nil
	}
	_, err := tx.Exec(q, `INSERT INTO support_messages(thread_id,round_no,actor,from_staff,sender,body,op_key,fingerprint,created)
 VALUES($1,$2,'desk/system',true,'系统提示',$3,$4,'',$5) ON CONFLICT DO NOTHING`, t.ID, t.Round, text, key+"-"+strconv.FormatInt(t.Round, 10), now)
	return err
}

func recordReception(q *request, tx pgx.Tx, t api.Thread, now int64) error {
	if q.staff.ID != "" {
		_, err := tx.Exec(q, `UPDATE support_rounds SET first_human=greatest(started,$3) WHERE thread_id=$1 AND round_no=$2 AND first_human=0`, t.ID, t.Round, now)
		return err
	}
	if !t.Closed && t.Latest > 0 {
		return nil
	}
	p, err := readDeskPolicy(q, tx)
	if err != nil {
		return err
	}
	if err = deskSystemText(q, tx, t, "welcome", p.Welcome, now); err != nil {
		return err
	}
	if p.Queue != "" {
		var waiting bool
		if err = tx.QueryRow(q, "SELECT assigned IS NULL AND NOT ai_active FROM support_threads WHERE id=$1", t.ID).Scan(&waiting); err != nil {
			return err
		}
		if waiting {
			return deskSystemText(q, tx, t, "queue", p.Queue, now)
		}
	}
	return nil
}
