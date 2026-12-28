package terminal

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"github.com/quic-go/quic-go"
	"io"
	"net"
	"net/http/httptest"
	"testing"
	"time"
)

func TestToolDoQ(t *testing.T) {
	for _, endpoint := range []string{"quic://dns.example.org", "udp://1.1.1.1", "tcp://1.1.1.1:53"} {
		if _, err := parseResolver(endpoint, false); err != nil {
			t.Fatal(endpoint, err)
		}
	}
	for _, endpoint := range []string{"quic://dns.example.org/extra", "udp://127.0.0.1", "quic://[::1]", "tcp://localhost"} {
		if _, err := parseResolver(endpoint, false); err == nil {
			t.Fatal(endpoint)
		}
	}
	ts := httptest.NewTLSServer(nil)
	defer ts.Close()
	roots := x509.NewCertPool()
	roots.AddCert(ts.Certificate())
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	client, server := net.Pipe()
	defer server.Close()
	peer := server.RemoteAddr()
	transport := quic.Transport{Conn: resolverPackets{server, peer}}
	defer transport.Close()
	listener, err := transport.Listen(&tls.Config{Certificates: ts.TLS.Certificates, NextProtos: []string{"doq"}}, &quic.Config{DisablePathMTUDiscovery: true})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	local, bridge := net.Pipe()
	defer local.Close()
	local.SetDeadline(time.Now().Add(4 * time.Second))
	go serveDoQ(ctx, bridge, client, &tls.Config{RootCAs: roots, ServerName: "example.com", NextProtos: []string{"doq"}})
	query := "\x00\x0c\x11\x22abcdefghij"
	go func() { _, _ = local.Write([]byte(query)) }()
	c, err := listener.Accept(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := c.AcceptStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stream.SetDeadline(time.Now().Add(4 * time.Second))
	msg, err := io.ReadAll(stream)
	if err != nil || string(msg) != "\x00\x0c\x00\x00abcdefghij" {
		t.Fatal(msg, err)
	}
	if _, err = stream.Write(msg); err != nil {
		t.Fatal(err)
	}
	if err = stream.Close(); err != nil {
		t.Fatal(err)
	}
	reply, err := io.ReadAll(local)
	if err != nil || string(reply) != query {
		t.Fatal(reply, err)
	}
}
