package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"fmt"
	"net"
	"net/url"
	"time"
)

func outcome(name, stage string, ok bool) client.Result {
	r := client.Result{Service: name, Stage: stage, Status: "ok"}
	if !ok {
		r.Status = "unreachable"
	}
	return r
}
func subscription(a api.Account, now int64) client.Result {
	r := outcome("套餐状态", "plan", true)
	switch {
	case a.Plan == "" || a.Plan == "未开通":
		r.Detail = "未开通套餐"
	case a.Expires > 0 && a.Expires <= now:
		r.Detail = "套餐已过期"
	case a.Used >= a.Quota:
		r.Detail = "流量已用完"
	}
	if r.Detail != "" {
		r.Status = "warning"
	}
	return r
}
func (m *Engine) serviceStatus(ctx context.Context, body []byte) (any, error) {
	var in struct {
		Connected, Recovering bool
		Actual                string
		TunnelReply           *bool
	}
	_ = json.Unmarshal(body, &in)
	var rows []client.Result
	report := map[string]any{}
	add := func(row client.Result) { rows = append(rows, row); m.partialReport("toolStatus", row.Stage, 9, rows) }
	m.step("account", 0, 9)
	var a api.Account
	begin := time.Now()
	check, cancel := context.WithTimeout(ctx, 4*time.Second)
	err := m.c.Do(check, "GET", "/v1/account", nil, &a)
	cancel()
	if errors.Is(err, api.Error{Code: "unauthorized"}) {
		return nil, err
	}
	r := outcome("业务接口", "account", err == nil)
	r.Millis = max(1, time.Since(begin).Milliseconds())
	report["ms"] = r.Millis
	add(r)
	if err == nil {
		r = subscription(a, time.Now().Unix())
		report["planBlocked"] = r.Status != "ok"
	} else {
		r = client.Result{Service: "套餐状态", Stage: "plan", Status: "skipped"}
	}
	add(r)
	var devices []api.Device
	check, cancel = context.WithTimeout(ctx, 4*time.Second)
	e := m.c.Do(check, "GET", "/v1/devices", nil, &devices)
	cancel()
	if errors.Is(e, api.Error{Code: "unauthorized"}) {
		return nil, e
	}
	r = outcome("设备授权", "devices", e == nil)
	if e == nil {
		current := false
		for _, d := range devices {
			current = current || d.Current
		}
		r.Value = fmt.Sprint(len(devices))
		if err == nil && a.Devices > 0 {
			r.Value = fmt.Sprintf("%d / %d", len(devices), a.Devices)
		}
		if !current || a.Devices > 0 && len(devices) > a.Devices {
			r.Status = "warning"
			report["devicesBlocked"] = true
			r.Detail = "请检查设备授权"
		}
	}
	add(r)
	check, cancel = context.WithTimeout(ctx, 4*time.Second)
	n, ne := m.c.Network(check)
	cancel()
	if errors.Is(ne, api.Error{Code: "unauthorized"}) {
		return nil, ne
	}
	add(outcome("线路配置接口", "network", ne == nil))
	report["lines"] = len(n.Lines)
	report["services"] = len(n.Checks)
	r = outcome("当前线路授权", "selection", client.SelectionError(n, m.sess.PreferredLine, m.sess.PreferredGroup) == nil)
	if ne != nil {
		r.Status = "skipped"
	} else if r.Status != "ok" {
		r.Detail = "暂无可用线路"
		report["choose"] = true
	}
	add(r)
	r = outcome("VPN", "vpn", in.Connected || m.active != nil)
	if r.Status != "ok" {
		r.Status = "warning"
		r.Detail = "未连接"
	} else {
		r.Detail = "已连接"
	}
	add(r)
	u, _ := url.Parse(m.c.Base)
	r = outcome("本机 DNS 解析", "dns", false)
	if u != nil && u.Hostname() != "" {
		check, cancel = context.WithTimeout(ctx, 2500*time.Millisecond)
		begin = time.Now()
		ips, err := net.DefaultResolver.LookupNetIP(check, "ip", u.Hostname())
		cancel()
		if err == nil && len(ips) > 0 {
			r.Status = "ok"
			r.Millis = max(1, time.Since(begin).Milliseconds())
			report["dnsMS"] = r.Millis
			for _, ip := range ips {
				if ip.Unmap().Is4() {
					report["ipv4"] = true
				} else if ip.Is6() {
					report["ipv6"] = true
				}
			}
			if report["ipv4"] == true {
				r.Value = "IPv4"
			}
			if report["ipv6"] == true {
				r.Value += " IPv6"
			}
		}
	}
	add(r)
	gateway := client.Result{Service: "网关就绪检查", Stage: "gateway", Status: "skipped"}
	if m.options.TestTarget == "" {
		public := m.c
		public.Token = ""
		public.Key = nil
		check, cancel = context.WithTimeout(ctx, 3*time.Second)
		begin = time.Now()
		err := public.Do(check, "GET", "/v1/ready", nil, nil)
		cancel()
		gateway.Millis = max(1, time.Since(begin).Milliseconds())
		gateway.Status = "ok"
		if err != nil {
			gateway.Status = probeErr(err)
		}
	}
	add(gateway)
	tunnel := client.Result{Service: "FCP 隧道响应", Stage: "tunnel", Status: "skipped"}
	id := in.Actual
	if m.active != nil {
		id, tunnel.Value = m.active.LiveIdentity()
		tunnel.Status = "ok"
		if id == "" {
			tunnel.Status = "warning"
			tunnel.Detail = "隧道尚未就绪"
		}
	} else if in.Connected {
		tunnel.Status = "warning"
		tunnel.Detail = "隧道尚未就绪"
		if in.TunnelReply != nil && !*in.TunnelReply {
			tunnel.Status = "timeout"
			tunnel.Detail = "隧道未响应"
		} else if id != "" && !in.Recovering && in.TunnelReply != nil {
			tunnel.Status = "ok"
			tunnel.Detail = ""
			for _, line := range n.Lines {
				if line.ID == id {
					tunnel.Value = line.Name
				}
			}
		}
	}
	add(tunnel)
	report["items"] = rows
	if report["planBlocked"] != true && report["devicesBlocked"] != true && report["choose"] != true {
		if action := serviceRepair(rows); action != "" {
			report["repair"] = true
			report["repairAction"] = action
		}
	}
	return report, nil
}

func serviceRepair(rows []client.Result) string {
	action := ""
	for _, v := range rows {
		if v.Status == "ok" || v.Status == "skipped" {
			continue
		}
		switch v.Stage {
		case "vpn", "tunnel":
			action = "connect"
		default:
			return "refresh"
		}
	}
	return action
}
