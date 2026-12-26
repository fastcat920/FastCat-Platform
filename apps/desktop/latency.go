package main

import (
	"errors"
	"strconv"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

type latencyReport struct {
	Run     int
	Running bool
	Lines   map[string]client.Latency
	Network *api.Network
}

func retryText(running bool) string {
	return yn(running, tr("检测中"), tr("重新检测"))
}

func (a *app) delayLabel(id string) string {
	result, exists := a.latency.Lines[id]
	switch {
	case !exists:
		return yn(a.latency.Running, "…", tr("检测失败"))
	case result.Status == "ok" && result.Millis > 0:
		if a.status.Remote.Features.Latency == "icon" {
			return "⚡"
		}
		return strconv.FormatInt(result.Millis, 10) + " ms"
	case result.Status == "timeout":
		return tr("超时")
	default:
		return tr("无法连接")
	}
}

func (a *app) groupDelay(g api.Group) string {
	if len(g.Lines) == 0 {
		return ""
	}
	var best int64
	var fastest string
	pending, timeout := false, false
	for _, id := range g.Lines {
		result, ok := a.latency.Lines[id]
		if !ok {
			pending = true
			continue
		}
		if result.Status == "timeout" {
			timeout = true
		}
		if result.Status == "ok" && result.Millis > 0 && (best == 0 || result.Millis < best) {
			fastest, best = id, result.Millis
		}
	}
	if fastest != "" {
		return a.delayLabel(fastest)
	}
	if pending {
		return yn(a.latency.Running, "…", tr("检测失败"))
	}
	return yn(timeout, tr("超时"), tr("无法连接"))
}

func (a *app) cancelLatency() {
	if a.latency.Running && a.core != nil {
		_ = a.call("latencyCancel", map[string]int{"run": a.latency.Run}, nil)
	}
	a.latency = latencyReport{}
}

// Only a change of route list warrants replacing the native controls. Keep
// scroll position, focus and queued clicks while updating right-hand labels.
func (a *app) measureRoutes(action string) (page, error) {
	if len(a.overview.Network.Lines) == 0 {
		a.cancelLatency()
		return a.lines(), nil
	}
	var data latencyReport
	var err error
	if action == "@latency" {
		err = a.call("latencyState", map[string]int{"run": a.latency.Run}, &data)
	} else {
		err = a.call("latencyStart", map[string]any{"version": a.overview.Network.Version, "force": action == "latency"}, &data)
	}
	if err != nil {
		if !a.status.Logged {
			return a.open("login")
		}
		if a.core == nil || errors.Is(err, errVault) {
			return page{}, err
		}
	}
	a.latency = data
	if data.Network != nil {
		a.applyLines(*data.Network)
		a.latency.Network = nil
	}
	if action == "lines" || data.Network != nil {
		return a.lines(), nil
	}
	p := page{keep: true, measuring: data.Running, delays: map[string]string{}}
	for _, l := range a.overview.Network.Lines {
		p.delays["choose:"+l.ID] = a.delayLabel(l.ID)
	}
	for _, g := range client.RouteDirectory(a.overview.Network).Sections {
		if g.ID != "" && len(g.Lines) > 0 {
			p.delays["fold:"+g.ID] = a.groupDelay(g)
		}
	}
	return p, nil
}
