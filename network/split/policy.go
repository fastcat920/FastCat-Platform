// Package split decides only between local and authenticated transport.
// cn.txt: https://github.com/gaoyifan/china-operator-ip/tree/ip-lists
// (china.txt + china6.txt, collapsed per address family; see LICENSE.china).
package split

import (
	_ "embed"
	"net/netip"
	"sort"
	"strings"
	"sync"
)

//go:embed cn.txt
var china string

var prefixes = sync.OnceValue(func() []netip.Prefix {
	var list []netip.Prefix
	for _, line := range strings.Fields(china) {
		list = append(list, netip.MustParsePrefix(line))
	}
	return list
})

func domestic(ip netip.Addr) bool {
	p := prefixes()
	i := sort.Search(len(p), func(i int) bool { return p[i].Addr().Compare(ip) > 0 })
	return i > 0 && p[i-1].Contains(ip)
}

// A conservative offline domain set. Never send an unknown name to
// the local resolver just to discover which country its address is in.
var baseDomains = sync.OnceValue(func() map[string]bool {
	m := map[string]bool{}
	for _, name := range strings.Fields(`cn baidu.com bdstatic.com bcebos.com qq.com qpic.cn qlogo.cn weixin.com wechat.com tenpay.com tencent.com
 alipay.com alipayobjects.com taobao.com tmall.com alicdn.com aliyun.com aliyuncs.com jd.com 360buyimg.com
 bilibili.com bilivideo.com hdslb.com douyin.com douyincdn.com byteimg.com toutiao.com kuaishou.com
 163.com 126.com netease.com music.163.com weibo.com zhihu.com zhimg.com xiaohongshu.com xhscdn.com
 meituan.com dianping.com ctrip.com amap.com autohome.com.cn mi.com xiaomi.com huawei.com iqiyi.com youku.com sohu.com`) {
		m[name] = true
	}
	for _, name := range strings.Fields("google.cn google.com youtube.com googlevideo.com telegram.org t.me netflix.com nflxvideo.net chatgpt.com openai.com") {
		m[name] = false
	}
	return m
})

func suffix(m map[string]bool, h string) (bool, bool) {
	for {
		if v, ok := m[h]; ok {
			return v, true
		}
		_, s, ok := strings.Cut(h, ".")
		if !ok {
			return false, false
		}
		h = s
	}
}

type Rule struct {
	Host   string `json:"host"`
	Direct bool   `json:"direct"`
}
type Config struct {
	SkipLAN     bool   `json:"skipLan"`
	SkipDomains bool   `json:"skipDomains"`
	SkipIPs     bool   `json:"skipIps"`
	Rules       []Rule `json:"rules,omitempty"`
}
type condition struct {
	prefix netip.Prefix
	domain string
	direct bool
}
type Policy struct {
	library *Library
	cfg     Config
	rules   []condition
	mu      sync.RWMutex
	fifo    []string
	next    int
	cache   map[string]bool
}

func New(cfg Config) *Policy {
	return NewWithLibrary(cfg, nil)
}
func NewWithLibrary(cfg Config, lib *Library) *Policy {
	p := &Policy{library: lib, cfg: cfg, cache: make(map[string]bool)}
	for _, r := range cfg.Rules {
		c := condition{direct: r.Direct}
		if ip, e := netip.ParseAddr(r.Host); e == nil {
			ip = ip.Unmap()
			c.prefix = netip.PrefixFrom(ip, ip.BitLen())
		} else if n, e := netip.ParsePrefix(r.Host); e == nil {
			c.prefix = n
		} else {
			c.domain = r.Host
		}
		p.rules = append(p.rules, c)
	}
	return p
}
func (p *Policy) Direct(host string) bool {
	if p == nil || len(host) > 253 || host == "" {
		return false
	}
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	p.mu.RLock()
	v, ok := p.cache[h]
	p.mu.RUnlock()
	if ok {
		return v
	}
	v = p.match(h)
	p.mu.Lock()
	if _, exists := p.cache[h]; !exists {
		h = strings.Clone(h)
		if len(p.fifo) < 1024 {
			p.fifo = append(p.fifo, h)
		} else {
			delete(p.cache, p.fifo[p.next])
			p.fifo[p.next] = h
			p.next = (p.next + 1) % 1024
		}
		p.cache[h] = v
	}
	p.mu.Unlock()
	return v
}

// DirectResolved preserves explicit rule order across the real IP and
// its domain. A negative built-in exception also wins over an IP default.
func (p *Policy) DirectResolved(host, address string) bool {
	if p == nil || host == "" || len(host) > 253 {
		return false
	}
	ip, err := netip.ParseAddr(address)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	for _, r := range p.rules {
		if r.prefix.Contains(ip) || r.domain != "" && (h == r.domain || strings.HasSuffix(h, "."+r.domain)) {
			return r.direct
		}
	}
	if !p.cfg.SkipDomains {
		if yes, found := suffix(baseDomains(), h); found && !yes {
			return false
		}
		if p.Direct(h) {
			return true
		}
	}
	return p.Direct(address)
}

func (p *Policy) match(h string) bool {
	ip, e := netip.ParseAddr(h)
	ip = ip.Unmap()
	for _, r := range p.rules {
		if e == nil && r.prefix.Contains(ip) || e != nil && r.domain != "" && (h == r.domain || strings.HasSuffix(h, "."+r.domain)) {
			return r.direct
		}
	}
	if e == nil {
		if ip.IsPrivate() {
			return !p.cfg.SkipLAN
		}
		if p.library != nil {
			return !p.cfg.SkipIPs && p.library.ip(ip)
		}
		return !p.cfg.SkipIPs && domestic(ip)
	}
	if p.cfg.SkipDomains || strings.Contains(h, "..") || strings.HasPrefix(h, ".") {
		return false
	}
	direct, found := suffix(baseDomains(), h)
	if p.library != nil {
		if found && !direct {
			return false
		}
		return p.library.domain(h)
	}
	return direct
}
