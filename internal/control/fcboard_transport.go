package control

import (
	"cmp"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fastcat.local/platform/internal/strictjson"
	"strconv"
	"strings"
)

const fcCredentialLabel = "FastCat legacy server fields v1"

func (s *Server) fcPrivate(source string, id int64, sealed []byte) (fcServerPrivate, error) {
	if len(sealed) == 0 {
		return fcServerPrivate{}, nil
	}
	raw, e := s.credentialCipher(fcCredentialLabel).Open(nil, nil, sealed, legacyAAD(source, id))
	if e != nil {
		return fcServerPrivate{}, e
	}
	return readPrivate(raw)
}

// Matches the old FCBoard Helper::getServerKey for SS2022. This value is
// protocol metadata, not a panel credential. Keep the original creation time.
func fcSSKey(timestamp int64, size int) string {
	sum := md5.Sum([]byte(strconv.FormatInt(timestamp, 10)))
	return base64.StdEncoding.EncodeToString([]byte(hex.EncodeToString(sum[:])[:size]))
}

func fcNet(o FCBoardOptions) map[string]any {
	net := map[string]any{}
	if o.Path != "" {
		net["path"] = o.Path
	}
	if o.Host != "" {
		net["host"] = o.Host
		net["headers"] = map[string]any{"Host": o.Host}
	}
	if o.Service != "" {
		net["serviceName"] = o.Service
	}
	if o.HTTPMode != "" {
		net["mode"] = o.HTTPMode
	}
	return net
}

