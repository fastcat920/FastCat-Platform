package terminal

import (
	"context"
	"crypto/tls"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/packet"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/sdk/client"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

type networkInput struct {
	Full, Speed, Connected, IncludeDownload bool
	Domain, Actual, Interface               string
}
type webTarget struct {
	label, stage, address string
	expected              int
}

var localSites = []webTarget{
	{"IPv4", "ipv4", "https://ipv4.icanhazip.com/", 200}, {"IPv6", "ipv6", "https://ipv6.icanhazip.com/", 200},
	{"HTTP · Xiaomi", "http-xiaomi", "http://connect.rom.miui.com/generate_204", 204},
	{"HTTP · vivo", "http-vivo", "http://wifi.vivo.com.cn/generate_204", 204},
	{"HTTP · Huawei", "http-huawei", "http://connectivitycheck.platform.hicloud.com/generate_204", 204},
	{"HTTPS · Xiaomi", "https-xiaomi", "https://connect.rom.miui.com/generate_204", 204},
	{"HTTPS · vivo", "https-vivo", "https://wifi.vivo.com.cn/generate_204", 204},
	{"HTTPS · Huawei", "https-huawei", "https://connectivitycheck.platform.hicloud.com/generate_204", 204},
	{"HTTPS · Baidu", "https-baidu", "https://www.baidu.com/", 200},
}
var vpnSites = []webTarget{
	{"VPN · Gstatic", "vpn-gstatic", "https://www.gstatic.com/generate_204", 204},
	{"VPN · Google", "vpn-google", "https://www.google.com/generate_204", 204},
	{"VPN · YouTube", "vpn-youtube", "https://www.youtube.com/generate_204", 204},
}

func (m *Engine) checkLink(actual string) (*client.Connection, func()) {
	if m.active != nil {
		return m.active, func() {}
	}
	roots, _ := m.roots(api.Network{})
	line, group := m.sess.PreferredLine, m.sess.PreferredGroup
	if actual != "" {
		line, group = actual, ""
	}
	link := &client.Connection{API: m.c, Line: line, Group: group, FallbackRoots: roots, Timeout: 4 * time.Second}
	if m.feed != nil {
		link.ApplyEndpoint(m.c.Base, time.Unix(m.feed.Last.Expires, 0))
	}
	return link, link.Close
}
func probeErr(e error) string {
	var cert *tls.CertificateVerificationError
	var ne net.Error
	var dns *net.DNSError
	var fault api.Error
	switch {
	case errors.As(e, &cert):
		return "certificate"
	case errors.As(e, &dns):
		return "dns"
	case errors.As(e, &fault):
		return "authorization"
	case errors.Is(e, context.DeadlineExceeded) || errors.As(e, &ne) && ne.Timeout():
		return "timeout"
	}
	return "unreachable"
}

// Only fixed destinations are accepted by this path. Never send credentials or follow redirects.
// Keep only the country code. Never retain or return a trace body or IP.
func traceRegion(body string) string {
	for _, row := range strings.Split(body, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(row), "loc="); ok && regionCode.MatchString(v) {
			return v
		}
	}
	return ""
}

const serviceDownloadURL = "https://speed.cloudflare.com/__down?bytes=100000000"
const serviceDownloadLimit int64 = 100_000_000

