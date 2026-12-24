package control

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/mobilepush"
)

//go:embed push.sql
var pushSchema string

func (s *Server) pushRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/push", s.wrap(s.listPush, "admin"))
	m.HandleFunc("POST /v1/admin/push/{id}/save", s.wrap(s.savePush, "admin"))
	m.HandleFunc("POST /v1/admin/push/{id}/reset", s.wrap(s.resetPush, "admin"))
	m.HandleFunc("POST /v1/admin/push/{id}/test", s.wrap(s.testPush, "admin"))
	for prefix, scope := range map[string]string{"/v1/support/push/": "chat", "/v1/admin/support/push/": "admin"} {
		m.HandleFunc("GET "+prefix+"status", s.wrap(s.pushStatus, scope))
		m.HandleFunc("POST "+prefix+"register", s.wrap(s.registerPush, scope))
		m.HandleFunc("POST "+prefix+"presence", s.wrap(s.presencePush, scope))
		m.HandleFunc("POST "+prefix+"unregister", s.wrap(s.unregisterPush, scope))
	}
}

func (s *Server) proxyCipher() cipher.AEAD {
	return s.credentialCipher("FastCat native egress credentials v1")
}
func (s *Server) pushCipher() cipher.AEAD {
	return s.credentialCipher("FastCat mobile push credentials v1")
}
func (s *Server) credentialCipher(label string) cipher.AEAD {
	mac := hmac.New(sha256.New, s.Key.Seed())
	mac.Write([]byte(label))
	block, _ := aes.NewCipher(mac.Sum(nil))
	aead, _ := cipher.NewGCMWithRandomNonce(block)
	return aead
}

// This is the only representation sent to the admin console, including after saves.
type pushView struct {
	Channel       string              `json:"channel"`
	Source        string              `json:"source"`
	Enabled       bool                `json:"enabled"`
	HasCredential bool                `json:"has_credential"`
	Configured    bool                `json:"configured"`
	Decryptable   bool                `json:"decryptable"`
	Config        mobilepush.Metadata `json:"config"`
	Revision      int64               `json:"revision"`
	Updated       int64               `json:"updated"`
	TestedAt      int64               `json:"tested_at"`
	TestCode      string              `json:"test_code"`
}

func (s *Server) pushChannel(ctx context.Context, channel string) (pushView, mobilepush.Config, error) {
	v := pushView{Channel: channel, Source: "environment"}
	var c mobilepush.Config
	if !mobilepush.Valid(channel) {
		return v, c, bad
	}
	var overridden bool
	var sealed []byte
	err := s.DB.QueryRow(ctx, `SELECT revision,overridden,enabled,sealed,updated,tested_at,test_code
 FROM push_channels WHERE channel=$1`, channel).Scan(&v.Revision, &overridden, &v.Enabled, &sealed, &v.Updated, &v.TestedAt, &v.TestCode)
	if err != nil {
		return v, c, err
	}
	if overridden {
		v.Source = "database"
		if len(sealed) > 0 {
			var raw []byte
			raw, err = s.pushCipher().Open(nil, nil, sealed, []byte("channel/"+channel))
			if err == nil {
				err = json.Unmarshal(raw, &c)
			}
		}
	} else {
		c, err = mobilepush.Environment(channel)
	}
	v.Decryptable = err == nil
	v.HasCredential = c.Credential != "" || err != nil
	v.Configured = v.Enabled && v.Decryptable && c.Credential != ""
	v.Config = c.Metadata
	return v, c, nil
}

func (s *Server) listPush(q *request) (any, error) {
	views := make([]pushView, 0, 3)
	for _, channel := range []string{mobilepush.StaffAPNs, mobilepush.UserAPNs, mobilepush.UserFCM} {
		v, _, e := s.pushChannel(q, channel)
		if e != nil {
			return nil, e
		}
		views = append(views, v)
	}
	return views, nil
}

