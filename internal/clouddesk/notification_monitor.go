package clouddesk

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Expose only the metadata needed for selecting monitors. Never expose a
// provider error, record body, credentials or internal cloud request to a notification.
type MonitorAccount struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Enabled  bool   `json:"enabled"`
}
type MonitoredCertificate struct {
	ID      int64  `json:"id"`
	Domain  string `json:"domain"`
	Channel int64  `json:"channel_id"`
	Checked int64  `json:"checked_at"`
	Expires int64  `json:"expires"`
	Failed  bool   `json:"-"`
}

func Monitors(ctx context.Context, db *pgxpool.Pool, seed []byte) ([]MonitorAccount, []MonitoredCertificate, error) {
	var state []byte
	if err := db.QueryRow(ctx, "SELECT state FROM cloud_desk WHERE singleton").Scan(&state); err != nil || state == nil {
		return []MonitorAccount{}, nil, err
	}
	box, err := protector(derive(seed, "document"))
	if err != nil {
		return nil, nil, errState
	}
	plain, err := box.Open(nil, nil, state, []byte("cloud_desk/v1"))
	if err != nil {
		return nil, nil, errState
	}
	var doc struct {
		Accounts []MonitorAccount `json:"accounts"`
		Certs    []struct {
			MonitoredCertificate
			Failure string `json:"error"`
		} `json:"certificates"`
	}
	doc.Accounts = []MonitorAccount{}
	if json.Unmarshal(plain, &doc) != nil {
		return nil, nil, errState
	}
	out := make([]MonitoredCertificate, len(doc.Certs))
	for i, row := range doc.Certs {
		out[i] = row.MonitoredCertificate
		out[i].Failed = row.Failure != ""
	}
	return doc.Accounts, out, nil
}
