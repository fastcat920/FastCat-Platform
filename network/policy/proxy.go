package policy

import (
	"bytes"
	"context"
	"github.com/shadowsocks/go-shadowsocks2/core"
	"github.com/shadowsocks/go-shadowsocks2/socks"
	"golang.org/x/net/proxy"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Proxy struct {
	Protocol string `json:"protocol"`
	Address  string `json:"address"`
	Port     int    `json:"port"`
	Method   string `json:"method,omitempty"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
}

func (p Proxy) Valid() bool {
	if p.Port < 1 || p.Port > 65535 || len(p.Password) > 1024 || len(p.User) > 255 {
		return false
	}
	if a, e := netip.ParseAddr(p.Address); e == nil {
		if !(&Engine{}).allowed(a.Unmap()) || a.Zone() != "" {
			return false
		}
	} else if _, e := domain(p.Address); e != nil {
		return false
	}
	switch p.Protocol {
	case "socks":
		return p.Method == "" && (p.User == "") == (p.Password == "") && len(p.Password) <= 255
	case "shadowsocks":
		return p.Password != "" && p.User == "" && (p.Method == "chacha20-ietf-poly1305" || p.Method == "aes-128-gcm" || p.Method == "aes-256-gcm")
	}
	return false
}
func (p Proxy) Dial(ctx context.Context, network, target string) (net.Conn, error) {
	if !p.Valid() || network != "tcp" && network != "udp" || network == "udp" && p.Protocol == "socks" {
		return nil, ErrOutlet
	}
	dest := socks.ParseAddr(target)
	if dest == nil {
		return nil, ErrOutlet
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", p.Address)
	if err != nil {
		return nil, ErrOutlet
	}
	for _, ip := range ips {
		ip = ip.Unmap()
		if !(&Engine{}).allowed(ip) {
			continue
		}
		endpoint := net.JoinHostPort(ip.String(), strconv.Itoa(p.Port))
		d := &net.Dialer{Timeout: 3 * time.Second}
		if p.Protocol == "socks" {
			var auth *proxy.Auth
			if p.User != "" {
				auth = &proxy.Auth{User: p.User, Password: p.Password}
			}
			s, err := proxy.SOCKS5("tcp", endpoint, auth, d)
			if err != nil {
				return nil, ErrOutlet
			}
			c, err := s.(proxy.ContextDialer).DialContext(ctx, "tcp", target)
			if err == nil {
				return c, nil
			}
			continue
		}
		raw, err := d.DialContext(ctx, network, endpoint)
		if err != nil {
			continue
		}
		c, err := p.wrap(ctx, raw, network, dest)
		if err == nil {
			return c, nil
		}
		raw.Close()
	}
	return nil, ErrOutlet
}
func (p Proxy) wrap(ctx context.Context, raw net.Conn, network string, dest socks.Addr) (net.Conn, error) {
	cipher, err := core.PickCipher(strings.ToUpper(p.Method), nil, p.Password)
	if err != nil {
		return nil, err
	}
	if network == "udp" {
		return &ssUDP{raw, cipher.PacketConn(connected{raw}), dest}, nil
	}
	stream := cipher.StreamConn(raw)
	if until, ok := ctx.Deadline(); ok {
		raw.SetWriteDeadline(until)
		defer raw.SetWriteDeadline(time.Time{})
	}
	if _, err = stream.Write(dest); err != nil {
		return nil, err
	}
	return stream, nil
}

type connected struct{ net.Conn }

func (c connected) WriteTo(b []byte, _ net.Addr) (int, error) { return c.Write(b) }
func (c connected) ReadFrom(b []byte) (int, net.Addr, error) {
	n, e := c.Read(b)
	return n, c.RemoteAddr(), e
}

type ssUDP struct {
	net.Conn
	packets net.PacketConn
	dest    socks.Addr
}

// A blocking receive needs room for the entire encrypted datagram before
// authentication. Borrow per operation so concurrent reads and writes never
// share storage. Ordinary outbound frames use a smaller pool.
const ssSmallFrame = 1536

var ssSmallPool = sync.Pool{New: func() any { return new([ssSmallFrame]byte) }}
var ssFullPool = sync.Pool{New: func() any { return new([65536]byte) }}

func (c *ssUDP) Write(b []byte) (int, error) {
	if len(b) > 65000 {
		return 0, io.ErrShortBuffer
	}
	size := len(c.dest) + len(b)
	var frame []byte
	if size <= ssSmallFrame {
		block := ssSmallPool.Get().(*[ssSmallFrame]byte)
		defer ssSmallPool.Put(block)
		frame = block[:size]
	} else {
		if size > 65536 {
			return 0, io.ErrShortBuffer
		}
		block := ssFullPool.Get().(*[65536]byte)
		defer ssFullPool.Put(block)
		frame = block[:size]
	}
	copy(frame, c.dest)
	copy(frame[len(c.dest):], b)
	_, err := c.packets.WriteTo(frame, c.RemoteAddr())
	if err != nil {
		return 0, err
	}
	return len(b), nil
}
func (c *ssUDP) Read(b []byte) (int, error) {
	buf := ssFullPool.Get().(*[65536]byte)
	defer ssFullPool.Put(buf)
	n, _, e := c.packets.ReadFrom(buf[:])
	if e != nil {
		return 0, e
	}
	addr := socks.SplitAddr(buf[:n])
	// A literal IP may be encoded as a domain or a numeric address.
	if addr == nil || (!bytes.Equal(addr, c.dest) && addr.String() != c.dest.String()) {
		return 0, ErrOutlet
	}
	return copy(b, buf[len(addr):n]), nil
}
