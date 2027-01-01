package control_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

// This is the original wire shape. In particular, an offline retry may reach
// the updated server with an operation key first used before the migration.
type oldDeskPost struct {
	Thread string `json:"thread"`
	Key    string `json:"key"`
	Text   string `json:"text"`
	Image  []byte `json:"image,omitempty"`
}

func TestDeskUpgradeLegacyData(t *testing.T) {
	ctx := t.Context()
	// newFixture creates an isolated, disposable schema in the local lab.
	// Keep the signed sessions and restore just the pre-desk table shapes,
	// then insert legacy rows without relying on any new columns or triggers.
	f := newFixture(t, time.Minute)
	desk, seat := f.staffAccount(t, "oldseat", "support")
	other, _ := f.staffAccount(t, "oldother", "support")
	manager, _ := f.staffAccount(t, "oldmanager", "manager")
	member := f.device(t)
	_, err := member.Login(ctx, mail, pass, "legacy client")
	must(t, err)
	guest := f.guestClient(t)
	var m, g api.Thread
	must(t, member.Do(ctx, "POST", "/v1/support/open", nil, &m))
	must(t, guest.Do(ctx, "POST", "/v1/support/open", nil, &g))
	noticeExec(t, f, `
    DROP TRIGGER assist_stop ON support_threads;
    DROP TRIGGER assist_seat_updated ON notification_duty;
    DROP VIEW assist_allowed_staff;
    DROP TRIGGER support_round_transfer ON support_threads;
    DROP TRIGGER z_desk_cancel ON support_threads;
    DROP TABLE desk_ai_jobs,desk_policy,support_rounds,notification_desk_presence;
    ALTER TABLE support_messages DROP COLUMN round_no;
    ALTER TABLE support_threads DROP COLUMN round_no, DROP COLUMN channel,
      DROP COLUMN ai_active, DROP COLUMN human_only, DROP COLUMN last_seat, DROP COLUMN moved_at;
    ALTER TABLE staff DROP COLUMN seat_only;
    ALTER TABLE notification_duty DROP COLUMN seat_enabled, DROP COLUMN supervisor,
      DROP COLUMN capabilities, DROP COLUMN max_capacity;
    INSERT INTO support_ai_providers(id,name,protocol,endpoint,secret,enabled,revision)
      VALUES ('oldprovider','legacy','openai','https://example.invalid',decode('012345','hex'),false,7);
    INSERT INTO support_ai_models(id,provider,name,model,kind,enabled,is_default,max_tokens)
      VALUES ('oldmodel','oldprovider','legacy','oldchat','chat',false,false,512);
    INSERT INTO support_ai_agents(id,name,profession,description,instructions,model,scope,detail,markdown,datetime,enabled)
      VALUES ('oldagent','oldagent','','','legacy instructions','oldmodel','none','auto',false,false,true);`)
	now := time.Now().Unix()
	noticeExec(t, f, `INSERT INTO notification_duty(staff_id,mode,start_min,end_min,auto_assign,capacity,last_assigned,revision)
      VALUES($1,'on',1320,360,true,3,$2,9)`, seat.ID, now-100)
	noticeExec(t, f, "UPDATE support_threads SET assigned=$2,latest=$3 WHERE id=$1", m.ID, seat.ID, now-60)
	noticeExec(t, f, "UPDATE support_threads SET closed=true,latest=$2 WHERE id=$1", g.ID, now-180)
	old := oldDeskPost{Thread: m.ID, Key: "preserved", Text: "original question"}
	raw, err := json.Marshal(old)
	must(t, err)
	var seq int64
	must(t, f.db.QueryRow(ctx, `INSERT INTO support_messages(thread_id,actor,from_staff,sender,body,op_key,fingerprint,created)
      SELECT id,account_id,false,'用户',$2,$3,$4,$5 FROM support_threads WHERE id=$1 RETURNING seq`,
		m.ID, old.Text, old.Key, api.Hash(raw), now-60).Scan(&seq))
	noticeExec(t, f, "INSERT INTO notification_waiting(thread_id,first_seq,waiting_since,latest_seq) VALUES($1,$2,$3,$2)", m.ID, seq, now-60)
	noticeExec(t, f, `INSERT INTO support_permissions(thread_id,staff_id,scope,expires,session_digest)
        VALUES($1,$2,'diagnose',$3,$4)`, m.ID, seat.ID, now+300, api.Hash([]byte(member.Token)))
	noticeExec(t, f, `INSERT INTO support_messages(thread_id,actor,from_staff,sender,body,op_key,fingerprint,created)
      VALUES ($1,'guest-'||$1,false,'访客','previous question','g1','old1',$3),
             ($1,$2,true,'oldseat','previous reply','a1','old2',$4)`, g.ID, seat.ID, now-240, now-180)
	for range 2 {
		must(t, f.svc.Migrate(ctx))
		noticeCount(t, f, `SELECT count(*) FROM staff s JOIN notification_duty d ON s.id=d.staff_id
        WHERE s.id=$1 AND NOT s.seat_only AND s.role='support' AND d.seat_enabled AND NOT d.supervisor
        AND d.auto_assign AND d.capacity=3 AND d.max_capacity=50 AND d.revision=9 AND d.mode='on'
        AND d.start_min=1320 AND d.end_min=360 AND d.last_assigned=$2 AND notification_on_duty(s.id,$3)`, 1, seat.ID, now-100, now)
		noticeCount(t, f, `SELECT count(*) FROM support_ai_providers p JOIN support_ai_models m ON m.provider=p.id
          JOIN support_ai_agents a ON a.model=m.id WHERE p.id='oldprovider' AND p.secret=decode('012345','hex')
          AND NOT p.enabled AND p.revision=7 AND a.instructions='legacy instructions' AND m.model='oldchat'`, 1)
		noticeCount(t, f, "SELECT count(*) FROM desk_policy WHERE revision=0 AND config->>'mode'='manual' AND config->>'agentId'=''", 1)
		noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE round_no=1", 3)
		noticeCount(t, f, "SELECT count(*) FROM support_rounds", 0)
		noticeCount(t, f, "SELECT count(*) FROM desk_ai_jobs", 0)
	}
	var queue []api.Thread
	must(t, desk.Do(ctx, "GET", "/v1/admin/support", nil, &queue))
	expect(t, len(queue) == 1 && queue[0].ID == m.ID && queue[0].Mine && queue[0].Unread == 1 &&
		queue[0].WaitingSince == now-60 && queue[0].DiagnoseUntil == now+300, "legacy queue, ownership or consent lost")
	const messages = "/v1/admin/support/messages"
	expect(t, other.Do(ctx, "POST", messages, api.ChatCursor{Thread: m.ID}, nil) != nil, "unrelated seat accessed private history")
	const stats = "/v1/admin/support/stats/30"
	expect(t, errors.Is(desk.Do(ctx, "GET", stats, nil, nil), api.Error{Code: "forbidden"}), "legacy seat got management rights")
	var history api.ChatPage
	must(t, guest.Do(ctx, "POST", "/v1/support/messages", api.ChatCursor{Thread: g.ID}, &history))
	expect(t, history.Thread.Closed && history.Thread.Channel == "guest" && !history.Thread.CanRate &&
		len(history.Messages) == 2 && history.Messages[0].Source == "user" && history.Messages[1].Source == "human" &&
		history.Messages[1].Text == "previous reply", "old transcript reclassified or scored")
	var replay struct {
		Seq   int64
		Staff bool
		Text  string
	}
	must(t, member.Do(ctx, "POST", "/v1/support/send", old, &replay))
	expect(t, replay.Seq == seq && !replay.Staff && replay.Text == old.Text, "legacy retry did not replay")
	const send = "/v1/admin/support/send"
	must(t, desk.Do(ctx, "POST", send, oldDeskPost{Thread: m.ID, Key: "answer1", Text: "reply"}, nil))
	must(t, desk.Do(ctx, "POST", "/v1/admin/support/"+m.ID+"/close", nil, nil))
	noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE thread_id=$1", 2, m.ID)
	noticeCount(t, f, "SELECT count(*) FROM support_permissions WHERE thread_id=$1", 0, m.ID)
	noticeCount(t, f, "SELECT count(*) FROM support_rounds", 0)

	// A real new question starts a measurable round. Re-running the migration
	// must preserve both the policy edit and the boundary with old history.
	var policy map[string]any
	must(t, manager.Do(ctx, "GET", deskPolicyPath, nil, &policy))
	policy["autoAssign"] = false
	must(t, manager.Do(ctx, "POST", deskPolicyPath, policy, nil))
	must(t, guest.Do(ctx, "POST", "/v1/support/send", oldDeskPost{Thread: g.ID, Key: "g2", Text: "new question"}, nil))
	must(t, desk.Do(ctx, "POST", "/v1/admin/support/"+g.ID+"/claim", nil, nil))
	must(t, desk.Do(ctx, "POST", send, oldDeskPost{Thread: g.ID, Key: "answer2", Text: "new reply"}, nil))
	must(t, desk.Do(ctx, "POST", "/v1/admin/support/"+g.ID+"/close", nil, nil))
	must(t, f.svc.Migrate(ctx))
	noticeCount(t, f, `SELECT count(*) FROM desk_policy WHERE revision=1 AND config->>'autoAssign'='false'`, 1)
	noticeCount(t, f, `SELECT count(*) FROM support_rounds WHERE thread_id=$1 AND round_no=2 AND channel='guest'
       AND first_human>=started AND ended>=first_human AND rating=0 AND seat=$2`, 1, g.ID, seat.ID)
	var result struct {
		Summary struct{ Total, Closed, FirstReplies, Rated int }
	}
	must(t, manager.Do(ctx, "GET", stats, nil, &result))
	expect(t, result.Summary.Total == 1 && result.Summary.Closed == 1 && result.Summary.FirstReplies == 1 &&
		result.Summary.Rated == 0, "legacy history distorted new metrics: %+v", result)
}
