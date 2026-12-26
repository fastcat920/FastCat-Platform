// Package lab contains only a bounded byte echo service. It cannot dial a
// destination, modify the host's routes or issue production credentials.
package lab

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"sync"
	"time"

	"fastcat.local/platform/network/protocol"
	"github.com/quic-go/quic-go"
)

const name = "lab.fastcat.invalid"
const streamBytes = 32768
const datagramBytes = 800

type Config struct {
	Address     string
	Certificate []byte
	Ticket      []byte
}

func (c Config) Encode() string {
	data, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(data)
}
func Decode(encoded string) (Config, error) {
	var c Config
	if len(encoded) > 4096 {
		return c, errors.New("lab config oversized")
	}
	data, e := base64.RawURLEncoding.DecodeString(encoded)
	if e != nil {
		return c, e
	}
	if e = json.Unmarshal(data, &c); e != nil {
		return c, e
	}
	host, _, e := net.SplitHostPort(c.Address)
	if e != nil || !allowedIP(host) || len(c.Ticket) != 32 {
		return c, errors.New("lab: invalid endpoint")
	}
	return c, nil
}
func allowedIP(h string) bool { ip := net.ParseIP(h); return ip.IsLoopback() || ip.IsPrivate() }

type Peer struct {
	Config   Config
	listener *quic.Listener
	expires  time.Time
}

func New(addr string, ttl time.Duration) (*Peer, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || !allowedIP(host) || ttl > 2*time.Hour || ttl < time.Second {
		return nil, errors.New("lab requires loopback or a private IP and a short lifetime")
	}
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		return nil, e
	}
	now := time.Now()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{name}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(ttl), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, e := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if e != nil {
		return nil, e
	}
	l, e := protocol.Listen(addr, tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key})
	if e != nil {
		return nil, e
	}
	ticket := make([]byte, 32)
	rand.Read(ticket)
	return &Peer{Config: Config{Address: l.Addr().String(), Certificate: der, Ticket: ticket}, listener: l, expires: tmpl.NotAfter}, nil
}

func (p *Peer) Serve(ctx context.Context, onSuccess func(string)) error {
	var wg sync.WaitGroup
	ctx, cancel := context.WithDeadline(ctx, p.expires)
	defer wg.Wait()
	defer p.listener.Close()
	defer cancel()
	slots := make(chan struct{}, 8)
	for {
		conn, e := p.listener.Accept(ctx)
		if e != nil {
			if ctx.Err() != nil {
				return nil
			}
			return e
		}
		select {
		case slots <- struct{}{}:
		default:
			conn.CloseWithError(2, "busy")
			continue
		}
		wg.Go(func() {
			defer func() { <-slots }()
			defer conn.CloseWithError(0, "complete")
			if id, e := p.echo(ctx, conn); e == nil && onSuccess != nil {
				onSuccess(id)
			}
		})
	}
}

func (p *Peer) echo(ctx context.Context, c *quic.Conn) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	id, e := protocol.Accept(ctx, c, func(_ context.Context, g []byte, key [32]byte) (protocol.Identity, error) {
		expected := append(bytes.Clone(p.Config.Ticket), key[:]...)
		if subtle.ConstantTimeCompare(g, expected) != 1 {
			return protocol.Identity{}, protocol.ErrRejected
		}
		return protocol.Identity{Subject: "lab", Device: hex.EncodeToString(key[:6]), Line: "echo", Expires: p.expires}, nil
	})
	if e != nil {
		return "", e
	}
	s, e := c.AcceptStream(ctx)
	if e != nil {
		return "", e
	}
	deadline, _ := ctx.Deadline()
	s.SetDeadline(deadline)
	if _, e = io.CopyN(s, s, streamBytes); e != nil {
		return "", e
	}
	if e = s.Close(); e != nil {
		return "", e
	}
	for range 6 {
		datagram, e := c.ReceiveDatagram(ctx)
		if e != nil {
			return "", e
		}
		if len(datagram) != datagramBytes {
			return "", errors.New("bad datagram")
		}
		if e = c.SendDatagram(datagram); e != nil {
			return "", e
		}
		// Do not close QUIC before the client confirms receipt.
		ackCtx, stop := context.WithTimeout(ctx, 450*time.Millisecond)
		ack, e := c.AcceptStream(ackCtx)
		stop()
		if e == nil {
			ack.SetDeadline(deadline)
			b := make([]byte, 1)
			if _, e = io.ReadFull(ack, b); e != nil || b[0] != 1 {
				return "", errors.New("bad receipt")
			}
			if _, e = ack.Write(b); e != nil {
				return "", e
			}
			if e = ack.Close(); e != nil {
				return "", e
			}
			select {
			case <-c.Context().Done():
			case <-ctx.Done():
				return "", ctx.Err()
			}
			return id.Device, nil
		}
		if !errors.Is(e, context.DeadlineExceeded) {
			return "", e
		}
	}
	return "", errors.New("missing receipt")
}

// Check returns only a short public-key fingerprint and byte counts.
func Check(ctx context.Context, cfg Config, key protocol.Signer) (string, error) {
	if key == nil {
		return "", errors.New("missing signing key")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	cert, e := x509.ParseCertificate(cfg.Certificate)
	if e != nil {
		return "", e
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	pub, e := key.PublicKey()
	if e != nil {
		return "", e
	}
	k := sha256.Sum256(pub)
	g := append(bytes.Clone(cfg.Ticket), k[:]...)
	c, e := protocol.Dial(ctx, cfg.Address, name, pool, g, key)
	if e != nil {
		return "", e
	}
	defer c.CloseWithError(0, "done")
	s, e := c.OpenStreamSync(ctx)
	if e != nil {
		return "", e
	}
	s.SetDeadline(deadline)
	data := make([]byte, streamBytes)
	rand.Read(data)
	if _, e = s.Write(data); e != nil {
		return "", e
	}
	if e = s.Close(); e != nil {
		return "", e
	}
	got, e := io.ReadAll(io.LimitReader(s, streamBytes+1))
	if e != nil {
		return "", e
	}
	if !bytes.Equal(data, got) {
		return "", errors.New("stream content mismatch")
	}
	for range 5 {
		if e = c.SendDatagram(data[:datagramBytes]); e != nil {
			return "", e
		}
		recv, stop := context.WithTimeout(ctx, 600*time.Millisecond)
		packet, e := c.ReceiveDatagram(recv)
		stop()
		if errors.Is(e, context.DeadlineExceeded) && ctx.Err() == nil {
			continue
		}
		if e != nil {
			return "", e
		}
		if !bytes.Equal(packet, data[:datagramBytes]) {
			return "", errors.New("datagram content mismatch")
		}
		ack, e := c.OpenStreamSync(ctx)
		if e != nil {
			return "", e
		}
		ack.SetDeadline(deadline)
		if _, e = ack.Write([]byte{1}); e != nil {
			return "", e
		}
		if e = ack.Close(); e != nil {
			return "", e
		}
		b := make([]byte, 1)
		if _, e = io.ReadFull(ack, b); e != nil || b[0] != 1 {
			return "", errors.New("no peer receipt")
		}
		return fmt.Sprintf("PASS fcp/1 device=%x stream=%d datagram=%d", k[:6], len(got), len(packet)), nil
	}
	return "", errors.New("datagram timed out")
}
