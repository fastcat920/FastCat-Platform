package clouddesk

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// A short authenticated envelope lets us reject unauthenticated Internet
// traffic without spawning PHP or decrypting the cloud settings. The adapter
// still checks the current secret and enabled flag inside the enqueue flow.
func hookTag(secret []byte, source, key string) []byte {
	m := hmac.New(sha256.New, derive(secret, "aliyun-webhook"))
	m.Write([]byte(source + "/" + key))
	return m.Sum(nil)
}

func HookPath(secret []byte, in, result json.RawMessage) (string, error) {
	var req struct {
		ID int64 `json:"id"`
	}
	var key string
	if json.Unmarshal(in, &req) != nil || req.ID < 1 || json.Unmarshal(result, &key) != nil || len(key) != 64 {
		return "", errProtocol
	}
	id := strconv.FormatInt(req.ID, 10)
	return "/v1/hooks/aliyun/" + id + "?key=" + key + "." + hex.EncodeToString(hookTag(secret, id, key)), nil
}

func ValidHook(secret []byte, id, token string) bool {
	if len(id) > 19 || len(token) != 129 || len(secret) < 32 {
		return false
	}
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 || strconv.FormatInt(n, 10) != id {
		return false
	}
	key, sig, ok := strings.Cut(token, ".")
	if !ok || len(key) != 64 {
		return false
	}
	tag, err := hex.DecodeString(sig)
	return err == nil && hmac.Equal(tag, hookTag(secret, id, key))
}

// Only this entry point can call notify.webhook. It is deliberately absent
// from the authenticated admin action list.
func EnqueueHook(ctx context.Context, db *pgxpool.Pool, secret []byte, id, token, raw string, isJSON bool) (json.RawMessage, error) {
	if !ValidHook(secret, id, token) {
		return nil, &Fault{Status: 404, Message: "回调地址无效"}
	}
	input, err := json.Marshal(map[string]any{"id": id, "key": token[:64], "body": raw, "json": isJSON})
	if err != nil {
		return nil, err
	}
	return execute(ctx, db, secret, "ali-hook", "notify.webhook", input)
}
