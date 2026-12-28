// Package protocol authenticates a FastCat connection before any application
// traffic. The TLS stack handles encryption; the device private key stays with
// the OS. Grant validation belongs to the control plane.
package protocol

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/quic-go/quic-go"
)

const (
	ALPN          = "fcp/1"
	StreamLimit   = 64
	exporterLabel = "EXPORTER-FastCat-Device-v1"
	maxGrant      = 4096
	authTimeout   = 6 * time.Second
)

var (
	ErrRejected = errors.New("device authorization rejected")
	ErrFrame    = errors.New("invalid authentication frame")
)

// Signer returns a P-256 key as PKIX DER and ECDSA/SHA-256 signatures as DER.
// Signing the message (not a prehashed value) also works with Android Keystore.
type Signer interface {
	PublicKey() ([]byte, error)
	Sign(message []byte) ([]byte, error)
}

type Identity struct {
	Subject, Device, Line string
	Expires               time.Time
}

type VerifyGrant func(context.Context, []byte, [32]byte) (Identity, error)

func config() *quic.Config {
	return &quic.Config{HandshakeIdleTimeout: 5 * time.Second, MaxIdleTimeout: 45 * time.Second,
		MaxIncomingStreams: StreamLimit, MaxIncomingUniStreams: -1, EnableDatagrams: true, Allow0RTT: false,
		MaxStreamReceiveWindow: 1 << 20, MaxConnectionReceiveWindow: 8 << 20}
}

func Listen(addr string, cert tls.Certificate) (*quic.Listener, error) {
	if len(cert.Certificate) == 0 || cert.PrivateKey == nil {
		return nil, errors.New("server certificate required")
	}
	return quic.ListenAddr(addr, &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{ALPN}, MinVersion: tls.VersionTLS13}, config())
}

// ListenManaged returns a synchronous release function. Closing only the
// listener can leave QUIC draining paths holding the port across a restart.
func ListenManaged(addr string, cert tls.Certificate) (*quic.Listener, func(), error) {
	if len(cert.Certificate) == 0 || cert.PrivateKey == nil {
		return nil, nil, ErrFrame
	}
	pc, e := net.ListenPacket("udp", addr)
	if e != nil {
		return nil, nil, e
	}
	tr := &quic.Transport{Conn: pc}
	closeTransport := func() { _ = tr.Close(); _ = pc.Close() }
	l, e := tr.Listen(&tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{ALPN}, MinVersion: tls.VersionTLS13}, config())
	if e != nil {
		closeTransport()
		return nil, nil, e
	}
	return l, closeTransport, nil
}

func message(c *quic.Conn, grant, pub []byte) ([]byte, error) {
	state := c.ConnectionState()
	if !state.TLS.HandshakeComplete || state.TLS.NegotiatedProtocol != ALPN || state.Used0RTT || !state.SupportsDatagrams.Remote {
		return nil, ErrRejected
	}
	g, k := sha256.Sum256(grant), sha256.Sum256(pub)
	binding, err := state.TLS.ExportKeyingMaterial(exporterLabel, append(g[:], k[:]...), 32)
	if err != nil {
		return nil, err
	}
	return append([]byte("FastCat device proof v1\x00"), binding...), nil
}

func put(w io.Writer, data []byte, limit int) error {
	if len(data) == 0 || len(data) > limit {
		return ErrFrame
	}
	var size [2]byte
	binary.BigEndian.PutUint16(size[:], uint16(len(data)))
	if _, err := w.Write(size[:]); err != nil {
		return err
	}
	_, err := w.Write(data)
	return err
}

func get(r io.Reader, limit int) ([]byte, error) {
	var size [2]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(size[:]))
	if n == 0 || n > limit {
		return nil, ErrFrame
	}
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}

func bound(ctx context.Context, s *quic.Stream) func() {
	deadline := time.Now().Add(authTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	s.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { s.CancelRead(1); s.CancelWrite(1) })
	return func() { stop() }
}

// Dial requires normal certificate validation, using the supplied trust roots
// or the system trust store. It never sends a grant as 0-RTT data.
type diagnosticKey struct{}

