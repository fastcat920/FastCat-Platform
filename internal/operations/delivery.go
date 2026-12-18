package operations

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Delivery interface {
	Send(context.Context, api.Notice) error
}

// Mailbox is an idempotent local delivery target. Polling clients still obtain
// actual message content from the scoped support endpoint.
type Mailbox struct{ DB *pgxpool.Pool }

func (m Mailbox) Send(ctx context.Context, n api.Notice) error {
	_, e := m.DB.Exec(ctx, "INSERT INTO mailbox(notice_id) VALUES($1) ON CONFLICT DO NOTHING", n.ID)
	return e
}

type Webhook struct {
	url    string
	key    []byte
	client http.Client
}

func NewWebhook(address string, key []byte, transport http.RoundTripper) (*Webhook, error) {
	u, e := url.Parse(address)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.ContainsAny(address, "#\\\r\n\t ") || len(key) != 32 {
		return nil, errors.New("invalid webhook settings")
	}
	return &Webhook{address, bytes.Clone(key), http.Client{Timeout: 6 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (h *Webhook) Send(ctx context.Context, n api.Notice) error {
	body, e := json.Marshal(n)
	if e != nil {
		return e
	}
	r, e := http.NewRequestWithContext(ctx, http.MethodPost, h.url, bytes.NewReader(body))
	if e != nil {
		return e
	}
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, h.key)
	fmt.Fprintf(mac, "FastCat notice v1\n%s\n", timestamp)
	mac.Write(body)
	r.Header.Set("X-FCP-Time", timestamp)
	r.Header.Set("X-FCP-Signature", hex.EncodeToString(mac.Sum(nil)))
	r.Header.Set("Idempotency-Key", n.ID)
	r.Header.Set("Content-Type", "application/json")
	resp, e := h.client.Do(r)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return errors.New("notification not accepted")
	}
	return nil
}

// Notify claims a single row without holding a connection while doing network I/O.
// A worker dying after delivery can cause a replay with the same Idempotency-Key.
func (w Worker) Notify(ctx context.Context, now int64) (bool, error) {
	if w.Delivery == nil {
		return false, nil
	}
	lease := randomID()
	var n api.Notice
	var tries int
	e := w.DB.QueryRow(ctx, `WITH candidate AS (
 SELECT id FROM notices WHERE retry_at<=$1 AND state IN ('queued','sending') ORDER BY retry_at,created,id FOR UPDATE SKIP LOCKED LIMIT 1)
 UPDATE notices AS n SET attempts=attempts+1,state='sending',lease=$2,retry_at=$3 FROM candidate c WHERE c.id=n.id
 RETURNING n.id,n.topic,n.ref,n.audience,n.created,n.attempts`, now, lease, now+30).Scan(&n.ID, &n.Topic, &n.Ref, &n.Audience, &n.Created, &tries)
	if errors.Is(e, pgx.ErrNoRows) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	c, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	state, at := "sent", int64(0)
	if e = w.Delivery.Send(c, n); e != nil {
		state = "queued"
		at = now + (5 << min(tries-1, 6))
		if tries >= 6 {
			state = "failed"
			at = 0
		}
	}
	tag, e := w.DB.Exec(ctx, `UPDATE notices SET state=$1,retry_at=$2,lease=NULL WHERE id=$3 AND lease=$4`, state, at, n.ID, lease)
	if e == nil && tag.RowsAffected() != 1 {
		e = ErrLease
	}
	return true, e
}

func Budget(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	n, e := strconv.ParseInt(s, 10, 64)
	if e != nil || n < 0 || n > 1000000000000 {
		return 0, errors.New("monthly budget must be nonnegative CNY cents")
	}
	return n, nil
}
