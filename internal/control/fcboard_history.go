package control

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

func (s *Server) fcReadHistory(w http.ResponseWriter, r *http.Request, a fcAccount, path string) {
	ctx := r.Context()
	q := r.URL.Query()
	var requested int64
	if ids, ok := q["id"]; ok {
		n, err := strconv.ParseInt(ids[0], 10, 64)
		if err != nil || n <= 0 || len(ids) != 1 {
			fcFailure(w, 400, "无效的编号")
			return
		}
		requested = n
	}
	if path == "ticket/fetch" {
		rows, e := s.DB.Query(ctx, `SELECT original,thread_id,round_no FROM fcboard_tickets
     WHERE account_id=$1 AND source=$2 AND ($3::bigint=0 OR legacy_id=$3) ORDER BY legacy_id DESC LIMIT 500`, a.ID, a.Source, requested)
		if e != nil {
			fcFailure(w, 503, "暂时无法读取工单")
			return
		}
		type history struct {
			Record FCBoardTicket
			Thread string
			Round  int64
		}
		data, e := pgx.CollectRows(rows, pgx.RowToStructByPos[history])
		if e != nil {
			fcFailure(w, 503, "暂时无法读取工单")
			return
		}
		list := []FCBoardTicket{}
		for _, v := range data {
			list = append(list, v.Record)
		}
		if requested == 0 {
			fcData(w, list)
			return
		}
		if len(data) != 1 {
			fcFailure(w, 404, "找不到对应工单")
			return
		}
		v := data[0]
		msgs, e := s.DB.Query(ctx, `SELECT seq,from_staff,body,created FROM support_messages WHERE thread_id=$1 AND round_no=$2 ORDER BY seq`, v.Thread, v.Round)
		if e != nil {
			fcFailure(w, 503, "暂时无法读取工单")
			return
		}
		defer msgs.Close()
		parts := []map[string]any{}
		for msgs.Next() {
			var seq, at int64
			var staff bool
			var body string
			if msgs.Scan(&seq, &staff, &body, &at) != nil {
				fcFailure(w, 503, "暂时无法读取工单")
				return
			}
			parts = append(parts, map[string]any{"id": seq, "ticket_id": requested, "is_me": !staff, "is_admin": staff, "message": body, "created_at": at})
		}
		if msgs.Err() != nil {
			fcFailure(w, 503, "暂时无法读取工单")
			return
		}
		fcData(w, map[string]any{"id": requested, "user_id": a.Legacy, "subject": v.Record.Subject, "level": v.Record.Level, "status": v.Record.Status,
			"reply_status": v.Record.Reply, "created_at": v.Record.Created, "updated_at": v.Record.Updated, "message": parts})
		return
	}
	kind := "guide"
	if path == "notice/fetch" {
		kind = "notice"
	}
	// Historical plain articles remain available to authenticated old users
	// only until edited. Do not render unreviewed templates in a legacy WebView.
	rows, e := s.DB.Query(ctx, `SELECT f.original FROM fcboard_articles f JOIN articles p ON p.id=f.article_id
   WHERE source=$1 AND f.kind=$2 AND ($3::bigint=0 OR f.legacy_id=$3) AND p.revision=1 AND NOT p.ann_deleted
   AND (original->>'show')::boolean ORDER BY p.guide_position,p.updated DESC,f.legacy_id DESC`, a.Source, kind, requested)
	if e != nil {
		fcFailure(w, 503, "暂时无法读取内容")
		return
	}
	defer rows.Close()
	list := []map[string]any{}
	grouped := map[string][]map[string]any{}
	categories := []string{}
	for rows.Next() {
		var v FCBoardArticle
		if rows.Scan(&v) != nil {
			fcFailure(w, 503, "暂时无法读取内容")
			return
		}
		if !fcPlainArticle(v) {
			continue
		}
		if fcEnglish(r) {
			if v.TitleEN != "" {
				v.Title = v.TitleEN
			}
			if v.BodyEN != "" {
				v.Body = v.BodyEN
			}
			if v.CategoryEN != "" {
				v.Category = v.CategoryEN
			}
		}
		obj := map[string]any{"id": v.ID, "title": v.Title, "created_at": v.Created, "updated_at": v.Updated, "show": 1}
		if kind == "notice" {
			obj["content"] = v.Body
			list = append(list, obj)
		} else {
			if requested == 0 && !strings.Contains(strings.ToLower(v.Title), strings.ToLower(q.Get("keyword"))) {
				continue
			}
			obj["category"] = v.Category
			if requested != 0 {
				obj["body"] = v.Body
			}
			if grouped[v.Category] == nil {
				categories = append(categories, v.Category)
			}
			grouped[v.Category] = append(grouped[v.Category], obj)
		}
		if requested != 0 {
			fcData(w, obj)
			return
		}
	}
	if rows.Err() != nil {
		fcFailure(w, 503, "暂时无法读取内容")
		return
	}
	if requested != 0 {
		fcFailure(w, 404, "请在新版客户端查看内容")
		return
	}
	if kind == "guide" {
		if path == "knowledge/getCategory" {
			fcData(w, categories)
		} else {
			fcData(w, grouped)
		}
		return
	}
	current, _ := strconv.Atoi(q.Get("current"))
	size, _ := strconv.Atoi(q.Get("pageSize"))
	if size == 0 {
		size = 5
	}
	size = max(1, min(100, size))
	current = min(len(list)+1, max(1, current))
	start := min(len(list), (current-1)*size)
	fcJSON(w, 200, map[string]any{"data": list[start:min(len(list), start+size)], "total": len(list)})
}