func webProbe(ctx context.Context, link *client.Connection, t webTarget, update ...func(int64)) client.Result {
	r := outcome(t.label, t.stage, false)
	limit := 4 * time.Second
	if t.stage == "download" {
		limit = 8 * time.Second
		if t.address == serviceDownloadURL {
			limit = 10 * time.Second
		}
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var body io.Reader
	method := "GET"
	if t.stage == "region" && t.address == daznStartup {
		method = "POST"
		body = strings.NewReader(`{"Version":"2","LandingPageKey":"generic","Languages":"zh-CN","Platform":"web","Manufacturer":"","PromoCode":"","PlatformAttributes":{}}`)
	}
	req, e := http.NewRequestWithContext(ctx, method, t.address, body)
	if e != nil {
		return r
	}
	if method == "POST" {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://www.dazn.com")
		req.Header.Set("Referer", "https://www.dazn.com/")
	}
	tr := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 32768, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	if t.stage == "ipv4" || t.stage == "ipv6" {
		tr.DialContext = func(c context.Context, _ string, addr string) (net.Conn, error) {
			var dialer net.Dialer
			network := "tcp4"
			if t.stage == "ipv6" {
				network = "tcp6"
			}
			return dialer.DialContext(c, network, addr)
		}
	}
	start := time.Now()
	var traceLine string
	if link != nil {
		if req.URL.Scheme != "https" || req.URL.Port() != "" || req.URL.Hostname() == "" {
			return r
		}
		target := req.URL.Hostname() + ":443"
		stream, err := link.OpenProbe(ctx, "tcp", target)
		if err != nil {
			r.Status = probeErr(err)
			r.Millis = max(1, time.Since(start).Milliseconds())
			return r
		}
		defer stream.CancelRead(0)
		defer stream.CancelWrite(0)
		traceLine = stream.Line()
		tr.DialContext = func(_ context.Context, network, addr string) (net.Conn, error) {
			if network != "tcp" || addr != target {
				return nil, invalid
			}
			return tunnel{packet.Stream{TrackedStream: stream}}, nil
		}
	}
	defer tr.CloseIdleConnections()
	res, e := tr.RoundTrip(req)
	r.Millis = max(1, time.Since(start).Milliseconds())
	if e != nil {
		r.Status = probeErr(e)
		return r
	}
	defer res.Body.Close()
	r.HTTP = res.StatusCode
	if res.StatusCode != t.expected {
		r.Status = "http"
		return r
	}
	if t.stage == "region" {
		body, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		if err != nil {
			return r
		}
		r.Line = traceLine
		r.Region = regionalSignal(t, string(body))
		if len(regionalTargets(t.label)) == 0 {
			r.Region = traceRegion(string(body))
		}
	}
	if t.stage == "download" {
		if t.address == serviceDownloadURL {
			return measureDownload(ctx, start, res.Body, r)
		}
		const size = 4 << 20
		var n int64
		buf := make([]byte, 32<<10)
		last := start
		reader := io.LimitReader(res.Body, size)
		for n < size {
			read, err := reader.Read(buf)
			n += int64(read)
			if len(update) > 0 && time.Since(last) >= 200*time.Millisecond {
				update[0](n)
				last = time.Now()
			}
			if err != nil {
				if n < size || err != io.EOF {
					r.Millis = max(1, time.Since(start).Milliseconds())
					r.Status = probeErr(err)
					r.Detail = "测速未完成"
					r.Value = fmt.Sprintf("%.2f / 4 MiB", float64(n)/(1<<20))
					return r
				}
				break
			}
		}
		r.Millis = max(1, time.Since(start).Milliseconds())
		r.Detail = "已下载 4 MiB"
		if r.Millis < 500 {
			r.Detail = "已下载 4 MiB，采样时间较短"
		}
		r.Value = fmt.Sprintf("%.2f Mbps", float64(n)*8/float64(r.Millis)/1000)
	}
	r.Status = "ok"
	return r
}

// A bounded sample is only taken after a user runs the full network
// diagnostic. A deadline with useful bytes is a measurement, not a timeout.
// The older standalone speed check keeps its separate 4 MiB budget.
func measureDownload(ctx context.Context, start time.Time, body io.Reader, row client.Result) client.Result {
	n, err := io.Copy(io.Discard, io.LimitReader(body, serviceDownloadLimit))
	elapsed := time.Since(start)
	row.Millis = max(1, elapsed.Milliseconds())
	if n == 0 || ctx.Err() == context.Canceled || (err != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded)) {
		row.Status = "unreachable"
		if err != nil {
			row.Status = probeErr(err)
		}
		row.Detail = "测速未完成"
		return row
	}
	row.Status = "ok"
	row.Value = fmt.Sprintf("%.2f Mbps", float64(n)*8/float64(max(1, elapsed.Microseconds())))
	row.Detail = fmt.Sprintf("%.2f s · %.2f MB", elapsed.Seconds(), float64(n)/1e6)
	return row
}
func checkDomain(raw string) string {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "www.google.com"
	}
	name = destination(name)
	if net.ParseIP(name) != nil || strings.Contains(name, "/") || !strings.Contains(name, ".") {
		return ""
	}
	return name
}

