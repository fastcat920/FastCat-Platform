package main

import (
	"context"
	"errors"
	"fastcat.local/platform/internal/desktopupdate"
	"fastcat.local/platform/internal/staging"
	"fmt"
	"path/filepath"
	"time"
)

// One click covers only this foreground download, never a later release.
type acceptedInstall struct {
	epoch           uint64
	build, revision int64
	expires         time.Time
}

func (a *app) acceptInstall() {
	u := a.status.Remote.Update
	if u == nil || !desktopupdate.Supported(*u) || a.page != "update" {
		a.accepted = nil
		return
	}
	a.accepted = &acceptedInstall{a.installEpoch.Load(), u.Build, a.status.Remote.UpdateRevision, time.Now().Add(20 * time.Minute)}
}
func (a *app) acceptsInstall() bool {
	p := a.accepted
	u := a.status.Remote.Update
	if p == nil || a.page != "update" || u == nil || !desktopupdate.Supported(*u) || p.epoch != a.installEpoch.Load() || p.build != u.Build || p.revision != a.status.Remote.UpdateRevision || !time.Now().Before(p.expires) {
		a.accepted = nil
		return false
	}
	return true
}
func (a *app) transferAction(op string, info *staging.Progress) error {
	r := a.status.Remote
	if r.Update == nil {
		return errors.New("update_changed")
	}
	return a.call(op, map[string]int64{"revision": r.UpdateRevision, "build": r.Update.Build}, info)
}
func (a *app) refreshTransfer() (page, error) {
	var p staging.Progress
	if e := a.transferAction("updateState", &p); e != nil {
		a.tracking = false
		a.accepted = nil
		return a.updatePage(), e
	}
	if a.acceptsInstall() && p.State == "ready" {
		return a.installUpdate(false)
	}
	if p.State != "downloading" {
		a.accepted = nil
	}
	if p.State == "downloading" && p.Total > 0 && p.Received*100/p.Total == a.progressPercent {
		return page{keep: true}, nil
	}
	return a.updatePage(), nil
}
func (a *app) drawProgress(p *page, v staging.Progress) {
	a.tracking = v.State == "downloading" && v.Total > 0
	p.tracking = a.tracking
	switch {
	case a.tracking:
		a.progressPercent = v.Received * 100 / v.Total
		p.note(fmt.Sprintf(tr("正在下载 %d%%"), a.progressPercent))
		p.button(tr("取消下载"), "cancel-file")
	case v.State == "ready":
		if u := a.status.Remote.Update; u != nil && desktopupdate.Supported(*u) && desktopupdate.Available(*u) {
			p.note(tr("已验证安装包"))
			if desktopupdate.SystemPackage(*u) {
				p.note(tr("此安装方式需要使用系统安装程序。"))
			}
			if a.status.Connected {
				p.note(tr("安装时将短暂断开连接。"))
			}
			p.primary(tr("安装并重启"), "install-file")
			p.button(tr("打开安装包所在文件夹"), "show-file")
		} else {
			p.note(tr("安装包已校验。打开文件夹后，请按系统提示安装。"))
			p.primary(tr("打开安装包所在文件夹"), "show-file")
		}
	default:
		if v.State == "failed" {
			reason := tr("下载失败，请检查网络后重试。")
			switch v.Reason {
			case "digest", "size":
				reason = tr("文件校验失败，请重新下载。")
			case "certificate":
				reason = tr("下载服务的证书无效。")
			case "storage":
				reason = tr("无法保存安装包，请检查可用空间。")
			case "http":
				reason = fmt.Sprintf(tr("下载失败 · HTTP %d"), v.Status)
			}
			p.note(reason)
		}
		if u := a.status.Remote.Update; u != nil && desktopupdate.Supported(*u) && desktopupdate.Available(*u) {
			if a.status.Connected {
				p.note(tr("安装时将短暂断开连接。"))
			}
			if desktopupdate.SystemPackage(*u) {
				p.note(tr("此安装方式需要使用系统安装程序。"))
			}
			p.primary(tr("下载并安装，重启应用"), "download-install")
			p.button(tr("仅下载"), "download")
		} else {
			p.primary(tr("下载更新"), "download")
		}
	}
}

func (a *app) recordInstallFailure(err error) {
	if !errors.Is(err, desktopupdate.ErrInvalid) && !errors.Is(err, desktopupdate.ErrLaunch) {
		return
	}
	if u := a.status.Remote.Update; u != nil && a.status.Logged {
		_ = a.call("updateFailed", map[string]int64{"revision": a.status.Remote.UpdateRevision, "build": u.Build}, nil)
	}
}

func (a *app) installUpdate(silent bool) (page, error) {
	hold := page{keep: true}
	epoch := a.installEpoch.Load()
	if a.accepted != nil {
		epoch = a.accepted.epoch
		a.accepted = nil
	}
	u := a.status.Remote.Update
	if u == nil || !desktopupdate.Supported(*u) || a.handoff != nil {
		return hold, desktopupdate.ErrPlatform
	}
	var transfer staging.Progress
	if e := a.transferAction("updateReady", &transfer); e != nil {
		return hold, e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	job, e := desktopupdate.Prepare(ctx, a.target, *u, filepath.Join(a.dir, "updates"))
	if e != nil {
		a.recordInstallFailure(e)
		return hold, e
	}
	h, e := job.Arm()
	if e != nil {
		job.Cancel()
		a.recordInstallFailure(e)
		return hold, e
	}
	// Check for a late withdrawal after hashing, copying and helper startup.
	if e = a.call("updateArm", map[string]any{"revision": a.status.Remote.UpdateRevision, "build": u.Build, "transaction": job.ID, "restore": !a.updatePrefs.NoRestore, "silent": silent}, nil); e != nil {
		h.Abort()
		job.Cancel()
		return hold, e
	}

	if epoch != a.installEpoch.Load() {
		h.Abort()
		job.Cancel()
		_ = a.call("updateDiscard", nil, nil)
		return a.updatePage(), nil
	}
	a.handoff = h
	return page{installing: true, notice: tr("正在安装更新…")}, nil
}
