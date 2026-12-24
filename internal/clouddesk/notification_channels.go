package clouddesk

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

// TelegramChannel is an in-process adapter. Never copy credentials into
// notification settings, responses, error text or delivery records.
type TelegramChannel struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Chat    string `json:"-"`
	Topic   int64  `json:"-"`
	Token   string `json:"-"`
}

func TelegramChannels(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, seed []byte, withToken int64) ([]TelegramChannel, error) {
	var state []byte
	if err := db.QueryRow(ctx, "SELECT state FROM cloud_desk WHERE singleton").Scan(&state); err != nil || state == nil {
		return []TelegramChannel{}, err
	}
	box, err := protector(derive(seed, "document"))
	if err != nil {
		return nil, errState
	}
	plain, err := box.Open(nil, nil, state, []byte("cloud_desk/v1"))
	var doc struct {
		Channels []struct {
			ID      int64  `json:"id"`
			Name    string `json:"name"`
			Enabled bool   `json:"enabled"`
			Chat    string `json:"chat_id"`
			Topic   int64  `json:"thread_id"`
			Token   string `json:"token"`
		} `json:"notification_channels"`
	}
	if err != nil || json.Unmarshal(plain, &doc) != nil {
		return nil, errState
	}
	result := []TelegramChannel{}
	for _, v := range doc.Channels {
		c := TelegramChannel{ID: v.ID, Name: v.Name, Enabled: v.Enabled, Chat: v.Chat, Topic: v.Topic}
		if withToken > 0 && v.ID == withToken && v.Enabled {
			// Existing PHP Security adapter stores base64(nonce | tag | ciphertext).
			block, e := aes.NewCipher(derive(seed, "adapters"))
			if e != nil {
				return nil, errState
			}
			g, e := cipher.NewGCM(block)
			if e != nil {
				return nil, errState
			}
			raw, e := base64.StdEncoding.DecodeString(v.Token)
			if e != nil || len(raw) < 28 {
				return nil, errState
			}
			key, e := g.Open(nil, raw[:12], append(raw[28:len(raw):len(raw)], raw[12:28]...), nil)
			if e != nil {
				return nil, errState
			}
			c.Token = string(key)
		}
		result = append(result, c)
	}
	return result, nil
}

// TelegramJobs extracts only queue metadata. Leave message bodies, bot keys,
// webhook IDs, chat IDs and account names inside the existing encrypted store.
type TelegramJob struct {
	ID       int64  `json:"id"`
	Kind     string `json:"kind"`
	Created  int64  `json:"created_at"`
	Started  int64  `json:"started_at"`
	Updated  int64  `json:"updated_at"`
	Attempts int    `json:"attempts"`
	Status   string `json:"status"`
}

func TelegramJobs(sealed, seed []byte) ([]TelegramJob, error) {
	if len(sealed) == 0 {
		return []TelegramJob{}, nil
	}
	box, err := protector(derive(seed, "document"))
	if err != nil {
		return nil, errState
	}
	plain, err := box.Open(nil, nil, sealed, []byte("cloud_desk/v1"))
	var doc struct {
		Jobs []struct {
			TelegramJob
			Source int64  `json:"source_id"`
			Label  string `json:"source_name"`
		} `json:"notification_jobs"`
	}
	if err != nil || json.Unmarshal(plain, &doc) != nil {
		return nil, errState
	}
	jobs := make([]TelegramJob, 0, len(doc.Jobs))
	for _, j := range doc.Jobs {
		switch {
		case j.Source > 0:
			j.Kind = "external"
		case j.Label == "测试消息":
			j.Kind = "test"
		case j.Label == "SSL 证书监控":
			j.Kind = "certificate"
		default:
			j.Kind = "other"
		}
		jobs = append(jobs, j.TelegramJob)
	}
	return jobs, nil
}
