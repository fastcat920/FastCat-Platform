package control

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"time"

	"fastcat.local/platform/sdk/remote"
	"github.com/jackc/pgx/v5"
)

func init() {
	noticeCatalog["desktop.alert"] = noticeSpec{"客户端版本发布异常", "admin", "versions", noticeText{"客户端版本发布异常", "{platform} {version} · {reason}。请检查版本发布记录。"}, noticeText{"Client release alert", "{platform} {version} · {reason}. Check release history."}, []string{"platform", "version", "reason"}}
}

// Only authenticated, distinct device outcomes in the current rollout step
// may advance it. Silence after an attempt is not evidence of success.
type releaseHealth struct {
	Downloads, DownloadFailed, Attempts, Installed, Failed, Reverted, Resumes, ResumeFailed int64
}

func (h releaseHealth) decision(p remote.DesktopPolicy, ratio int, age int64) (int, string) {
	if !p.AutoPause || ratio == 0 || p.MinSamples < 10 {
		return ratio, ""
	}
	failed := func(total, bad int64, threshold int) bool {
		return total >= int64(p.MinSamples) && bad*100 >= total*int64(threshold)
	}
	switch {
	case failed(h.Attempts, h.Reverted, 2):
		return 0, "回退率达到 2%"
	case failed(h.Attempts, h.Failed, p.FailurePercent):
		return 0, fmt.Sprintf("安装失败率达到 %d%%", p.FailurePercent)
	case failed(h.Downloads, h.DownloadFailed, 15):
		return 0, "下载失败率达到 15%"
	case failed(h.Resumes, h.ResumeFailed, 10):
		return 0, "连接恢复失败率达到 10%"
	}
	if !p.AutoRollout || !p.AutoInstall || h.Installed < int64(p.MinSamples) || h.Installed*100 < h.Attempts*int64(100-p.FailurePercent) {
		return ratio, ""
	}
	return nextRatio(ratio, age), ""
}

// Only a subsequent launch reporting the matching APK build and version
// counts as adoption. Neither a completed transfer nor silence is an install.
func (h releaseHealth) apkDecision(p remote.PromptPolicy, ratio int, age int64) (int, string) {
	if !p.AutoPause || ratio == 0 || p.MinSamples < 10 || h.Downloads < int64(p.MinSamples) {
		return ratio, ""
	}
	if h.DownloadFailed*100 >= h.Downloads*15 {
		return 0, "下载失败率达到 15%"
	}
	if !p.AutoRollout || h.Installed < int64(p.MinSamples) || h.Installed*100 < h.Downloads*95 {
		return ratio, ""
	}
	return nextRatio(ratio, age), ""
}

