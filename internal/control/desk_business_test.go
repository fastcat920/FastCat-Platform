package control_test

import (
	"fastcat.local/platform/api"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDeskReadOnlySelfService(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	a := enableWorkerModel(t, f)
	noticeExec(t, f, "UPDATE support_ai_agents SET business=true WHERE id=$1", a)
	f.svc.AssistantTransport = aiHTTP(func(r *http.Request) (*http.Response, error) {
		t.Error("unexpected external request")
		return nil, http.ErrNotSupported
	})
	guest := f.guestClient(t)
	var th api.Thread
	must(t, guest.Do(ctx, "POST", "/v1/support/open", nil, &th))
	must(t, guest.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Text: "我的套餐", Key: "guest"}, nil))
	_, e := f.svc.ProcessDeskAI(ctx)
	must(t, e)
	noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE thread_id=$1 AND body LIKE '请登录%'", 1, th.ID)
	member := f.device(t)
	_, e = member.Login(ctx, mail, pass, "Mobile")
	must(t, e)
	var m api.Thread
	must(t, member.Do(ctx, "POST", "/v1/support/open", nil, &m))
	for i, text := range []string{"套餐信息", "我的套餐", "还有多久到期", "那设备呢", "我的设备", "订单状态", "可用节点", "客户端版本"} {
		must(t, member.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: m.ID, Text: text, Key: "key" + strconv.Itoa(i)}, nil))
		ok, e := f.svc.ProcessDeskAI(ctx)
		must(t, e)
		expect(t, ok, "missing reply %s", text)
		noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE thread_id=$1 AND op_key LIKE 'business-%' AND actor='desk/ai' AND body NOT LIKE '请登录%'", i+1, m.ID)
	}

	for _, part := range []string{"我的套", "餐还有多久到期"} {
		must(t, member.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: m.ID, Text: part, Key: "split" + strconv.Itoa(len(part))}, nil))
	}
	_, e = f.svc.ProcessDeskAI(ctx)
	must(t, e)
	noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE thread_id=$1 AND op_key LIKE 'business-%' AND actor='desk/ai'", 9, m.ID)
	noticeExec(t, f, "UPDATE support_ai_agents SET autonomous=true,scope='none' WHERE id=$1", a)
	f.svc.AssistantTransport = aiHTTP(func(r *http.Request) (*http.Response, error) {
		b, e := io.ReadAll(r.Body)
		if e != nil {
			return nil, e
		}
		if !strings.Contains(string(b), "你好") || strings.Contains(string(b), "客户端版本") || strings.Contains(string(b), "公开发布") || strings.Contains(string(b), "设备上限") {
			t.Error("business context disclosure")
		}
		return workerReply()
	})
	must(t, member.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: m.ID, Text: "你好", Key: "next"}, nil))
	_, e = f.svc.ProcessDeskAI(ctx)
	must(t, e)
	noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE thread_id=$1 AND body=$2", 1, m.ID, deskWorkerAnswer)
	noticeExec(t, f, "UPDATE support_ai_agents SET business=false WHERE id=$1", a)
	must(t, member.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: m.ID, Text: "我的套餐", Key: "revoked"}, nil))
	_, e = f.svc.ProcessDeskAI(ctx)
	must(t, e)
	noticeCount(t, f, "SELECT count(*) FROM support_rounds WHERE thread_id=$1 AND handoff='business_disabled'", 1, m.ID)
}
