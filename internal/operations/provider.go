// Package operations runs a bounded work queue over the control database.
// It has no end-user sessions or signing keys.
package operations

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"regexp"
	"strings"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var Schema string

var simple = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,62}$")
var external = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_./:-]{0,127}$")
var label = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

func domain(v string) bool {
	if len(v) > 253 || !strings.Contains(v, ".") {
		return false
	}
	for _, part := range strings.Split(v, ".") {
		if !label.MatchString(part) {
			return false
		}
	}
	return true
}
func validValue(v api.ResourceSpec) bool {
	if v.Kind == "dns" || v.Kind == "gtm" || v.Kind == "domain" {
		if !domain(v.Name) {
			return false
		}
	} else if !simple.MatchString(v.Name) {
		return false
	}
	switch v.Kind {
	case "domain":
		return v.Provider == "manual" && simple.MatchString(v.Value)
	case "vpc":
		network, e := netip.ParsePrefix(v.Value)
		return e == nil && network == network.Masked()
	case "security_group", "bucket":
		return simple.MatchString(v.Value)
	case "certificate":
		return domain(v.Value) && v.Expires > 0
	case "host", "dns", "gtm":
		items := strings.Split(v.Value, ",")
		if len(items) > 16 || v.Kind != "gtm" && len(items) > 1 {
			return false
		}
		unique := map[netip.Addr]bool{}
		for _, s := range items {
			a, e := netip.ParseAddr(s)
			if e != nil || a.Zone() != "" || a.String() != s || unique[a.Unmap()] || !a.IsGlobalUnicast() {
				return false
			}
			unique[a.Unmap()] = true
		}
		return true
	}
	return false
}

// Normalize only the simulated catalog price. A submitted lab price is never authoritative.
func Quote(s api.ResourceSpec, lab bool, now int64) (api.ResourceSpec, bool) {
	if !simple.MatchString(s.Account) || !simple.MatchString(s.Region) || !validValue(s) || s.Expires != 0 && (s.Expires <= now || s.Expires > 253402300799) {
		return s, false
	}
	switch s.Provider {
	case "manual":
		return s, external.MatchString(s.External) && s.Monthly >= 0 && s.Monthly <= 1000000000
	case "lab":
		if !lab || s.External != "" {
			return s, false
		}
		s.Monthly = map[string]int64{"host": 6800, "vpc": 0, "security_group": 0, "dns": 500, "gtm": 2100, "certificate": 1000, "bucket": 350}[s.Kind]
		return s, true
	}
	return s, false
}
func Seal(job api.ResourceJob, actor string) string {
	data, _ := json.Marshal([]any{"fcp-resource-1", actor, job.ID, job.Spec, job.Deadline})
	return api.Hash(data)
}
func randomID() string { b := make([]byte, 24); rand.Read(b); return hex.EncodeToString(b) }

type Receipt struct {
	ID      string
	Seal    string
	Monthly int64
}
type Provider interface {
	Create(context.Context, api.ResourceJob) (Receipt, error)
	Lookup(context.Context, string) (Receipt, error)
}

// Only a definitive rejection BEFORE any side effect can be retried as a create.
// Network errors, a missing receipt or an abandoned lease must always use Lookup.
var ErrNotSent = errors.New("provider did not receive request")

// Lab is a local, durable simulation. Its separate transaction is deliberate:
// a provider can commit and lose its response while the control DB still says applying.
type Lab struct{ DB *pgxpool.Pool }

func (l Lab) Create(ctx context.Context, j api.ResourceJob) (Receipt, error) {
	if j.Spec.Provider != "lab" {
		return Receipt{}, ErrNotSent
	}
	_, e := l.DB.Exec(ctx, "INSERT INTO lab_receipts(job,seal,monthly,external_id) VALUES($1,$2,$3,$4) ON CONFLICT(job) DO NOTHING", j.ID, j.Seal, j.Spec.Monthly, "lab-"+randomID())
	if e != nil {
		return Receipt{}, e
	}
	return l.Lookup(ctx, j.ID)
}
func (l Lab) Lookup(ctx context.Context, job string) (Receipt, error) {
	var v Receipt
	e := l.DB.QueryRow(ctx, "SELECT external_id,seal,monthly FROM lab_receipts WHERE job=$1", job).Scan(&v.ID, &v.Seal, &v.Monthly)
	return v, e
}

const Fields = `id,spec,state,seal,deadline,external_id,coalesce(agent_id,''),attempts,reason,revision,updated`

func Job(row pgx.Row) (j api.ResourceJob, e error) {
	e = row.Scan(&j.ID, &j.Spec, &j.State, &j.Seal, &j.Deadline, &j.External, &j.Agent, &j.Attempts, &j.Reason, &j.Revision, &j.Updated)
	return
}
func Event(ctx context.Context, tx pgx.Tx, j api.ResourceJob) error {
	_, e := tx.Exec(ctx, "INSERT INTO resource_events(job,state,at,reason) VALUES($1,$2,$3,$4)", j.ID, j.State, j.Updated, j.Reason)
	return e
}
