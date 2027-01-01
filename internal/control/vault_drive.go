package control

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"
)

var driveRevoked = errors.New("Google Drive authorization expired")

func driveAccount(ctx context.Context, access string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "https://www.googleapis.com/drive/v3/about?fields=user(emailAddress)", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var info struct{ User struct{ EmailAddress string } }
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 32768)).Decode(&info) != nil || info.User.EmailAddress == "" {
		return "", bad
	}
	return info.User.EmailAddress, nil
}

func (s *Server) driveAccess(ctx context.Context) (string, []byte, error) {
	var data []byte
	var local bool
	if s.DB.QueryRow(ctx, "SELECT token,local_auth FROM drive_link").Scan(&data, &local) != nil {
		return "", nil, bad
	}
	var aad []byte
	if local {
		aad = []byte("drive-local-v1")
	}
	token, err := s.driveBox().Open(nil, nil, data, aad)
	if err != nil {
		return "", nil, bad
	}
	var access string
	if local {
		access, err = localDriveAccess(ctx, string(token))
	} else {
		d, e := s.driveSettings(ctx)
		if e != nil || !d.enabled() {
			return "", nil, bad
		}
		access, _, err = d.exchange(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {string(token)}})
	}
	// Only Google's explicit rejection of the refresh token invalidates a link.
	if err == nil || errors.Is(err, driveRevoked) {
		expired := err != nil
		if _, e := s.DB.Exec(ctx, "UPDATE drive_link SET expired=$2 WHERE token=$1 AND expired<>$2", data, expired); e != nil {
			return "", nil, e
		}
	}
	return access, data, err
}

func (s *Server) testDrive(q *request) (any, error) {
	ctx, cancel := context.WithTimeout(q, 16*time.Second)
	defer cancel()
	access, data, err := s.driveAccess(ctx)
	if errors.Is(err, driveRevoked) {
		return map[string]string{"status": "expired"}, nil
	}
	if err != nil {
		return map[string]string{"status": "failed"}, nil
	}
	email, err := driveAccount(ctx, access)
	if err != nil {
		return map[string]string{"status": "failed"}, nil
	}
	tag, err := s.DB.Exec(ctx, "UPDATE drive_link SET email=$1 WHERE token=$2", email, data)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() != 1 {
		return nil, conflict
	}
	return map[string]string{"status": "ok", "email": email}, nil
}
