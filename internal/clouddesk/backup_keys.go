package clouddesk

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
)

// BackupKeys is internal only. Never return its result to a console caller.
func BackupKeys(ctx context.Context, db *pgxpool.Pool, seed []byte, id int64) (string, string, string, error) {
	var state []byte
	if e := db.QueryRow(ctx, "SELECT state FROM cloud_desk WHERE singleton").Scan(&state); e != nil {
		return "", "", "", e
	}
	box, e := protector(derive(seed, "document"))
	if e != nil {
		return "", "", "", errState
	}
	doc, e := box.Open(nil, nil, state, []byte("cloud_desk/v1"))
	if e != nil {
		return "", "", "", errState
	}
	var data struct {
		Accounts []struct {
			MonitorAccount
			Credentials map[string]string
		}
	}
	if json.Unmarshal(doc, &data) != nil {
		return "", "", "", errState
	}
	block, e := aes.NewCipher(derive(seed, "adapters"))
	if e != nil {
		return "", "", "", errState
	}
	gcm, e := cipher.NewGCM(block)
	if e != nil {
		return "", "", "", errState
	}
	for _, a := range data.Accounts {
		if a.ID != id || !a.Enabled || a.Provider != "aliyun" && a.Provider != "tencent" {
			continue
		}
		decode := func(s string) string {
			b, e := base64.StdEncoding.DecodeString(s)
			if e != nil || len(b) < 28 {
				return ""
			}
			v, e := gcm.Open(nil, b[:12], append(b[28:], b[12:28]...), nil)
			if e != nil {
				return ""
			}
			return string(v)
		}
		k, v := decode(a.Credentials["key"]), decode(a.Credentials["secret"])
		if k != "" && v != "" {
			return a.Provider, k, v, nil
		}
	}
	return "", "", "", errState
}
