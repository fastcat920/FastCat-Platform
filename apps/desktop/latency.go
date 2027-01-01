package main

import (
	"errors"
	"strconv"
	"strings"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

type latencyReport struct {
	Run     int
	Running bool
	Lines   map[string]client.Latency
	Network *api.Network
	scoped  bool
}

// The latency service may return icons in place of numbers.
func delayTone(text string) string {
	if text == "…" || text == "" {
		return ""
	}
	if text == "⚡" {
		return "good"
	}
	if ms, err := strconv.Atoi(strings.TrimSuffix(text, " ms")); err == nil && ms > 0 {
		if ms >= 500 {
			return "slow"
		}
		return "good"
	}
	return "failed"
}

func retryText(running bool) string {
	return yn(running, tr("检测中"), tr("重新检测"))
}

func (a *app) delayLabel(id string) string {
	return a.latencyText(a.latency, id)
}
func (a *app) latencyText(report latencyReport, id string) string {
	result, exists := report.Lines[id]
	switch {
	case !exists:
		return yn(report.Running, "…", tr("检测失败"))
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
	return a.groupLatency(a.latency, g)
}
func (a *app) groupLatency(report latencyReport, g api.Group) string {
	if len(g.Lines) == 0 {
		return ""
	}
	var best int64
	var fastest string
	pending, timeout := false, false
	for _, id := range g.Lines {
		result, ok := report.Lines[id]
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
		return a.latencyText(report, fastest)
	}
	if pending {
		return yn(report.Running, "…", tr("检测失败"))
	}
	return yn(timeout, tr("超时"), tr("无法连接"))
}

func (a *app) cancelLatency() {
	if a.latency.Running && a.core != nil {
		_ = a.call("latencyCancel", map[string]int{"run": a.latency.Run}, nil)
	}
	a.latency = latencyReport{}
}

// Mirror Apple's automatic row. Actual or explicitly selected nodes have
// their own sample. Otherwise use the best eligible automatic candidate.
func (a *app) automaticTargets(d client.Directory) []string {
	current := a.selected
	if a.status.Connected && !a.status.Recovering {
		current = a.status.Line
	}
	excluded := make(map[string]bool)
	for _, g := range d.Sections {
		if g.ManualOnly {
			for _, id := range g.Primary {
				excluded[id] = true
			}
		}
	}
	var ids []string
	for _, line := range a.overview.Network.Lines {
		if current != "" && line.ID == current {
			return []string{line.ID}
		}
		if !excluded[line.ID] {
			ids = append(ids, line.ID)
		}
	}
	return ids
}

func (a *app) autoDelay(d client.Directory) string {
	return a.groupDelay(api.Group{Lines: a.automaticTargets(d)})
}

// Resolve the secondary button against the currently authorized directory.
func (a *app) delayTargets(row string) []string {
	if row == "choose:" {
		d := client.RouteDirectory(a.overview.Network)
		if d.ManualOnly {
			return nil
		}
		return a.automaticTargets(d)
	}
	kind, id, ok := strings.Cut(row, ":")
	if !ok || id == "" {
		return nil
	}
	n := a.overview.Network
	switch kind {
	case "choose":
		for _, line := range n.Lines {
			if line.ID == id {
				return []string{id}
			}
		}
	case "group":
		for _, group := range client.RouteDirectory(n).Sections {
			if group.ID == id {
				return group.Lines
			}
		}
	}
	return nil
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
	var targets []string
	if action == "@latency" {
		err = a.call("latencyState", map[string]int{"run": a.latency.Run}, &data)
	} else {
		args := map[string]any{"version": a.overview.Network.Version, "force": action != "lines"}
		if row, scoped := strings.CutPrefix(action, "latency:"); scoped {
			targets = a.delayTargets(row)
			if len(targets) == 0 {
				return page{keep: true}, nil
			}
			args["targets"] = targets
		}
		err = a.call("latencyStart", args, &data)
	}
	if err != nil {
		if !a.status.Logged {
			return a.open("login")
		}
		if a.core == nil || errors.Is(err, errVault) {
			return page{}, err
		}
	}
	// Partial progress snapshots contain only the tested IDs. Preserve the
	// other labels across polls, but never carry them into a new directory.
	if data.Network == nil && (len(targets) > 0 || (action == "@latency" && a.latency.scoped)) {
		old := a.latency.Lines
		if old == nil {
			old = make(map[string]client.Latency)
		}
		for _, id := range targets {
			delete(old, id)
		}
		for id, sample := range data.Lines {
			old[id] = sample
		}
		data.Lines, data.scoped = old, data.Running
	}
	a.latency = data
	if data.Network != nil {
		a.applyLines(*data.Network)
		a.latency.Network = nil
	}
	a.homeSamples = homeLatency{a.overview.Network.Version, data.Lines}
	if action == "lines" || data.Network != nil {
		return a.lines(), nil
	}
	p := page{keep: true, measuring: data.Running, delays: map[string]string{}}
	for _, l := range a.overview.Network.Lines {
		p.delays["choose:"+l.ID] = a.delayLabel(l.ID)
	}
	d := client.RouteDirectory(a.overview.Network)
	if !d.ManualOnly {
		p.delays["choose:"] = a.autoDelay(d)
	}
	for _, g := range d.Sections {
		if g.ID != "" && len(g.Lines) > 0 {
			p.delays["group:"+g.ID] = a.groupDelay(g)
		}
	}
	return p, nil
}
