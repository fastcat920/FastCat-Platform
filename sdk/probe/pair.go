package probe

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/lab"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/sdk/client"
	"fmt"
	"github.com/quic-go/quic-go"
	"io"
	"net/http"
	"time"
)

// Pair exercises the public API and an allowlisted TCP echo through the exit.
func Pair(config, role string, key DeviceKey) string {
	if key == nil || (role != "Android" && role != "iOS") {
		return "FAIL pair arguments"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	p, roots, e := lab.DecodePair(config)
	if e != nil {
		return "FAIL pair fixture"
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}
	defer transport.CloseIdleConnections()
	c := client.Client{Base: p.Base, Key: signer{key}, HTTP: &http.Client{Transport: transport, Timeout: 6 * time.Second}}
	if _, e = c.Login(ctx, p.Email, p.Password, role); e != nil {
		return "FAIL login " + e.Error()
	}
	var nw api.Network
	if e = c.Do(ctx, "GET", "/v1/client/network", nil, &nw); e != nil || len(nw.Lines) != 1 {
		return "FAIL network"
	}
	conn, e := c.Connect(ctx, nw.Lines[0], roots)
	if e != nil {
		return "FAIL connect " + e.Error()
	}
	defer conn.CloseWithError(0, "complete")
	if e = exchange(ctx, conn, p.Target); e != nil {
		return "FAIL first echo " + e.Error()
	}
	if role == "Android" {
		select {
		case <-ctx.Done():
			return "FAIL timeout waiting for revoke"
		case <-conn.Context().Done():
		}
		var app *quic.ApplicationError
		if !errors.As(context.Cause(conn.Context()), &app) || !app.Remote || app.ErrorCode != 3 {
			return "FAIL unexpected disconnect"
		}
		if e = c.Do(ctx, "GET", "/v1/account", nil, nil); !errors.Is(e, api.Error{Code: "unauthorized"}) {
			return "FAIL revoked session"
		}
		return "PASS Android TCP=1024 revoked connection+API"
	}
	wait := time.NewTicker(350 * time.Millisecond)
	defer wait.Stop()
	for {
		select {
		case <-ctx.Done():
			return "FAIL waiting for Android"
		case <-wait.C:
		}
		var list []api.Device
		if e = c.Do(ctx, "GET", "/v1/devices", nil, &list); e != nil {
			return "FAIL list " + e.Error()
		}
		var account api.Account
		if e = c.Do(ctx, "GET", "/v1/account", nil, &account); e != nil {
			return "FAIL account " + e.Error()
		}
		// Both clients must already have transferred exactly 512 bytes each way.
		if len(list) != 2 || account.Used != 2048 {
			continue
		}
		for _, d := range list {
			if !d.Current && d.Name == "Android" {
				if e = c.Do(ctx, "DELETE", "/v1/devices/"+d.ID, nil, nil); e != nil {
					return "FAIL revoke " + e.Error()
				}
				select {
				case <-ctx.Done():
					return "FAIL revoked"
				case <-time.After(time.Second):
				}
				if e = exchange(ctx, conn, p.Target); e != nil {
					return "FAIL survivor " + e.Error()
				}
				for range 30 {
					<-wait.C
					if c.Do(ctx, "GET", "/v1/account", nil, &account) == nil && account.Used == 3072 {
						return fmt.Sprintf("PASS iOS TCP=2048 survivor account=%d", account.Used)
					}
				}
				return "FAIL final balance"
			}
		}
	}
}
func exchange(ctx context.Context, conn *quic.Conn, target string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	stream, e := protocol.Open(ctx, conn, "tcp", target)
	if e != nil {
		return e
	}
	defer stream.CancelRead(0)
	defer stream.Close()
	stream.SetDeadline(time.Now().Add(4 * time.Second))
	b := make([]byte, 512)
	rand.Read(b)
	if _, e = stream.Write(b); e != nil {
		return e
	}
	buf := make([]byte, len(b))
	if _, e = io.ReadFull(stream, buf); e != nil {
		return e
	}
	if !bytes.Equal(buf, b) {
		return errors.New("payload mismatch")
	}
	return nil
}