// Multiple entrances can race. Retain one successful sample per stage, never
// replace it with a cancelled loser or infer timings for an existing tunnel.
type dialSamples struct {
	mu   sync.Mutex
	rows map[string]client.Result
}

func (samples *dialSamples) observe(stage string, d time.Duration, err error) {
	samples.mu.Lock()
	defer samples.mu.Unlock()
	if errors.Is(err, context.Canceled) || samples.rows[stage].Status == "ok" {
		return
	}
	row := client.Result{Stage: stage, Status: "ok", Millis: max(1, d.Milliseconds())}
	if err != nil {
		row.Status = probeErr(err)
	}
	samples.rows[stage] = row
}
func (samples *dialSamples) results(connected bool) []client.Result {
	samples.mu.Lock()
	defer samples.mu.Unlock()
	var rows []client.Result
	for _, v := range [][2]string{{"entryDNS", "入口域名解析"}, {"transport", "入口 UDP / QUIC（含解析）"}, {"deviceProof", "FCP 设备认证"}} {
		row, ok := samples.rows[v[0]]
		if !ok || connected && row.Status != "ok" {
			row = client.Result{Stage: v[0], Status: "skipped", Detail: "无独立采样"}
		}
		row.Service = v[1]
		rows = append(rows, row)
	}
	return rows
}

