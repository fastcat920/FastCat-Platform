package control

import (
	"context"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/rulefeed"
	"fastcat.local/platform/network/split"
	"fmt"
	"github.com/jackc/pgx/v5"
	"log"
	"math"
	"net/netip"
	"slices"
	"time"
)

type ruleSchedule struct {
	Check     bool   `json:"check"`
	Weekly    bool   `json:"weekly"`
	Notify    bool   `json:"notify"`
	Day       int    `json:"day"`
	FetchAt   string `json:"fetchAt"`
	PublishAt string `json:"publishAt"`
	Platform  string `json:"platform"`
	Percent   int    `json:"percent"`
}
type ruleState struct {
	Settings  ruleSchedule `json:"settings"`
	Candidate *api.RuleSet `json:"candidate"`
	Tags      [3]string    `json:"-"`
	Checked   int64        `json:"checked"`
	Attempted int64        `json:"attempted"`
	Failures  int          `json:"failures"`
	Fault     string       `json:"fault"`
	Warning   string       `json:"warning"`
	Scheduled int64        `json:"scheduled"`
	Requested bool         `json:"requested"`
	Busy      int64        `json:"busy"`
}
type ruleRelease struct {
	Manifest api.RuleManifest `json:"manifest"`
	Platform string           `json:"platform"`
	Percent  int              `json:"percent"`
	Created  int64            `json:"created"`
	Kind     string           `json:"kind"`
}

func ruleTarget(p string, n int) bool {
	return n >= 1 && n <= 100 && slices.Contains([]string{"", "android", "ios", "tvos", "linux", "macos", "windows"}, p)
}
func (s ruleSchedule) valid() bool {
	for _, v := range []string{s.FetchAt, s.PublishAt} {
		t, e := time.Parse("15:04", v)
		if e != nil || t.Format("15:04") != v {
			return false
		}
	}
	return s.Day >= 0 && s.Day <= 6 && ruleTarget(s.Platform, s.Percent) && (!s.Weekly || s.Check && s.PublishAt > s.FetchAt)
}
func getRules(ctx context.Context, db networkReader, lock bool) (r ruleState, e error) {
	sql := "SELECT settings,candidate,COALESCE(tags,'[\"\",\"\",\"\"]'),checked,attempted,failures,fault,warning,scheduled,requested,busy_until FROM rule_catalog"
	if lock {
		sql += " FOR UPDATE"
	}
	e = db.QueryRow(ctx, sql).Scan(&r.Settings, &r.Candidate, &r.Tags, &r.Checked, &r.Attempted, &r.Failures, &r.Fault, &r.Warning, &r.Scheduled, &r.Requested, &r.Busy)
	return
}
func lastRule(ctx context.Context, db networkReader) (m api.RuleManifest, e error) {
	e = db.QueryRow(ctx, "SELECT manifest FROM rule_releases ORDER BY revision DESC LIMIT 1").Scan(&m)
	if e == pgx.ErrNoRows {
		e = nil
	}
	return
}

type ruleFetch func(context.Context, int, string) ([]byte, string, error)

