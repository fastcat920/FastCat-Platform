package control

import (
	"encoding/json"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"fastcat.local/platform/internal/strictjson"
)

// Old tables allocate IDs independently. The low 32 bits are always the
// original on-wire ID. The zero namespace keeps every existing V2node ID.
const fcSpan int64 = 1 << 32

var fcKinds = []string{"v2node", "shadowsocks", "vmess", "vless", "trojan", "tuic", "hysteria", "anytls"}

func fcNodeID(kind string, number int64) int64 {
	i := slices.Index(fcKinds, kind)
	if i < 0 || number < 1 || number >= fcSpan {
		return 0
	}
	return int64(i)*fcSpan + number
}
func (n FCBoardNode) kind() string {
	if n.Kind == "" {
		return "v2node"
	}
	return n.Kind
}
func (n FCBoardNode) number() int64 { return n.ID % fcSpan }
func (n FCBoardNode) primary() FCBoardEndpoint {
	for _, e := range n.Entries {
		if e.Primary && !e.Disabled {
			return e
		}
	}
	return FCBoardEndpoint{}
}

// Public transport settings only. Private keys, DNS credentials and server
// certificates are kept in the sealed server override or the operator's file.
type FCBoardOptions struct {
	ServerPort  int      `json:"server_port,omitempty"`
	Listen      string   `json:"listen_ip,omitempty"`
	Network     string   `json:"network,omitempty"`
	Path        string   `json:"path,omitempty"`
	Host        string   `json:"host,omitempty"`
	Service     string   `json:"service_name,omitempty"`
	HTTPMode    string   `json:"http_mode,omitempty"`
	TLS         int      `json:"tls,omitempty"`
	Cert        string   `json:"cert_mode,omitempty"`
	Fingerprint string   `json:"fingerprint,omitempty"`
	PublicKey   string   `json:"public_key,omitempty"`
	ShortID     string   `json:"short_id,omitempty"`
	Insecure    bool     `json:"allow_insecure,omitempty"`
	Flow        string   `json:"flow,omitempty"`
	Encryption  string   `json:"encryption,omitempty"`
	Cipher      string   `json:"cipher,omitempty"`
	Created     int64    `json:"created_at,omitempty"`
	Congestion  string   `json:"congestion_control,omitempty"`
	ZeroRTT     bool     `json:"zero_rtt_handshake,omitempty"`
	DisableSNI  bool     `json:"disable_sni,omitempty"`
	UDPRelay    string   `json:"udp_relay_mode,omitempty"`
	Up          int      `json:"up_mbps,omitempty"`
	Down        int      `json:"down_mbps,omitempty"`
	Obfs        string   `json:"obfs,omitempty"`
	Padding     []string `json:"padding_scheme,omitempty"`
	ECH         string   `json:"ech,omitempty"`
	ECHConfig   string   `json:"ech_config,omitempty"`
	Pull        int      `json:"pull_interval,omitempty"`
	Push        int      `json:"push_interval,omitempty"`
}

func validLegacyText(t string, max int) bool {
	return len(t) <= max && strings.IndexFunc(t, unicode.IsControl) < 0
}
func fcValidPorts(s string, p int) bool {
	if s == "" {
		return true
	}
	if len(s) > 256 {
		return false
	}
	for i, v := range strings.Split(s, ",") {
		a, b, has := strings.Cut(v, "-")
		lo, e := strconv.Atoi(a)
		if e != nil || lo < 1 || lo > 65535 || strconv.Itoa(lo) != a || i == 0 && lo != p {
			return false
		}
		if has {
			hi, e := strconv.Atoi(b)
			if e != nil || hi < lo || hi > 65535 || strconv.Itoa(hi) != b {
				return false
			}
		}
	}
	return true
}

func validFCHost(host string) bool {
	if !fcHost.MatchString(host) {
		return false
	}
	if ip, e := netip.ParseAddr(host); e == nil && ip.Zone() == "" {
		return true
	}
	if strings.Contains(host, ":") {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
	}
	return true
}

var fcVersionPattern = regexp.MustCompile(`^[0-9][A-Za-z0-9_.+-]{0,63}$`)
var fcShortID = regexp.MustCompile(`^([a-fA-F0-9]{2}){0,8}$`)
var fcCiphers = []string{"aes-128-gcm", "aes-256-gcm", "chacha20-ietf-poly1305", "xchacha20-ietf-poly1305", "2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm"}

