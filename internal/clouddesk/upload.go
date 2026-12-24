package clouddesk

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Keep each signed request below the existing reverse proxy body limit.
// Never expose a staging URL. Parts are bound to one staff session and expire.
const (
	ChunkSize = 512 << 10
	MaxParts  = 40
)

var uploadID = regexp.MustCompile("^[0-9a-f]{32}$")
var errUpload = &Fault{Status: 422, Message: "文件分片不完整或已过期，请重新上传"}

type Part struct {
	ID      string `json:"upload_id"`
	Index   int    `json:"part"`
	Content []byte `json:"data"`
}

func binding(token, id string, index int) []byte {
	return []byte(fmt.Sprintf("fcp.upload.v1/%s/%s/%d", token, id, index))
}
func Stage(ctx context.Context, db *pgxpool.Pool, secret []byte, token string, part Part) error {
	if !uploadID.MatchString(part.ID) || part.Index < 0 || part.Index >= MaxParts || len(part.Content) > ChunkSize {
		return errUpload
	}
	box, err := protector(derive(secret, "upload"))
	if err != nil {
		return err
	}
	data := box.Seal(nil, nil, part.Content, binding(token, part.ID, part.Index))
	now := time.Now().Unix()
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fcp/parts/' || $1::text,0))`, token); err != nil {
			return err
		}
		var count int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM cloud_desk_parts WHERE owner=$1 AND expires>$2`, token, now).Scan(&count); err != nil {
			return err
		}
		if count >= MaxParts*2 {
			return &Fault{Status: 429, Message: "上传文件过多，请完成上传或稍后重试"}
		}
		_, err := tx.Exec(ctx, `INSERT INTO cloud_desk_parts(owner,upload,part,data,expires)
    VALUES($1,$2,$3,$4,$5)
    ON CONFLICT(owner,upload,part) DO UPDATE SET data=excluded.data, expires=excluded.expires`,
			token, part.ID, part.Index, data, now+1200)
		return err
	})
}

func Assemble(ctx context.Context, db *pgxpool.Pool, secret []byte, token string, raw json.RawMessage) (json.RawMessage, error) {
	var in struct {
		ID        string `json:"upload_id"`
		Size      int    `json:"size"`
		Confirmed bool   `json:"confirmed"`
	}
	if json.Unmarshal(raw, &in) != nil || !in.Confirmed || !uploadID.MatchString(in.ID) || in.Size < 0 || in.Size > ChunkSize*MaxParts {
		return nil, errUpload
	}
	box, err := protector(derive(secret, "upload"))
	if err != nil {
		return nil, err
	}
	var data []byte
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `WITH parts AS (
   DELETE FROM cloud_desk_parts WHERE owner=$1 AND upload=$2 AND expires>$3 RETURNING part,data)
   SELECT part,data FROM parts ORDER BY part`, token, in.ID, time.Now().Unix())
		if err != nil {
			return err
		}
		defer rows.Close()
		i := 0
		for rows.Next() {
			var index int
			var encrypted []byte
			if err := rows.Scan(&index, &encrypted); err != nil {
				return err
			}
			if index != i || index >= MaxParts || len(data) != index*ChunkSize {
				return errUpload
			}
			part, err := box.Open(nil, nil, encrypted, binding(token, in.ID, index))
			if err != nil || len(part) > ChunkSize {
				return errUpload
			}
			data = append(data, part...)
			i++
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if i != max(1, (in.Size+ChunkSize-1)/ChunkSize) || len(data) != in.Size {
			return errUpload
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var request map[string]json.RawMessage
	if json.Unmarshal(raw, &request) != nil {
		return nil, errUpload
	}
	request["content_base64"], err = json.Marshal(append([]byte{}, data...))
	if err != nil {
		return nil, err
	}
	return json.Marshal(request)
}