func (s *Server) buildRules(ctx context.Context, r ruleState, fetch ruleFetch) (files api.RuleSet, objects [3][]byte, tags [3]string, err error) {
	for i := range objects {
		data, tag, e := fetch(ctx, i, r.Tags[i])
		if e != nil {
			err = fmt.Errorf("来源 %d 下载失败，保留上次版本", i+1)
			return
		}
		tags[i] = tag
		if data == nil && r.Candidate != nil {
			files[i] = r.Candidate[i]
			if err = s.DB.QueryRow(ctx, "SELECT body FROM rule_objects WHERE digest=$1", files[i].Digest).Scan(&objects[i]); err != nil {
				return
			}
			if api.Hash(objects[i]) != files[i].Digest {
				err = errors.New("缓存校验失败")
				return
			}
			continue
		}
		rows, e := rulefeed.Parse(i, data)
		if e != nil || len(rows) < [3]int{10000, 500, 100}[i] {
			err = fmt.Errorf("来源 %d 内容不完整或格式异常", i+1)
			return
		}
		raw, e := split.Pack(rows)
		if e != nil {
			err = e
			return
		}
		files[i] = api.RuleFile{Digest: api.Hash(raw), Count: len(rows), Size: len(raw)}
		if i > 0 {
			for _, line := range rows {
				p, _ := netip.ParsePrefix(line)
				files[i].Coverage += math.Ldexp(1, -p.Bits())
			}
		}
		objects[i] = raw
	}
	_, err = split.Load(objects)
	return
}
func ruleWarning(files, prev api.RuleSet) string {
	for i, f := range files {
		before := prev[i]
		if before.Count > 0 && (f.Count*10 < before.Count*8 || f.Count*10 > before.Count*13 || f.Coverage < before.Coverage*.8 || f.Coverage > before.Coverage*1.3) {
			return "规则数量或地址覆盖范围异常，已暂停自动发布"
		}
	}
	return ""
}
func (s *Server) refreshRules(ctx context.Context, r ruleState, fetch ruleFetch) error {
	files, objects, tags, err := s.buildRules(ctx, r, fetch)
	if err != nil {
		_, e := s.DB.Exec(ctx, "UPDATE rule_catalog SET failures=failures+1,fault=$1,busy_until=0,tags=NULL WHERE attempted=$2", err.Error(), r.Attempted)
		return e
	}
	tx, e := s.DB.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	current, e := getRules(ctx, tx, true)
	if e != nil || current.Attempted != r.Attempted {
		return e
	}
	prev, e := lastRule(ctx, tx)
	if e != nil {
		return e
	}
	for i, b := range objects {
		if _, e = tx.Exec(ctx, "INSERT INTO rule_objects(digest,body) VALUES($1,$2) ON CONFLICT(digest) DO UPDATE SET body=excluded.body WHERE rule_objects.body<>excluded.body", files[i].Digest, b); e != nil {
			return e
		}
	}
	_, e = tx.Exec(ctx, "UPDATE rule_catalog SET checked=$1,candidate=$2,tags=$3,busy_until=0,failures=0,fault='',warning=$4", r.Attempted, files, tags, ruleWarning(files, prev.Files))
	if e != nil {
		return e
	}
	if e = removeOldRules(ctx, tx); e != nil {
		return e
	}
	return tx.Commit(ctx)
}
func removeOldRules(ctx context.Context, tx pgx.Tx) error {
	// Keep releases still serving a platform/bucket, even outside the undo window.
	_, e := tx.Exec(ctx, `DELETE FROM rule_releases a WHERE revision NOT IN(SELECT revision FROM rule_releases ORDER BY revision DESC LIMIT 12)
 AND EXISTS(SELECT FROM rule_releases b WHERE b.revision>a.revision AND (b.platform='' OR b.platform=a.platform) AND b.percent>=a.percent);
 DELETE FROM rule_objects o WHERE NOT EXISTS(SELECT FROM rule_releases r,jsonb_array_elements(r.manifest->'files') f WHERE f->>'digest'=o.digest)
 AND NOT EXISTS(SELECT FROM rule_catalog c,jsonb_array_elements(c.candidate) f WHERE f->>'digest'=o.digest)`)
	return e
}