func nextRatio(ratio int, age int64) int {
	for _, step := range []struct {
		bps   int
		hours int64
	}{{500, 2}, {2000, 2}, {5000, 4}, {10000, 12}} {
		if ratio < step.bps {
			if age >= step.hours*3600 {
				return step.bps
			}
			break
		}
	}
	return ratio
}
func readReleaseHealth(ctx context.Context, tx rowsReader, r remote.Release, from int64) (h releaseHealth, err error) {
	if r.Platform == "android" {
		err = tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE download_failed),
 count(*) FILTER (WHERE verified AND upgraded)
 FROM desktop_update_devices JOIN release_funnel USING(deployment,platform,build,device)
 WHERE deployment=$1 AND platform=$2 AND build=$3 AND started>=$4`, remote.PanelDeployment, r.Platform, r.Build, from).Scan(&h.Downloads, &h.DownloadFailed, &h.Installed)
		return
	}
	err = tx.QueryRow(ctx, `SELECT count(*) FILTER(WHERE started>=$4),count(*) FILTER(WHERE started>=$4 AND download_failed),
 count(*) FILTER(WHERE attempted>=$4),count(*) FILTER(WHERE attempted>=$4 AND installed),
 count(*) FILTER(WHERE attempted>=$4 AND install_failed),count(*) FILTER(WHERE attempted>=$4 AND reverted),
 count(*) FILTER(WHERE reconnecting>=$4),count(*) FILTER(WHERE reconnecting>=$4 AND restore_failed)
 FROM desktop_update_devices WHERE deployment=$1 AND platform=$2 AND build=$3`, remote.PanelDeployment, r.Platform, r.Build, from).
		Scan(&h.Downloads, &h.DownloadFailed, &h.Attempts, &h.Installed, &h.Failed, &h.Reverted, &h.Resumes, &h.ResumeFailed)
	return
}
func releaseAlert(ctx context.Context, tx pgx.Tx, r remote.Release, ref, reason string, now int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO notification_events(kind,ref,target,fields,created,due) VALUES ('desktop.alert',$1,'',$2,$3,$3) ON CONFLICT DO NOTHING`, ref, map[string]string{"platform": r.Platform, "version": r.Version, "reason": reason, "resource": fmt.Sprintf("%s/%d", r.Platform, r.Build)}, now)
	return err
}
func writeRelease(ctx context.Context, tx pgx.Tx, c *remote.Catalog, r remote.Release, action, actor string, now int64) error {
	i := slices.IndexFunc(c.Releases, func(v remote.Release) bool { return v.Platform == r.Platform })
	if i >= 0 {
		c.Releases[i] = r
	} else {
		c.Releases = append(c.Releases, r)
	}
	if !c.Owns(r.Platform) {
		c.Managed = append(c.Managed, r.Platform)
	}
	c.Revision++
	if e := c.Validate(); e != nil {
		return e
	}
	if _, e := tx.Exec(ctx, `INSERT INTO client_release_history(revision,catalog,platform,action,actor,published,build,version,stamp) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, c.Revision, c, r.Platform, action, actor, now, r.Build, r.Version, fileStamp(r)); e != nil {
		return e
	}
	return recordReleaseTargets(ctx, tx, remote.Document{Deployment: remote.PanelDeployment, Expires: 253402300799, Releases: c.Releases})
}

// Remeasure only at a release boundary, never on every scheduler tick. Copy
// mutable fields so the catalog isn't changed by measuring a different file.
func (s *Server) releaseMatches(ctx context.Context, r remote.Release) bool {
	if (remote.Catalog{Revision: 1, Managed: []string{r.Platform}, Releases: []remote.Release{r}}).Validate() != nil {
		return false
	}
	checked := r
	checked.Artifacts = slices.Clone(r.Artifacts)
	checked.Proofs = maps.Clone(r.Proofs)
	return s.measureRelease(ctx, &checked) == nil && fileStamp(r) == fileStamp(checked) && maps.Equal(r.Proofs, checked.Proofs)
}

func phaseDecision(ctx context.Context, db rowsReader, r remote.Release, now int64) (int64, int, string, error) {
	var since, revision int64
	var fresh bool
	if err := db.QueryRow(ctx, `SELECT revision,published,action IN ('advance','resume') FROM client_release_history WHERE platform=$1 ORDER BY revision DESC LIMIT 1`, r.Platform).Scan(&revision, &since, &fresh); err != nil {
		return 0, 0, "", err
	}
	start := since
	// An event from the last second of a previous phase cannot be used
	// to advance or stop a phase that started in the same second.
	if fresh {
		start++
	}
	h, err := readReleaseHealth(ctx, db, r, start)
	if err != nil {
		return 0, 0, "", err
	}
	var next int
	var reason string
	if r.Desktop != nil {
		next, reason = h.decision(*r.Desktop, r.Rollout, now-since)
	} else {
		next, reason = h.apkDecision(*r.Prompt, r.Rollout, now-since)
	}
	return revision, next, reason, nil
}

func (s *Server) reviewReleaseHealth(ctx context.Context, now int64) error {
	c, err := panelCatalog(ctx, s.DB)
	if err != nil {
		return err
	}
	for _, r := range c.Releases {
		monitored := r.Desktop != nil && r.Desktop.AutoPause || r.Platform == "android" && r.Prompt != nil && r.Prompt.AutoPause
		if r.Rollout == 0 || !monitored {
			continue
		}
		revision, proposed, _, e := phaseDecision(ctx, s.DB, r, now)
		if e != nil {
			return e
		}
		if proposed == r.Rollout || revision > c.Revision {
			continue
		}
		// A concurrent pause, withdrawal or change of keys must take precedence.
		// Never hold the publication lock during a network operation.
		verified := proposed == 0 || s.releaseMatches(ctx, r)
		if err := ctx.Err(); err != nil {
			return err
		}
		e = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(62381115)`); err != nil {
				return err
			}
			latest, err := panelCatalog(ctx, tx)
			if err != nil {
				return err
			}
			current, next, reason, err := phaseDecision(ctx, tx, r, now)
			if err != nil || current != revision || next == r.Rollout || proposed == 0 && next != 0 {
				return err
			}
			if next > 0 && !verified {
				next, reason = 0, "扩大灰度前安装包或签名复核失败"
			}
			action := "advance"
			r.Rollout = next
			if next == 0 {
				action = "stop"
				r.RequiredBelow = 0
				if _, err = tx.Exec(ctx, `DELETE FROM desktop_release_schedule WHERE platform=$1`, r.Platform); err != nil {
					return err
				}
				if err = releaseAlert(ctx, tx, r, fmt.Sprintf("stop/%d", latest.Revision+1), reason, now); err != nil {
					return err
				}
			}
			return writeRelease(ctx, tx, &latest, r, action, "system", now)
		})
		if e != nil {
			return e
		}
	}
	return nil
}

