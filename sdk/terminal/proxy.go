package terminal

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"fastcat.local/platform/network/packet"
	"fastcat.local/platform/sdk/client"
)

// A temporary local HTTP proxy for the desktop OS. Control commands use the
// child process's inherited pipes only and are never accepted by this port.
type proxy struct {
	addr   string
	api    *client.Connection
	server *http.Server
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	mu     sync.Mutex
	slots  chan struct{}
}

func serveProxy(c *client.Connection) (*proxy, error) {
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &proxy{api: c, addr: ln.Addr().String(), ctx: ctx, cancel: cancel, slots: make(chan struct{}, 256)}
	p.server = &http.Server{Handler: p, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 32768, BaseContext: func(net.Listener) context.Context { return ctx }}
	go func() { _ = p.server.Serve(ln) }()
	return p, nil
}
func (p *proxy) close() {
	p.mu.Lock()
	p.cancel()
	p.mu.Unlock()
	_ = p.server.Close()
	p.wg.Wait()
}
func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	if p.ctx.Err() != nil {
		p.mu.Unlock()
		w.WriteHeader(503)
		return
	}
	p.wg.Add(1)
	p.mu.Unlock()
	defer p.wg.Done()
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	default:
		w.WriteHeader(503)
		return
	}
	if r.Method != http.MethodConnect {
		if r.URL.Scheme != "http" || r.URL.User != nil || r.URL.Host == "" || !strings.EqualFold(r.Host, r.URL.Host) {
			w.WriteHeader(400)
			return
		}
		upstream := r.Clone(r.Context())
		upstream.RequestURI = ""
		stripHop(upstream.Header)
		tr := &http.Transport{DisableKeepAlives: true, DisableCompression: true, ResponseHeaderTimeout: 20 * time.Second, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			s, e := p.api.Open(ctx, "tcp", addr)
			if e != nil {
				return nil, e
			}
			return tunnel{packet.Stream{TrackedStream: s}}, nil
		}}
		resp, e := tr.RoundTrip(upstream)
		if e != nil {
			w.WriteHeader(502)
			return
		}
		defer resp.Body.Close()
		stripHop(resp.Header)
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
		return
	}
	if _, _, e := net.SplitHostPort(r.Host); e != nil || r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
		w.WriteHeader(400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	s, e := p.api.Open(ctx, "tcp", r.Host)
	cancel()
	if e != nil {
		w.WriteHeader(502)
		return
	}
	defer s.CancelRead(0)
	defer s.Close()
	local, buf, e := http.NewResponseController(w).Hijack()
	if e != nil {
		return
	}
	defer local.Close()
	stop := context.AfterFunc(p.ctx, func() { local.Close(); s.CancelRead(0); s.CancelWrite(0) })
	defer stop()
	if _, e = io.WriteString(local, "HTTP/1.1 200 Connection Established\r\n\r\n"); e != nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := io.Copy(s, buf)
		s.Close()
		if err != nil && !errors.Is(err, net.ErrClosed) {
			s.CancelRead(0)
		}
	}()
	_, _ = io.Copy(local, s)
	local.Close()
	s.CancelWrite(0)
	<-done
}
func stripHop(h http.Header) {
	for _, v := range h.Values("Connection") {
		for _, k := range strings.Split(v, ",") {
			h.Del(strings.TrimSpace(k))
		}
	}
	for _, k := range []string{"Connection", "Proxy-Authorization", "Proxy-Authenticate", "Proxy-Connection", "Keep-Alive", "TE", "Trailer", "Transfer-Encoding", "Upgrade"} {
		h.Del(k)
	}
}

type tunnel struct{ packet.Stream }

func (t tunnel) LocalAddr() net.Addr  { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }
func (t tunnel) RemoteAddr() net.Addr { return &net.TCPAddr{} }