func (m *Engine) networkReport(ctx context.Context, in networkInput) (any, error) {
	host := checkDomain(in.Domain)
	if host == "" {
		return nil, invalid
	}
	link, closeLink := m.checkLink(in.Actual)
	defer closeLink()
	if in.Speed {
		m.step("download", 0, 4096)
		row := webProbe(ctx, link, webTarget{"下载速度", "download", "https://speed.cloudflare.com/__down?bytes=4194304", 200}, func(n int64) { m.step("download", int(n/1024), 4096) })
		return map[string]any{"items": []client.Result{row}}, nil
	}
	rows := []client.Result{}
	total := len(localSites) + len(vpnSites) + 9
	includeDownload := in.IncludeDownload && (in.Connected || m.active != nil) && m.options.TestTarget == ""
	if includeDownload {
		total++
	}
	if m.options.TestTarget != "" {
		total -= len(localSites)
	}
	add := func(r client.Result) {
		rows = append(rows, r)
		m.partialReport("lineCheck", r.Stage, total, rows)
	}
	kind := outcome("本机网络", "interface", true)
	switch in.Interface {
	case "Wi-Fi", "Ethernet", "Mobile":
		kind.Value = in.Interface
	default:
		kind.Status = "skipped"
	}
	add(kind)
	v := outcome("VPN", "vpn", in.Connected || m.active != nil)
	if v.Status != "ok" {
		v.Status = "warning"
		v.Detail = "未连接"
	}
	add(v)
	start := time.Now()
	lookup, stop := context.WithTimeout(ctx, 3*time.Second)
	ips, err := net.DefaultResolver.LookupNetIP(lookup, "ip", host)
	stop()
	dns := outcome("域名解析", "dns", err == nil && len(ips) > 0)
	dns.Millis = max(1, time.Since(start).Milliseconds())
	a, b := 0, 0
	for _, ip := range ips {
		if ip.Unmap().Is4() {
			a++
		} else {
			b++
		}
	}
	dns.Value = fmt.Sprintf("A × %d · AAAA × %d", a, b)
	add(dns)
	var localOK, vpnOK, partial bool
	run := func(targets []webTarget, l *client.Connection) bool {
		ok := false
		results := make(chan client.Result, len(targets))
		for _, t := range targets {
			go func() { results <- webProbe(ctx, l, t) }()
		}
		ordered := map[string]client.Result{}
		for range targets {
			row := <-results
			ordered[row.Stage] = row
			snapshot := append([]client.Result(nil), rows...)
			for _, target := range targets {
				if r, ok := ordered[target.stage]; ok {
					snapshot = append(snapshot, r)
				}
			}
			m.partialReport("lineCheck", row.Stage, total, snapshot)
		}
		for _, t := range targets {
			r := ordered[t.stage]
			rows = append(rows, r)
			ok = ok || r.Status == "ok"
			if r.Status != "ok" {
				partial = true
			}
		}
		return ok
	}
	if m.options.TestTarget == "" {
		localOK = run(localSites, nil)
	}
	child, cancel := context.WithTimeout(ctx, 6*time.Second)
	nw, err := m.c.Network(child)
	cancel()
	if errors.Is(err, api.Error{Code: "unauthorized"}) {
		return nil, err
	}
	sel := outcome("当前线路授权", "selection", err == nil && client.SelectionError(nw, m.sess.PreferredLine, m.sess.PreferredGroup) == nil)
	if in.Actual != "" && err == nil {
		sel = outcome("当前线路授权", "selection", client.SelectionError(nw, in.Actual, "") == nil)
	}
	if err != nil {
		sel.Status = probeErr(err)
		sel.Detail = "无法获取线路配置"
	}
	add(sel)
	samples := dialSamples{rows: make(map[string]client.Result)}
	handshake := client.Result{Service: "FCP 授权握手", Stage: "quic", Status: "skipped"}
	if sel.Status == "ok" {
		start = time.Now()
		child, cancel = context.WithTimeout(ctx, 8*time.Second)
		line, e := link.Connect(protocol.ObserveDial(child, samples.observe))
		cancel()
		handshake.Millis = max(1, time.Since(start).Milliseconds())
		if e != nil {
			handshake.Status = probeErr(e)
		} else {
			handshake.Status = "ok"
			handshake.Value = line.Name
		}
	}
	for _, row := range samples.results(handshake.Status == "ok") {
		add(row)
	}
	samples.mu.Lock()
	reused := len(samples.rows) == 0
	samples.mu.Unlock()
	if handshake.Status == "ok" && reused {
		handshake.Service = "FCP 已有连接"
		handshake.Millis = 0
	}
	add(handshake)
	if handshake.Status == "ok" && m.options.TestTarget == "" {
		vpnOK = run(vpnSites, link)
	} else {
		for _, t := range vpnSites {
			add(client.Result{Service: t.label, Stage: t.stage, Status: "skipped"})
		}
	}
	if includeDownload {
		row := client.Result{Service: "下载测速", Stage: "download", Status: "skipped"}
		if handshake.Status == "ok" && ctx.Err() == nil {
			row = webProbe(ctx, link, webTarget{"下载测速", "download", serviceDownloadURL, 200})
		}
		add(row)
	}
	r := outcome("诊断结论", "conclusion", false)
	switch {
	case err != nil:
		r.Detail = "无法获取线路配置"
	case sel.Status != "ok":
		r.Detail = "请检查套餐和线路授权"
	case vpnOK && partial && dns.Status == "ok" && localOK && v.Status == "ok":
		r.Status = "warning"
		r.Detail = "部分目标不可达，请查看失败项"
	case vpnOK && dns.Status == "ok" && localOK && v.Status == "ok":
		r.Status = "ok"
		r.Detail = "本机与节点均可访问"
	case vpnOK:
		r.Status = "warning"
		r.Detail = "节点可达，请检查本机网络或 VPN 状态"
	case dns.Status != "ok":
		r.Detail = "域名解析失败，请检查 DNS"
	case !localOK:
		r.Detail = "本机访问异常，请检查网络"
	case handshake.Status != "ok":
		r.Detail = "节点握手失败，请检查入口或更换线路"
	default:
		r.Detail = "节点已连接，出口访问异常"
	}
	add(r)
	rows = append([]client.Result{r}, rows[:len(rows)-1]...)
	return map[string]any{"items": rows}, ctx.Err()
}