// The scheduled draft is kept outside the public catalog until the due date.
// Verify immutable files again without holding database locks, then recheck
// the lease, cancellation, publisher permission and platform revision.
func (s *Server) publishDueRelease(ctx context.Context, now int64) error {
	var id int64
	var r remote.Release
	var actor string
	lease := now + 240
	err := s.DB.QueryRow(ctx, `UPDATE desktop_release_schedule SET lease=$2 WHERE id=(SELECT id FROM desktop_release_schedule WHERE due<=$1 AND lease<=$1 AND problem='' ORDER BY due LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING id,release,actor`, now, lease).Scan(&id, &r, &actor)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	stamp := fileStamp(r)
	problem := ""
	if !s.releaseMatches(ctx, r) {
		if err := ctx.Err(); err != nil {
			return err
		}
		problem = "安装包或签名复核失败"
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(62381115)`); e != nil {
			return e
		}
		tag, e := tx.Exec(ctx, `UPDATE desktop_release_schedule SET lease=0 WHERE id=$1 AND lease=$2`, id, lease)
		if e != nil || tag.RowsAffected() == 0 {
			return e
		}
		if actor != "bootstrap" || s.BootstrapManagerOnly {
			var enabled bool
			if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM staff WHERE id=$1 AND enabled AND (role IN ('publisher','manager') OR 'publisher'=ANY(extra_roles)))`, actor).Scan(&enabled); e != nil {
				return e
			}
			if !enabled {
				problem = "发布人权限已失效"
			}
		}
		var stale bool
		if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM client_release_history WHERE platform=$1 AND (build>$2 OR (build=$2 AND stamp<>$3)))`, r.Platform, r.Build, stamp).Scan(&stale); e != nil {
			return e
		}
		if stale {
			problem = "构建号已变更"
		}
		if problem != "" {
			if _, e = tx.Exec(ctx, `UPDATE desktop_release_schedule SET problem=$2 WHERE id=$1`, id, problem); e != nil {
				return e
			}
			return releaseAlert(ctx, tx, r, fmt.Sprintf("schedule/%d", id), problem, now)
		}
		c, e := panelCatalog(ctx, tx)
		if e != nil {
			return e
		}
		if e = writeRelease(ctx, tx, &c, r, "scheduled", actor, now); e != nil {
			return e
		}
		_, e = tx.Exec(ctx, `DELETE FROM desktop_release_schedule WHERE id=$1`, id)
		return e
	})
}

func (s *Server) ReconcileReleases(ctx context.Context, now int64) error {
	if err := s.reviewReleaseHealth(ctx, now); err != nil {
		return err
	}
	return s.publishDueRelease(ctx, now)
}
func (s *Server) RunReleaseControl(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		if e := s.TrackJob(ctx, "版本发布检查", 60, func() error { return s.ReconcileReleases(ctx, time.Now().Unix()) }); e != nil && ctx.Err() == nil {
			log.Printf("release review failed (%T)", e)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