// All publish paths hold the singleton row lock. A rollback signs a new revision.
func (s *Server) publishRules(ctx context.Context, tx pgx.Tx, files api.RuleSet, platform string, percent int, kind, actor string, now int64) error {
	if !ruleTarget(platform, percent) {
		return bad
	}
	prev, e := lastRule(ctx, tx)
	if e != nil {
		return e
	}
	if kind == "restore" || kind == "manual" && (percent < 100 || platform != "") {
		// Do not silently widen a canary or override an operator rollback.
		_, e = tx.Exec(ctx, `UPDATE rule_catalog SET settings=jsonb_set(settings,'{weekly}','false')`)
		if e != nil {
			return e
		}
	}
	if prev.Files == files {
		var same bool
		if e = tx.QueryRow(ctx, "SELECT platform=$1 AND percent=$2 FROM rule_releases WHERE revision=$3", platform, percent, prev.Revision).Scan(&same); e != nil {
			return e
		}
		if same {
			return nil
		}
	}
	var packed [3][]byte
	for i, f := range files {
		if e = tx.QueryRow(ctx, "SELECT body FROM rule_objects WHERE digest=$1", f.Digest).Scan(&packed[i]); e != nil {
			return e
		}
		if api.Hash(packed[i]) != f.Digest || len(packed[i]) != f.Size {
			return bad
		}
	}
	if _, e = split.Load(packed); e != nil {
		return e
	}
	m := api.RuleManifest{Format: 1, Revision: prev.Revision + 1, Files: files}
	m.Sign(s.Key)
	if !m.Valid() {
		return bad
	}
	if _, e = tx.Exec(ctx, `INSERT INTO rule_releases(revision,manifest,platform,percent,kind,actor,created) VALUES($1,$2,$3,$4,$5,$6,$7)`, m.Revision, m, platform, percent, kind, actor, now); e != nil {
		return e
	}
	return removeOldRules(ctx, tx)
}

var ruleLocation = time.FixedZone("UTC+8", 8*3600)

func (s *Server) ruleCycle(ctx context.Context, when time.Time, fetch ruleFetch) error {
	now := when.Unix()
	local := when.In(ruleLocation)
	midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, ruleLocation).Unix()
	tx, e := s.DB.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	r, e := getRules(ctx, tx, true)
	if e != nil || r.Busy > now {
		return e
	}
	cfg := r.Settings
	clock := local.Format("15:04")
	if r.Requested || cfg.Check && clock >= cfg.FetchAt && (r.Checked < midnight && now-r.Attempted >= 3600 || r.Busy != 0) {
		r.Attempted = now
		if _, e = tx.Exec(ctx, "UPDATE rule_catalog SET requested=false,attempted=$1,busy_until=$2", now, now+180); e != nil {
			return e
		}
		if e = tx.Commit(ctx); e != nil {
			return e
		}
		return s.refreshRules(ctx, r, fetch)
	}
	if cfg.Weekly && r.Candidate != nil && int(local.Weekday()) == cfg.Day && clock >= cfg.PublishAt && r.Scheduled < midnight && r.Checked >= midnight && r.Fault == "" && r.Warning == "" {
		if e = pgx.BeginFunc(ctx, tx, func(sub pgx.Tx) error {
			return s.publishRules(ctx, sub, *r.Candidate, cfg.Platform, cfg.Percent, "auto", "", now)
		}); e != nil {
			if _, e = tx.Exec(ctx, "UPDATE rule_catalog SET fault='自动发布校验失败，已保留旧版本',scheduled=$1,tags=NULL", now); e != nil {
				return e
			}
			return tx.Commit(ctx)
		}
		if _, e = tx.Exec(ctx, "UPDATE rule_catalog SET scheduled=$1", now); e != nil {
			return e
		}
		return tx.Commit(ctx)
	}
	return nil
}

// Runs in the panel's background task group which owns the publication key.
func (s *Server) RunRuleLibrary(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	var nextHealth time.Time
	for ctx.Err() == nil {
		job, cancel := context.WithTimeout(ctx, 2*time.Minute)
		if e := s.TrackJob(ctx, "分流规则同步", 30, func() error { return s.ruleCycle(job, time.Now(), rulefeed.Fetch) }); e != nil && ctx.Err() == nil {
			log.Printf("rule library task failed (%T)", e)
		}
		cancel()
		if !time.Now().Before(nextHealth) {
			health, stop := context.WithTimeout(ctx, 10*time.Second)
			if e := s.checkRuleHealth(health, time.Now().Unix()); e != nil && ctx.Err() == nil {
				log.Printf("rule health check failed (%T)", e)
			}
			stop()
			nextHealth = time.Now().Add(10 * time.Minute)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.ruleWake:
		}
	}
}
