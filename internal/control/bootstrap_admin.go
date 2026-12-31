package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fastcat.local/platform/sdk/remote"
	"github.com/jackc/pgx/v5"
)

type publicBootstrap struct {
	OSS remote.Bootstrap `json:"oss"`
}

func (s *Server) bootstrapCandidate(raw []byte) (*remote.Bootstrap, error) {
	var file publicBootstrap
	if len(raw) > 32768 || remote.Decode(raw, &file) != nil {
		return nil, bad
	}
	probe := &Server{Key: s.Key, CA: s.CA, PaymentKey: s.PaymentKey}
	if probe.ConfigurePublic(file.OSS) != nil {
		return nil, bad
	}
	if pub, e := remote.ParseDesktopKey(s.DesktopUpdateKey); e == nil && bytes.Equal(pub, file.OSS.PublicKey) {
		return nil, bad
	}
	if cfg := s.discoveryConfig.Load(); cfg != nil && bytes.Equal(cfg.PublicKey, file.OSS.PublicKey) {
		return nil, bad
	}
	return probe.distribution.Load(), nil
}

// Called after configuring all platform trust roots, before serving requests.
func (s *Server) RestoreBootstrap(ctx context.Context) error {
	var raw []byte
	err := s.DB.QueryRow(ctx, "SELECT document FROM panel_bootstrap WHERE singleton").Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	b, err := s.bootstrapCandidate(raw)
	if err != nil {
		return err
	}
	s.distribution.Store(b)
	return nil
}

const bootstrapLocked = "SELECT EXISTS(SELECT FROM release_history) OR EXISTS(SELECT FROM panel_bootstrap)"

func (s *Server) bootstrapDesk(q *request) (any, error) {
	if q.staff.Role != "manager" {
		return nil, bad
	}
	if q.r.Method == "GET" {
		var locked bool
		if err := s.DB.QueryRow(q, bootstrapLocked).Scan(&locked); err != nil {
			return nil, err
		}
		doc := ""
		if b := s.distribution.Load(); b != nil {
			raw, err := json.MarshalIndent(publicBootstrap{*b}, "", "  ")
			if err != nil {
				return nil, err
			}
			doc = string(raw)
		}
		return map[string]any{"document": doc, "can_import": s.BootstrapSetup && !locked}, nil
	}
	var in struct {
		Document string `json:"document"`
	}
	if !s.BootstrapSetup || q.decode(&in) != nil {
		return nil, bad
	}
	b, err := s.bootstrapCandidate([]byte(in.Document))
	if err != nil {
		return nil, bad
	}
	raw, err := json.Marshal(publicBootstrap{*b})
	if err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, e := tx.Exec(q, "SELECT pg_advisory_xact_lock(62381114)"); e != nil {
			return e
		}
		var locked bool
		if e := tx.QueryRow(q, bootstrapLocked).Scan(&locked); e != nil {
			return e
		}
		if locked {
			return conflict
		}
		_, e := tx.Exec(q, "INSERT INTO panel_bootstrap(singleton,document) VALUES(true,$1)", raw)
		return e
	})
	if err != nil {
		return nil, err
	}
	s.distribution.Store(b)
	return map[string]bool{"imported": true}, nil
}
