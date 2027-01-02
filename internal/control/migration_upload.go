package control

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"io"
	"net/http"
	"os/exec"
	"path"
	"sync"
	"time"

	"fastcat.local/platform/tools/fcboard"
	"github.com/jackc/pgx/v5"
)

// One maintenance operation per API instance. Only the originating manager
// session can inspect the preview, stage the write or confirm it.
type migrationSlot struct {
	sync.Mutex
	current *pendingMigration
}
type pendingMigration struct {
	ID      string        `json:"id"`
	Report  FCBoardReport `json:"report"`
	Expires int64         `json:"expires"`
	Checks  int           `json:"checks"`
	owner   string
	data    *FCBoardSnapshot
	tx      pgx.Tx
	timer   *time.Timer
}

func (m *migrationSlot) clear() {
	p := m.current
	if p == nil {
		return
	}
	m.current = nil
	p.timer.Stop()
	if p.tx != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = p.tx.Rollback(ctx)
	}
}
func (m *migrationSlot) schedule(p *pendingMigration, d time.Duration) {
	if p.timer != nil {
		p.timer.Stop()
	}
	p.Expires = time.Now().Add(d).Unix()
	p.timer = time.AfterFunc(d, func() {
		m.Lock()
		defer m.Unlock()
		if m.current == p && time.Now().Unix() >= p.Expires {
			m.clear()
		}
	})
}
func (s *Server) migrationStatus(q *request) (any, error) {
	_, err := exec.LookPath("python3")
	result := map[string]any{"data_only": s.FCBoard.dataOnly(), "enabled": s.FCBoard.canImport(), "converter": err == nil}
	settings, err := s.readLegacy(q)
	if err != nil {
		return nil, err
	}
	result["legacy"] = s.legacyActive(settings)
	events, e := s.DB.Query(q, `SELECT occurred,action,outcome FROM audit_events WHERE action IN ('POST /v1/admin/migration/commit','POST /v1/admin/migration/rollback','POST /v1/admin/migration/stage') ORDER BY occurred DESC LIMIT 12`)
	if e != nil {
		return nil, e
	}
	records, e := pgx.CollectRows(events, pgx.RowToStructByPos[struct {
		At      time.Time `json:"at"`
		Action  string    `json:"action"`
		Outcome string    `json:"outcome"`
	}])
	if e != nil {
		return nil, e
	}
	result["events"] = records
	if s.FCBoard != nil {
		rows, e := s.DB.Query(q, "SELECT source,captured,result,imported_at FROM fcboard_import ORDER BY imported_at DESC LIMIT 20")
		if e != nil {
			return nil, e
		}
		history, e := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
			Source   string        `json:"source"`
			Captured int64         `json:"captured"`
			Result   FCBoardReport `json:"report"`
			At       time.Time     `json:"at"`
		}])
		if e != nil {
			return nil, e
		}
		result["history"] = history
	}
	m := &s.migration
	if m.TryLock() {
		defer m.Unlock()
		if p := m.current; p != nil && p.owner == q.token {
			copy := *p
			result["pending"] = copy
		}
	}
	return result, nil
}
func migrationBlock(reason string) map[string]string { return map[string]string{"blocked": reason} }
func (s *Server) migrationPreview(q *request) (any, error) {
	if !q.staff.HasRole("manager") {
		return nil, forbidden
	}
	m := &s.migration
	if !m.TryLock() {
		return migrationBlock("另有迁移任务正在运行"), nil
	}
	defer m.Unlock()
	if m.current != nil {
		return migrationBlock("已有预览，请先取消或等待过期"), nil
	}
	rc := http.NewResponseController(q.w)
	_ = rc.SetReadDeadline(time.Now().Add(2 * time.Minute))
	_ = rc.SetWriteDeadline(time.Now().Add(18 * time.Minute))
	r, e := q.r.MultipartReader()
	if e != nil {
		return nil, bad
	}
	files := make([]fcboard.Input, 4)
	remaining := fcboard.UploadLimit
	empty := sha256.Sum256(nil)
	hashes := [4]string{"", hex.EncodeToString(empty[:]), hex.EncodeToString(empty[:]), ""}
	for {
		part, e := r.NextPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, bad
		}
		i, ok := map[string]int{"panel": 0, "devices": 1, "extra": 2, "avatars": 3}[part.FormName()]
		if !ok || files[i].Size != 0 {
			return nil, bad
		}
		h := sha256.New()
		var chunks []io.Reader
		for {
			buf := make([]byte, min(remaining+1, 256<<10))
			n, err := io.ReadFull(part, buf)
			if n > remaining {
				return migrationBlock("上传文件合计超过 256 MiB"), nil
			}
			if n > 0 {
				remaining -= n
				files[i].Size += uint32(n)
				h.Write(buf[:n])
				chunks = append(chunks, bytes.NewReader(buf[:n]))
			}
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				break
			}
			if err != nil {
				return nil, bad
			}
		}
		if files[i].Size == 0 {
			return nil, bad
		}
		hashes[i] = hex.EncodeToString(h.Sum(nil))
		files[i].Reader = io.MultiReader(chunks...)
	}
	if files[0].Size == 0 || (!s.FCBoard.dataOnly() && files[1].Size == 0) || string(q.raw) != hashes[0]+hashes[1]+hashes[2]+hashes[3] {
		return nil, bad
	}
	if files[3].Size > 64<<20 {
		return migrationBlock("头像 ZIP 不能超过 64 MiB"), nil
	}
	ctx, cancel := context.WithTimeout(q, 15*time.Minute)
	defer cancel()
	convert := fcboard.Convert
	if s.FCBoard.dataOnly() {
		convert = fcboard.ConvertData
	}
	raw, e := convert(ctx, files[:3])
	if e != nil {
		switch e {
		case fcboard.ErrOutputLimit:
			return migrationBlock("转换后的迁移快照超过服务端容量上限，请核查源库体量。"), nil
		case fcboard.ErrMemory:
			return migrationBlock("迁移转换器内存不足，请检查服务器可用内存及进程限制。"), nil
		case context.DeadlineExceeded:
			return migrationBlock("备份转换超时，尚未写入。"), nil
		}
		if s.FCBoard.dataOnly() {
			return migrationBlock("备份转换失败，请检查旧面板表结构、字段类型和停写时间。无需提供冻结资料。"), nil
		}
		return migrationBlock("解析失败，请核对 MySQL 备份、PostgreSQL COPY 备份和冻结资料的格式及控制数，并检查解压大小和服务器资源"), nil
	}
	var converted struct {
		Review   map[string]string `json:"review"`
		Blocked  string            `json:"blocked"`
		Snapshot *FCBoardSnapshot  `json:"snapshot"`
		Missing  []string          `json:"missing"`
		Counts   map[string]int    `json:"counts"`
	}
	// Only decode the output of our embedded, typed projection here. The
	// external snapshot decoder still uses strictjson for untrusted snapshots.
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&converted) != nil || decoder.Decode(new(any)) != io.EOF {
		return nil, bad
	}
	if converted.Blocked != "" {
		return migrationBlock(converted.Blocked), nil
	}
	if converted.Review != nil {
		return map[string]any{"review": converted.Review}, nil
	}
	if len(converted.Missing) > 0 {
		return map[string]any{"missing": converted.Missing, "counts": converted.Counts}, nil
	}
	if !fcComplete(converted.Snapshot) || !converted.Snapshot.Handoff.Direct {
		return migrationBlock("快照不完整，无法迁移"), nil
	}
	if !s.FCBoard.canImport() {
		return migrationBlock("请先在服务端配置独立迁移密钥、旧网关密钥和兼容期限"), nil
	}
	x := converted.Snapshot
	if files[3].Size != 0 {
		archive, e := io.ReadAll(files[3].Reader)
		if e != nil || x.attachAvatars(archive) != nil {
			return migrationBlock("头像包缺少匹配的图片或格式不正确，请上传旧站 storage/app/avatars 目录的完整 ZIP。"), nil
		}
	}
	report, e := s.ImportFCBoard(ctx, x, false)
	if e != nil {
		return migrationFailure(ctx, e, report), nil
	}
	if report.Replay {
		return migrationBlock("该快照已迁入，请查看历史记录"), nil
	}
	p := &pendingMigration{ID: id(), Report: report, owner: q.token, data: x}
	m.current = p
	m.schedule(p, 10*time.Minute)
	return *p, nil
}
func (s *Server) migrationAction(q *request) (any, error) {
	var req struct {
		ID string `json:"id"`
	}
	if !q.staff.HasRole("manager") || q.decode(&req) != nil {
		return nil, forbidden
	}
	m := &s.migration
	if !m.TryLock() {
		return nil, bad
	}
	defer m.Unlock()
	p := m.current
	if p == nil || p.owner != q.token || req.ID != p.ID {
		return nil, bad
	}
	if path.Base(q.r.URL.Path) == "rollback" {
		m.clear()
		return map[string]bool{"rolled_back": true}, nil
	}
	if !s.FCBoard.canImport() || time.Now().Unix() >= p.Expires {
		m.clear()
		return nil, bad
	}
	switch path.Base(q.r.URL.Path) {
	case "stage":
		if p.tx != nil {
			return nil, bad
		}
		_ = http.NewResponseController(q.w).SetWriteDeadline(time.Now().Add(16 * time.Minute))
		ctx, cancel := context.WithTimeout(q, 15*time.Minute)
		defer cancel()
		tx, e := s.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
		if e != nil {
			return nil, e
		}
		p.tx = tx
		valid := false
		defer func() {
			if !valid {
				m.clear()
			}
		}()
		if _, e = tx.Exec(ctx, "SET LOCAL idle_in_transaction_session_timeout='150s'"); e != nil {
			return nil, e
		}
		report, e := s.stageFCBoard(ctx, tx, p.data)
		if e != nil {
			return migrationFailure(ctx, e, report), nil
		}
		if report.Replay || report.verifiedChecks == 0 {
			return nil, bad
		}
		p.Checks = report.verifiedChecks
		p.Report = report
		p.data = nil
		m.schedule(p, 2*time.Minute)
		valid = true
		return *p, nil
	case "commit":
		if p.tx == nil || p.Checks == 0 {
			return nil, bad
		}
		defer m.clear()
		if e := commitFCBoard(q, p.tx); e != nil {
			return nil, e
		}
		return map[string]bool{"committed": true}, nil
	}
	return nil, bad
}

func migrationFailure(ctx context.Context, err error, r FCBoardReport) map[string]any {
	msg := "迁移校验未通过，未提交数据。"
	var pg *pgconn.PgError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
		msg = "迁移处理超时，未提交数据。请检查数据库性能与可用内存。"
	case errors.As(err, &pg):
		msg = "数据库执行失败（SQLSTATE " + pg.Code + "），未提交数据。"
	case len(r.Issues) == 0:
		msg = "迁移未提交，请核对快照时间、迁移记录及数据库连接。"
	}
	return map[string]any{"blocked": msg, "report": r}
}