func (s *Server) fcBuildConfig(source string, n FCBoardNode, raw json.RawMessage, sealed []byte) (json.RawMessage, error) {
	cfg := map[string]any{}
	if len(raw) > 0 {
		value, e := strictjson.Value(raw, 1<<20)
		var ok bool
		cfg, ok = value.(map[string]any)
		if e != nil || !ok || cfg["protocol"] != n.Protocol || cfg["base_config"] == nil || cfg["server_port"] == nil || cfg["tls_settings"] == nil {
			return nil, bad
		}
		// Pre-catalog FCN records do not specify a transport. Preserve mounted
		// listen ports and transport attributes, even when updating the SNI.
		if n.Options == nil && len(sealed) == 0 {
			tls, ok := cfg["tls_settings"].(map[string]any)
			if !ok {
				return nil, bad
			}
			if (n.SNI == "" || tls["server_name"] == n.SNI) && (n.Pin == "" || tls["fcn_spki_sha256"] == n.Pin && tls["fcn_trust_mode"] == "spki") {
				return raw, nil
			}
			if n.SNI != "" {
				tls["server_name"] = n.SNI
			}
			if n.Pin != "" {
				tls["fcn_trust_mode"], tls["fcn_spki_sha256"] = "spki", n.Pin
			}
			return json.Marshal(cfg)
		}
	}
	p, e := s.fcPrivate(source, n.ID, sealed)
	if e != nil {
		return nil, e
	}
	var o FCBoardOptions
	if n.Options != nil {
		o = *n.Options
	}
	primary := n.primary()
	tls, _ := cfg["tls_settings"].(map[string]any)
	if tls == nil {
		tls = map[string]any{}
	}
	for k, v := range p.TLS {
		tls[k] = v
	}
	tls["server_name"] = cmp.Or(n.SNI, primary.Host)
	if o.Cert != "" {
		tls["cert_mode"] = o.Cert
	} else if tls["cert_mode"] == nil {
		tls["cert_mode"] = "file"
	}
	if n.Pin != "" {
		tls["fcn_trust_mode"] = "spki"
		tls["fcn_spki_sha256"] = n.Pin
	}
	if n.Protocol != "shadowsocks" && n.Protocol != "vmess" && n.Protocol != "vless" {
		o.TLS = 1
	}
	if o.TLS == 2 {
		tls["short_id"] = o.ShortID
		tls["public_key"] = o.PublicKey
		if tls["private_key"] == nil || tls["private_key"] == "" {
			return nil, bad
		}
	}
	if o.TLS == 1 {
		switch tls["cert_mode"] {
		case "remote":
			if tls["tls_cert"] == nil || tls["tls_key"] == nil || tls["tls_cert"] == "" || tls["tls_key"] == "" {
				return nil, bad
			}
		case "dns":
			if tls["provider"] == nil || tls["dns_env"] == nil {
				return nil, bad
			}
		}
	}
	cfg["tls_settings"] = tls
	cfg["tls"] = o.TLS
	cfg["protocol"] = n.Protocol
	cfg["server_port"] = cmp.Or(o.ServerPort, primary.Port)
	cfg["listen_ip"] = cmp.Or(o.Listen, "0.0.0.0")
	cfg["network"] = cmp.Or(o.Network, "tcp")
	cfg["network_settings"] = fcNet(o)
	cfg["flow"] = o.Flow
	cfg["cipher"] = o.Cipher
	switch o.Cipher {
	case "2022-blake3-aes-128-gcm":
		cfg["server_key"] = fcSSKey(o.Created, 16)
	case "2022-blake3-aes-256-gcm":
		cfg["server_key"] = fcSSKey(o.Created, 32)
	default:
		delete(cfg, "server_key")
	}
	cfg["congestion_control"] = cmp.Or(o.Congestion, "cubic")
	cfg["zero_rtt_handshake"] = o.ZeroRTT
	cfg["up_mbps"], cfg["down_mbps"] = o.Up, o.Down
	cfg["ignore_client_bandwidth"] = o.Up == 0 && o.Down == 0
	cfg["padding_scheme"] = o.Padding
	cfg["obfs"] = o.Obfs
	if n.Protocol == "shadowsocks" && o.Obfs != "" {
		cfg["obfs_settings"] = map[string]any{"host": o.Host, "path": o.Path}
	}
	if p.ObfsPassword != "" {
		cfg["obfs_password"] = p.ObfsPassword
	}
	if n.Protocol == "hysteria2" && o.Obfs != "" && (cfg["obfs_password"] == nil || cfg["obfs_password"] == "") {
		return nil, bad
	}
	if o.Encryption != "" {
		cfg["encryption"] = o.Encryption
	}
	if p.EncryptionMode != "" {
		cfg["encryption"] = p.EncryptionMode
	}
	if p.Encryption != nil {
		cfg["encryption_settings"] = p.Encryption
	}
	if mode, ok := cfg["encryption"].(string); ok && mode != "" && mode != "none" {
		settings, _ := cfg["encryption_settings"].(map[string]any)
		if n.Protocol != "vless" || mode != "mlkem768x25519plus" || settings["private_key"] == nil || settings["password"] == nil || settings["private_key"] == "" || settings["password"] == "" {
			return nil, bad
		}
	}
	if p.Trusted != nil {
		cfg["trusted_x_forwarded_for"] = p.Trusted
	}
	if p.Routes != nil {
		cfg["routes"] = p.Routes
	}
	base, _ := cfg["base_config"].(map[string]any)
	if base == nil {
		base = map[string]any{"node_report_min_traffic": 0, "device_online_min_traffic": 0}
	}
	if o.Pull != 0 || base["pull_interval"] == nil {
		base["pull_interval"] = cmp.Or(o.Pull, 60)
	}
	if o.Push != 0 || base["push_interval"] == nil {
		base["push_interval"] = cmp.Or(o.Push, 60)
	}
	cfg["base_config"] = base
	if n.kind() != "v2node" {
		cfg["server_name"] = tls["server_name"]
		cfg["host"] = primary.Host
		cfg["networkSettings"] = cfg["network_settings"]
		if strings.HasPrefix(n.Protocol, "hysteria") {
			cfg["version"] = 1
			if n.Protocol == "hysteria2" {
				cfg["version"] = 2
				cfg["obfs-password"] = cfg["obfs_password"]
			}
		}
	}
	return json.Marshal(cfg)
}