func (s *Server) savePush(q *request) (any, error) {
	var in struct {
		Revision   *int64              `json:"revision"`
		Enabled    *bool               `json:"enabled"`
		Config     mobilepush.Metadata `json:"config"`
		Credential string              `json:"credential"`
	}
	if q.decode(&in) != nil || in.Enabled == nil || in.Revision == nil {
		return nil, bad
	}
	ch := q.r.PathValue("id")
	old, previous, err := s.pushChannel(q, ch)
	if err != nil {
		return nil, err
	}
	if old.Revision != *in.Revision {
		return nil, conflict
	}
	var sealed []byte
	if in.Credential == "" && old.Source == "database" {
		if !old.Decryptable {
			return nil, api.Error{Code: "push_unreadable"}
		}
		in.Credential = previous.Credential
		if in.Config == (mobilepush.Metadata{}) {
			in.Config = old.Config
		}
	}
	if in.Credential != "" {
		c, e := mobilepush.Normalize(ch, in.Config, in.Credential)
		if errors.Is(e, mobilepush.ErrMetadata) {
			return nil, api.Error{Code: "push_application"}
		}
		if e != nil {
			return nil, api.Error{Code: "push_key"}
		}
		raw, e := json.Marshal(c)
		if e != nil {
			return nil, e
		}
		sealed = s.pushCipher().Seal(nil, nil, raw, []byte("channel/"+ch))
	} else if *in.Enabled {
		return nil, api.Error{Code: "push_missing"}
	}
	return s.writePush(q, ch, *in.Revision, true, *in.Enabled, sealed)
}

func (s *Server) resetPush(q *request) (any, error) {
	var in struct {
		Revision  *int64 `json:"revision"`
		Confirmed bool   `json:"confirmed"`
	}
	ch := q.r.PathValue("id")
	if !mobilepush.Valid(ch) || q.decode(&in) != nil || in.Revision == nil || !in.Confirmed {
		return nil, bad
	}
	return s.writePush(q, ch, *in.Revision, false, true, nil)
}

func (s *Server) writePush(q *request, ch string, revision int64, override, enabled bool, sealed []byte) (any, error) {
	tag, e := s.DB.Exec(q, `UPDATE push_channels SET revision=revision+1,overridden=$3,enabled=$4,sealed=$5,updated=$6,
 testing_until=0,tested_at=0,test_code='' WHERE channel=$1 AND revision=$2`, ch, revision, override, enabled, sealed, time.Now().Unix())
	if e != nil {
		return nil, e
	}
	if tag.RowsAffected() != 1 {
		return nil, conflict
	}
	v, _, e := s.pushChannel(q, ch)
	return v, e
}

func (s *Server) testPush(q *request) (any, error) {
	var in struct {
		Revision *int64 `json:"revision"`
	}
	if q.decode(&in) != nil || in.Revision == nil {
		return nil, bad
	}
	ch := q.r.PathValue("id")
	v, c, e := s.pushChannel(q, ch)
	if e != nil {
		return nil, e
	}
	if v.Revision != *in.Revision {
		return nil, conflict
	}
	if !v.Configured {
		return nil, api.Error{Code: "push_disabled"}
	}
	if !s.throttle(q.r, "push-test:"+q.staff.ID, 5) {
		return nil, api.Error{Code: "retry_later"}
	}
	now := time.Now().Unix()
	tag, e := s.DB.Exec(q, `UPDATE push_channels SET testing_until=$3+30::bigint WHERE channel=$1 AND revision=$2 AND testing_until<=$3`, ch, v.Revision, now)
	if e != nil {
		return nil, e
	}
	if tag.RowsAffected() != 1 {
		return nil, conflict
	}
	result := s.Push.Probe(q, ch, c)
	v.TestedAt = time.Now().Unix()
	v.TestCode = result.Code
	// Never attach an in-flight probe to a replacement credential.
	tag, e = s.DB.Exec(q, `UPDATE push_channels SET tested_at=$3,test_code=$4,testing_until=0 WHERE channel=$1 AND revision=$2 AND testing_until=$5`, ch, v.Revision, v.TestedAt, result.Code, now+30)
	if e != nil {
		return nil, e
	}
	if tag.RowsAffected() != 1 {
		return nil, conflict
	}
	return v, nil
}
