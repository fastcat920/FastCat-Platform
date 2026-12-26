package control

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

func (s *Server) QueueMailForTest(ctx context.Context) error { return s.queueReminders(ctx) }

func TestMailTransport(t *testing.T) {
	cert := httptest.NewTLSServer(nil)
	defer cert.Close()
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	for _, mode := range []string{"ssl", "tls"} {
		t.Run(mode, func(t *testing.T) {
			c := mailConfig{Host: "127.0.0.1", Port: 465, Encryption: mode, Username: "test", From: "sender@example.org", Name: "FastCat", Template: "fastcat"}
			to, b, e := c.render("id", VerificationMessage{Recipient: "receiver@example.org", Code: "123456", Purpose: "register"})
			if e != nil {
				t.Fatal(e)
			}
			decoded, e := base64.StdEncoding.DecodeString(strings.SplitN(string(b), "\r\n\r\n", 2)[1])
			if e != nil || !strings.Contains(string(decoded), "123456") {
				t.Fatal("missing code")
			}
			ln, e := net.Listen("tcp", "127.0.0.1:0")
			if e != nil {
				t.Fatal(e)
			}
			defer ln.Close()
			done := make(chan error, 1)
			go func() {
				raw, e := ln.Accept()
				if e != nil {
					done <- e
					return
				}
				defer raw.Close()
				raw.SetDeadline(time.Now().Add(4 * time.Second))
				var conn net.Conn = raw
				if mode == "ssl" {
					conn = tls.Server(raw, cert.TLS)
				}
				r := textproto.NewReader(bufio.NewReader(conn))
				send := func(v string) { fmt.Fprint(conn, v+"\r\n") }
				check := func(prefix string) bool {
					v, e := r.ReadLine()
					if e != nil || !strings.HasPrefix(v, prefix) {
						done <- fmt.Errorf("expected %s, err %v", prefix, e)
						return false
					}
					return true
				}
				send("220 local")
				if !check("EHLO") {
					return
				}
				if mode == "tls" {
					send("250-local\r\n250 STARTTLS")
					if !check("STARTTLS") {
						return
					}
					send("220 ready")
					conn = tls.Server(raw, cert.TLS)
					r = textproto.NewReader(bufio.NewReader(conn))
					if !check("EHLO") {
						return
					}
				}
				send("250-local\r\n250 AUTH PLAIN")
				if !check("AUTH PLAIN ") {
					return
				}
				send("235 accepted")
				if !check("MAIL FROM:<sender@example.org>") {
					return
				}
				send("250 ok")
				if !check("RCPT TO:<receiver@example.org>") {
					return
				}
				send("250 ok")
				if !check("DATA") {
					return
				}
				send("354 send")
				body, e := io.ReadAll(r.DotReader())
				if e != nil || !strings.Contains(string(body), "Message-ID:") {
					done <- bad
					return
				}
				send("250 received")
				if !check("QUIT") {
					return
				}
				send("221 bye")
				done <- nil
			}()
			conn, e := net.Dial("tcp", ln.Addr().String())
			if e != nil {
				t.Fatal(e)
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(4 * time.Second))
			if e = c.transmit(conn, &tls.Config{ServerName: c.Host, RootCAs: roots, MinVersion: tls.VersionTLS12}, "fake", to, b); e != nil {
				t.Fatal(e)
			}
			if e = <-done; e != nil {
				t.Fatal(e)
			}
		})
	}
}

func (s *Server) DispatchMemberForTest(ctx context.Context) error {
	return s.dispatchMemberMessage(ctx)
}
