package main

import "time"

func (a *app) beginResume() error {
	if a.receipt == nil || !a.status.Logged {
		return nil
	}
	var r struct{ Pending bool }
	if err := a.call("updateResume", map[string]any{"transaction": a.receipt.ID, "rollback": a.receipt.Rollback}, &r); err != nil {
		return err
	}
	if r.Pending {
		a.restoreAt = time.Now()
	}
	return nil
}
func (a *app) resumeConnection() (page, error) {
	keep := page{keep: true}
	if a.restoreAt.IsZero() || time.Now().Before(a.restoreAt) {
		return keep, nil
	}
	a.restoreAt = time.Time{}
	if !a.status.Logged || a.status.Connected {
		return keep, nil
	}
	var r struct {
		State  state
		Retry  int
		Mode   string
		System bool
	}
	err := a.call("updateReconnect", nil, &r)
	if err != nil {
		if !a.status.Logged {
			return a.open("login")
		}
		if a.page == "home" {
			if a.group != "" {
				return a.connectionFailure(err)
			}
			p, _ := a.home()
			p.err = true
			p.notice = tr("未能恢复连接") + " · " + message(err)
			return p, nil
		}
		return keep, err
	}
	if r.Retry > 0 {
		a.restoreAt = time.Now().Add(time.Duration(r.Retry) * time.Second)
		keep.notice = tr("正在恢复连接")
		return keep, nil
	}
	a.status = r.State
	a.selected, a.group = r.State.PreferredLine, r.State.PreferredGroup
	a.fullTunnel = r.Mode == "tun"
	a.adapter, a.system = a.fullTunnel || r.Mode == "adapter", r.System
	if a.page == "home" {
		p, e := a.home()
		p.notice = tr("已恢复连接")
		return p, e
	}
	keep.notice = tr("已恢复连接")
	return keep, nil
}