func (n FCBoardNode) validProtocol() bool {
	k := n.kind()
	if fcNodeID(k, n.number()) != n.ID || n.ID <= 0 || n.Parent != 0 && (n.Parent == n.ID || fcNodeID(k, n.Parent%fcSpan) != n.Parent) {
		return false
	}
	if k == "v2node" && n.Protocol == "hysteria" || k != "v2node" && k != n.Protocol && !(k == "hysteria" && n.Protocol == "hysteria2") {
		return false
	}
	if !validLegacyText(n.Name, 160) || strings.TrimSpace(n.Name) == "" || len(n.Tags) > 32 || len(n.Entries) > 128 || len(n.Policies) > 128 {
		return false
	}
	for _, t := range n.Tags {
		if t == "" || !validLegacyText(t, 64) {
			return false
		}
	}
	labels := map[string]bool{"主入口": true}
	addresses := map[string]bool{}
	for _, v := range n.Entries {
		if !validLegacyText(v.Name, 160) || v.Ports != "" && !strings.HasPrefix(n.Protocol, "hysteria") || !fcValidPorts(v.Ports, v.Port) {
			return false
		}
		if v.Disabled {
			if v.Primary {
				return false
			}
			continue
		}
		key := strings.ToLower(strings.TrimSuffix(v.Host, ".")) + "|" + strconv.Itoa(v.Port)
		if addresses[key] {
			return false
		}
		addresses[key] = true
		if !v.Primary {
			if strings.TrimSpace(v.Name) == "" || labels[v.Name] {
				return false
			}
			labels[v.Name] = true
		}
	}
	for _, r := range n.Policies {
		if !validLegacyText(r.Agent, 512) || !validLegacyText(r.Family, 96) || !validLegacyText(r.Platform, 64) || r.Interval < 0 || r.Interval > 86400 ||
			r.Min != "" && !fcVersionPattern.MatchString(r.Min) || r.Max != "" && !fcVersionPattern.MatchString(r.Max) {
			return false
		}
	}
	if n.Interval < 0 || n.Interval > 86400 {
		return false
	}
	o := n.Options
	if o == nil {
		return n.Parent != 0 || strings.HasPrefix(n.Protocol, "fcn-")
	}
	if o.ServerPort < 0 || o.ServerPort > 65535 || o.TLS < 0 || o.TLS > 2 || o.Created < 0 || o.Up < 0 || o.Down < 0 || o.Up > 10000000 || o.Down > 10000000 || o.Pull < 0 || o.Pull > 86400 || o.Push < 0 || o.Push > 86400 || len(o.Padding) > 100 {
		return false
	}
	if o.Listen != "" {
		if ip, e := netip.ParseAddr(o.Listen); e != nil || ip.Zone() != "" {
			return false
		}
	}
	if !slices.Contains([]string{"", "tcp", "ws", "grpc", "http", "xhttp", "httpupgrade"}, o.Network) ||
		!slices.Contains([]string{"", "file", "http", "dns", "remote", "none"}, o.Cert) ||
		!slices.Contains([]string{"", "xtls-rprx-vision"}, o.Flow) || o.TLS == 2 && n.Protocol != "vless" ||
		!slices.Contains([]string{"", "cubic", "bbr", "new_reno", "reno"}, o.Congestion) {
		return false
	}
	for _, v := range append([]string{o.Path, o.Host, o.Service, o.Fingerprint, o.PublicKey, o.ShortID, o.Obfs, o.UDPRelay, o.HTTPMode, o.ECH, o.ECHConfig}, o.Padding...) {
		if !validLegacyText(v, 4096) {
			return false
		}
	}
	if o.Encryption != "" && (n.Protocol != "vless" || o.Encryption != "mlkem768x25519plus") {
		return false
	}
	if n.Parent == 0 {
		if o.TLS == 2 && (o.PublicKey == "" || !fcShortID.MatchString(o.ShortID)) {
			return false
		}
		if n.Protocol == "shadowsocks" && (!slices.Contains(fcCiphers, o.Cipher) || strings.HasPrefix(o.Cipher, "2022-") && o.Created == 0) {
			return false
		}
		if (n.Protocol == "fcn-v3" || n.Protocol == "fcn-v4") && (o.Cert == "remote" || o.Cert == "none") {
			return false
		}
	}
	return true
}

// Sensitive server-only fields are never round-tripped through the list, the
// migration snapshot or client YAML. Only the client obfs secret is projected.
type fcServerPrivate struct {
	TLS            map[string]any    `json:"tls_settings,omitempty"`
	Encryption     map[string]any    `json:"encryption_settings,omitempty"`
	EncryptionMode string            `json:"encryption,omitempty"`
	ObfsPassword   string            `json:"obfs_password,omitempty"`
	Routes         []json.RawMessage `json:"routes,omitempty"`
	Trusted        []string          `json:"trusted_x_forwarded_for,omitempty"`
}

func readPrivate(raw []byte) (fcServerPrivate, error) {
	var p fcServerPrivate
	if strings.TrimSpace(string(raw)) == "null" {
		return p, bad
	}
	if _, e := strictjson.Value(raw, 128<<10); e != nil {
		return p, bad
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil {
		return p, bad
	}
	for k, v := range p.TLS {
		switch k {
		case "tls_cert", "tls_key", "cert_file", "key_file", "private_key", "provider", "dns_env", "dest", "server_port", "xver", "mldsa65Seed", "reject_unknown_sni", "ech_key":
			if _, ok := v.(string); !ok {
				return p, bad
			}
		case "server_names", "short_ids":
			a, ok := v.([]any)
			if !ok {
				return p, bad
			}
			for _, s := range a {
				if _, ok := s.(string); !ok {
					return p, bad
				}
			}
		default:
			return p, bad
		}
	}
	for k, v := range p.Encryption {
		if !slices.Contains([]string{"private_key", "mode", "ticket", "server_padding", "client_padding", "rtt", "password"}, k) {
			return p, bad
		}
		if _, ok := v.(string); !ok {
			return p, bad
		}
	}
	return p, nil
}

// The renderer uses the full entry label as the proxy key. Reserve every
// possible name before publishing, including the fallback group's name.
func fcReserveNames(seen map[string]bool, n FCBoardNode) bool {
	if seen[n.Name] {
		return false
	}
	seen[n.Name] = true
	multi := n.Mode != "primary_only"
	for _, policy := range n.Policies {
		if !policy.Disabled && policy.Mode != "" && policy.Mode != "primary_only" {
			multi = true
		}
	}
	if !multi {
		return true
	}
	for _, entry := range n.Entries {
		if entry.Disabled {
			continue
		}
		label := entry.Name
		if entry.Primary {
			label = "主入口"
		}
		name := n.Name + "｜" + label
		if seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}