// ObserveDial attaches an optional, concurrency-safe timing observer. It never
// receives endpoints, tokens or device identities.
func ObserveDial(ctx context.Context, fn func(string, time.Duration, error)) context.Context {
	return context.WithValue(ctx, diagnosticKey{}, fn)
}
func recordStage(ctx context.Context, name string, start time.Time, err error) {
	if fn, _ := ctx.Value(diagnosticKey{}).(func(string, time.Duration, error)); fn != nil {
		fn(name, time.Since(start), err)
	}
}

func Dial(ctx context.Context, addr, serverName string, roots *x509.CertPool, grant []byte, signer Signer) (*quic.Conn, error) {
	if ctx == nil || serverName == "" || signer == nil || len(grant) == 0 || len(grant) > maxGrant {
		return nil, ErrFrame
	}
	pub, err := signer.PublicKey()
	if err != nil {
		return nil, fmt.Errorf("device key: %w", err)
	}
	start := time.Now()
	c, err := DialPeer(ctx, addr, serverName, roots, nil)
	recordStage(ctx, "transport", start, err)
	if err != nil {
		return nil, fmt.Errorf("secure dial: %w", err)
	}
	start = time.Now()
	err = authenticate(ctx, c, grant, pub, signer)
	recordStage(ctx, "deviceProof", start, err)
	if err != nil {
		c.CloseWithError(1, "authentication failed")
		return nil, err
	}
	return c, nil
}

func authenticate(ctx context.Context, c *quic.Conn, grant, pub []byte, signer Signer) error {
	msg, err := message(c, grant, pub)
	if err != nil {
		return err
	}
	sig, err := signer.Sign(msg)
	if err != nil {
		return fmt.Errorf("sign: %w", err)
	}
	s, err := c.OpenStreamSync(ctx)
	if err != nil {
		return err
	}
	defer bound(ctx, s)()
	if err = put(s, grant, maxGrant); err != nil {
		return err
	}
	if err = put(s, pub, 128); err != nil {
		return err
	}
	if err = put(s, sig, 80); err != nil {
		return err
	}
	if err = s.Close(); err != nil {
		return err
	}
	var ack [1]byte
	if _, err := io.ReadFull(s, ack[:]); err != nil || ack[0] != 1 {
		return ErrRejected
	}
	return nil
}

// Accept authenticates stream zero. Callers must not dispatch traffic until
// this returns successfully. The caller owns the authorized connection.
func Accept(ctx context.Context, c *quic.Conn, verify VerifyGrant) (id Identity, err error) {
	defer func() {
		if err != nil {
			c.CloseWithError(1, "authentication failed")
		}
	}()
	if verify == nil {
		return id, ErrRejected
	}
	ctx, cancel := context.WithTimeout(ctx, authTimeout)
	defer cancel()
	s, err := c.AcceptStream(ctx)
	if err != nil {
		return id, err
	}
	if s.StreamID() != 0 {
		return id, ErrFrame
	}
	defer bound(ctx, s)()
	grant, err := get(s, maxGrant)
	if err != nil {
		return id, err
	}
	pub, err := get(s, 128)
	if err != nil {
		return id, err
	}
	sig, err := get(s, 80)
	if err != nil {
		return id, err
	}
	var trailing [1]byte
	if n, e := s.Read(trailing[:]); n != 0 || e != io.EOF {
		return id, ErrFrame
	}
	key, err := x509.ParsePKIXPublicKey(pub)
	if err != nil {
		return id, ErrRejected
	}
	ec, ok := key.(*ecdsa.PublicKey)
	if !ok || ec.Curve != elliptic.P256() {
		return id, ErrRejected
	}
	msg, err := message(c, grant, pub)
	if err != nil {
		return id, err
	}
	digest := sha256.Sum256(msg)
	if !ecdsa.VerifyASN1(ec, digest[:], sig) {
		return id, ErrRejected
	}
	id, err = verify(ctx, grant, sha256.Sum256(pub))
	if err != nil || id.Device == "" || id.Line == "" || id.Subject == "" || !id.Expires.After(time.Now()) {
		return Identity{}, ErrRejected
	}
	if _, err = s.Write([]byte{1}); err != nil {
		return Identity{}, err
	}
	return id, s.Close()
}
