package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"golang.org/x/term"
)

// The private key is generated for one command and never serialized.
type operatorKey struct{ key *ecdsa.PrivateKey }

func (s operatorKey) PublicKey() ([]byte, error) { return x509.MarshalPKIXPublicKey(&s.key.PublicKey) }
func (s operatorKey) Sign(message []byte) ([]byte, error) {
	d := sha256.Sum256(message)
	return ecdsa.SignASN1(rand.Reader, s.key, d[:])
}

func operatorPassword(f *os.File) ([]byte, error) {
	if term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(os.Stderr, "员工密码 ")
		secret, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(os.Stderr)
		return secret, err
	}
	meta, err := f.Stat()
	if err != nil || meta.Mode().IsRegular() && meta.Mode().Perm()&0077 != 0 {
		return nil, errors.New("use a private credential file or pipe")
	}
	raw, e := io.ReadAll(io.LimitReader(f, 75))
	if e != nil {
		return nil, e
	}
	if n := len(raw); n > 0 && raw[n-1] == '\n' {
		raw = raw[:n-1]
		if len(raw) > 0 && raw[len(raw)-1] == '\r' {
			raw = raw[:len(raw)-1]
		}
	}
	return raw, nil
}

func operator(ctx context.Context, admin client.Client, email string, input *os.File) (client.Client, func(), error) {
	email = strings.TrimSpace(email)
	if email == "" {
		if len(admin.Token) < 32 {
			return client.Client{}, nil, errors.New("set FCP_STAFF to the operator email")
		}
		return admin, func() {}, nil
	}
	// A failed staff login must not silently fall back to a bootstrap token.
	if admin.Token != "" {
		return client.Client{}, nil, errors.New("unset FCP_ADMIN before staff login")
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return client.Client{}, nil, err
	}
	admin.Key = operatorKey{k}
	der, err := admin.Key.PublicKey()
	if err != nil {
		return client.Client{}, nil, err
	}
	secret, err := operatorPassword(input)
	if err != nil {
		return client.Client{}, nil, err
	}
	defer clear(secret)
	if len(secret) < 12 || len(secret) > 72 || strings.ContainsAny(string(secret), "\r\n") {
		return client.Client{}, nil, errors.New("invalid staff password format")
	}
	var session api.StaffAuth
	if err = admin.Do(ctx, "POST", "/v1/staff/login", api.Login{Name: "FastCat CLI", Email: email, Password: string(secret), Public: der}, &session); err != nil {
		return client.Client{}, nil, err
	}
	if session.Token == "" || !session.Staff.Enabled {
		return client.Client{}, nil, errors.New("incomplete staff session")
	}
	admin.Token = session.Token
	closeSession := func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if admin.Do(cleanup, "POST", "/v1/admin/logout", nil, nil) != nil {
			fmt.Fprintln(os.Stderr, "Staff session cleanup not confirmed. The temporary key was not saved.")
		}
	}
	return admin, closeSession, nil
}
