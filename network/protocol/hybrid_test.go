package protocol

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fastcat.local/platform/internal/testenv"
	"github.com/quic-go/quic-go"
	"testing"
	"time"
)

// A transport experiment only. The existing Agent advertises QUIC DATAGRAM
// for probes, which is not permission to carry application UDP.
func TestHybridLab(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cert, roots, e := testenv.Identity("test.invalid")
	if e != nil {
		t.Fatal(e)
	}
	l, stop, e := ListenManaged("127.0.0.1:0", cert)
	if e != nil {
		t.Fatal(e)
	}
	defer stop()
	k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	signer := &testKey{k: k}
	pub, _ := signer.PublicKey()
	server := make(chan *quic.Conn, 1)
	go func() {
		c, err := l.Accept(ctx)
		if err != nil {
			return
		}
		_, err = Accept(ctx, c, func(_ context.Context, g []byte, h [32]byte) (Identity, error) {
			if string(g) != "lab" || h != sha256.Sum256(pub) {
				return Identity{}, ErrRejected
			}
			return Identity{Subject: "lab", Device: "local", Line: "test", Expires: time.Now().Add(time.Minute)}, nil
		})
		if err == nil {
			server <- c
		}
	}()
	c, e := Dial(ctx, l.Addr().String(), "test.invalid", roots, []byte("lab"), signer)
	if e != nil {
		t.Fatal(e)
	}
	defer c.CloseWithError(0, "done")
	var peer *quic.Conn
	select {
	case peer = <-server:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	s, e := c.OpenStreamSync(ctx)
	if e != nil {
		t.Fatal(e)
	}
	deadline, _ := ctx.Deadline()
	s.SetDeadline(deadline)
	var remote *quic.Stream
	for _, tc := range []struct {
		name    string
		enabled bool
		size    int
		loss    bool
	}{
		{"legacy", false, 512, false}, {"realtime", true, 512, false}, {"oversize", true, 4096, false}, {"loss", true, 512, true},
	} {
		dg := tc.enabled && c.ConnectionState().SupportsDatagrams.Remote && tc.size <= 1100
		if dg != (tc.name == "realtime" || tc.loss) {
			t.Fatal(tc.name)
		}
		start := time.Now()
		received := 0
		for i := range 100 {
			want := bytes.Repeat([]byte{byte(i)}, tc.size)
			binary.BigEndian.PutUint32(want, uint32(i))
			var got []byte
			if dg {
				if e = c.SendDatagram(want); e != nil {
					t.Fatal(e)
				}
				got, e = peer.ReceiveDatagram(ctx)
			} else {
				if e = WritePacket(s, want); e != nil {
					t.Fatal(e)
				}
				if remote == nil {
					remote, e = peer.AcceptStream(ctx)
					if e != nil {
						t.Fatal(e)
					}
					remote.SetDeadline(deadline)
				}
				got, e = ReadSizedPacket(remote, make([]byte, 1536))
			}
			if e != nil || !bytes.Equal(got, want) {
				t.Fatal(tc.name, i, e)
			}
			// Simulate a missing reply without resending that message on the stream.
			if tc.loss && i%10 == 0 {
				continue
			}
			if dg {
				if e = peer.SendDatagram(got); e != nil {
					t.Fatal(e)
				}
				got, e = c.ReceiveDatagram(ctx)
			} else {
				if e = WritePacket(remote, got); e != nil {
					t.Fatal(e)
				}
				got, e = ReadSizedPacket(s, make([]byte, 1536))
			}
			if e != nil || !bytes.Equal(got, want) {
				t.Fatal(tc.name, i, e)
			}
			received++
		}
		if tc.loss && received != 90 || !tc.loss && received != 100 {
			t.Fatal(received)
		}
		t.Log(tc.name, received, time.Since(start))
	}
}
