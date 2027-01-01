// Package service assembles FastCat Agent roles from a revisioned deployment.
// Key files, trust roots and spool directories are supplied by the host only.
package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fastcat.local/platform/network/policy"
	"fastcat.local/platform/network/transit"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

type Endpoint struct {
	Address string `json:"address"`
	Peer    string `json:"peer,omitempty"`
}
type Spec struct {
	// On a relay, Endpoint.Peer always authenticates the *previous* service.
	// With no next peer the final hop emits UDP to the exit.
	NextPeer  string                   `json:"next_peer,omitempty"`
	ProbeName string                   `json:"probe_name,omitempty"`
	Role      string                   `json:"role"`
	Listen    string                   `json:"listen"`
	Endpoint  Endpoint                 `json:"endpoint,omitempty"`
	Policies  map[string]policy.Config `json:"policies,omitempty"`
	Outlets   map[string]Endpoint      `json:"outlets,omitempty"`
	// Deprecated: accepted for previous deployments, ignored by the data plane.
	BytesPerSecond int `json:"bytes_per_second,omitempty"`
	Capacity       int `json:"capacity,omitempty"`
}

var ErrConfig = errors.New("invalid service configuration")

func ValidAddress(addr string) bool {
	h, p, e := net.SplitHostPort(addr)
	n, pe := strconv.ParseUint(p, 10, 16)
	return e == nil && pe == nil && n > 0 && h != "" && len(h) <= 253 && !strings.ContainsAny(h, " /?@#\r\n")
}
func Parse(raw []byte) (Spec, error) {
	var s Spec
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&s) != nil || dec.Decode(new(any)) != io.EOF || !ValidAddress(s.Listen) || s.Capacity < 0 || s.Capacity > 8192 || s.BytesPerSecond < 0 || s.BytesPerSecond > 1<<30 {
		return s, ErrConfig
	}
	listen, e := netip.ParseAddrPort(s.Listen)
	if e != nil || listen.Addr().Zone() != "" || listen.Addr().IsMulticast() {
		return s, ErrConfig
	}
	if s.Role != "exit" && s.BytesPerSecond != 0 || s.Role != "front" && s.Capacity != 0 {
		return s, ErrConfig
	}
	if s.Role != "exit" && len(s.Outlets) > 0 {
		return s, ErrConfig
	}
	if s.Role != "exit" && s.Role != "outlet" && len(s.Policies) > 0 {
		return s, ErrConfig
	}
	if s.NextPeer != "" && (s.Role != "tunnel" || s.NextPeer == s.Endpoint.Peer || len(s.NextPeer) > 253 || !strings.HasSuffix(s.NextPeer, ".tunnel.agents.fastcat.invalid")) {
		return s, ErrConfig
	}
	if len(s.Endpoint.Peer) > 253 || s.Endpoint.Address == s.Listen {
		return s, ErrConfig
	}
	if s.Role != "outlet" && (s.ProbeName == "" || len(s.ProbeName) > 253) {
		return s, ErrConfig
	}
	switch s.Role {
	case "front", "tunnel":
		if !ValidAddress(s.Endpoint.Address) || s.Role == "tunnel" && s.Endpoint.Peer == "" {
			return s, ErrConfig
		}
	case "exit", "outlet":
		if len(s.Policies) < 1 || len(s.Policies) > 1024 || s.Endpoint.Address != "" {
			return s, ErrConfig
		}
		if s.Role == "outlet" && (s.Endpoint.Peer == "" || len(s.Policies) != 1 || s.Policies["default"].Default == "") {
			return s, ErrConfig
		}
		if s.Role == "exit" && s.Endpoint.Peer != "" {
			return s, ErrConfig
		}
		links := map[string]transit.DialTarget{}
		for name, link := range s.Outlets {
			if name == "" || link.Peer == "" || !ValidAddress(link.Address) || link.Address == s.Listen {
				return s, ErrConfig
			}
			links[name] = transit.Peer{}.OutletDial(link.Address)
		}
		for id, c := range s.Policies {
			if id == "" || len(id) > 64 {
				return s, ErrConfig
			}
			// Operator-private DNS addresses require explicit host approval when applied.
			var local []netip.Prefix
			if a, err := netip.ParseAddrPort(c.DNS); err == nil {
				local = []netip.Prefix{netip.PrefixFrom(a.Addr(), a.Addr().BitLen())}
			}
			if _, err := policy.New(c, links, local); err != nil {
				return s, err
			}
		}
	default:
		return s, ErrConfig
	}
	return s, nil
}
