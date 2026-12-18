package operations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/strictjson"
)

// The API only knows the permitted products and prices. The worker alone
// has the broker identity. No provider credentials enter the database.
type Catalog []api.CloudOffer

var ErrCatalog = errors.New("invalid managed catalog")
var ErrReceipt = errors.New("unconfirmed resource receipt")

func ReadCatalog(raw string) (Catalog, error) {
	if raw == "" {
		return nil, nil
	}
	var c Catalog
	if strictjson.Decode([]byte(raw), &c, 65536) != nil || !c.valid() {
		return nil, ErrCatalog
	}
	return c, nil
}
func (c Catalog) valid() bool {
	if len(c) == 0 || len(c) > 512 {
		return false
	}
	seen := map[[3]string]bool{}
	for _, o := range c {
		switch o.Kind {
		case "host", "vpc", "security_group", "bucket", "certificate", "dns", "gtm":
		default:
			return false
		}
		k := [3]string{o.Account, o.Region, o.Kind}
		if seen[k] || !simple.MatchString(o.Account) || !simple.MatchString(o.Region) || o.Monthly < 0 || o.Monthly > 1000000000 {
			return false
		}
		seen[k] = true
	}
	return true
}
func (c Catalog) Quote(spec api.ResourceSpec, lab bool, now int64) (api.ResourceSpec, bool) {
	if spec.Provider != "managed" {
		return Quote(spec, lab, now)
	}
	if lab || spec.External != "" || !validValue(spec) || spec.Expires != 0 && (spec.Expires <= now || spec.Expires > 253402300799) {
		return spec, false
	}
	for _, offer := range c {
		if offer.Account == spec.Account && offer.Region == spec.Region && offer.Kind == spec.Kind {
			spec.Monthly = offer.Monthly
			return spec, true
		}
	}
	return spec, false
}

type Broker struct {
	base, token string
	catalog     Catalog
	client      http.Client
}

var jobID = regexp.MustCompile("^[a-f0-9]{48}$")

func NewBroker(base, token string, c Catalog, transport http.RoundTripper) (*Broker, error) {
	u, e := url.Parse(base)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" ||
		len(token) < 32 || len(token) > 256 || strings.ContainsAny(token, " \t\r\n") || !c.valid() {
		return nil, ErrCatalog
	}
	return &Broker{base: strings.TrimRight(u.String(), "/"), token: token, catalog: append(Catalog(nil), c...), client: http.Client{
		Transport: transport, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}
func (b *Broker) Create(ctx context.Context, j api.ResourceJob) (Receipt, error) {
	now := time.Now().Unix()
	quote, ok := b.catalog.Quote(j.Spec, false, now)
	if !ok || j.Spec.Provider != "managed" || quote != j.Spec || j.Deadline <= now || len(j.Seal) != 64 || !jobID.MatchString(j.ID) || j.State != "applying" {
		return Receipt{}, ErrReceipt
	}
	body, e := json.Marshal(struct {
		ID       string           `json:"id"`
		Spec     api.ResourceSpec `json:"spec"`
		Deadline int64            `json:"deadline"`
		Seal     string           `json:"seal"`
	}{j.ID, j.Spec, j.Deadline, j.Seal})
	if e != nil {
		return Receipt{}, ErrReceipt
	}
	return b.request(ctx, j.ID, http.MethodPost, body)
}
func (b *Broker) Lookup(ctx context.Context, id string) (Receipt, error) {
	if !jobID.MatchString(id) {
		return Receipt{}, ErrReceipt
	}
	return b.request(ctx, id, http.MethodGet, nil)
}
func (b *Broker) request(ctx context.Context, id, method string, data []byte) (Receipt, error) {
	// The operation ID is stable across timeouts. An ambiguous POST is never
	// repeated. The broker must enforce the supplied price ceiling and deadline.
	r, e := http.NewRequestWithContext(ctx, method, b.base+"/v1/resources/"+id, bytes.NewReader(data))
	if e != nil {
		return Receipt{}, ErrReceipt
	}
	r.Header.Set("Authorization", "Bearer "+b.token)
	r.Header.Set("Accept", "application/json")
	if method == http.MethodPost {
		r.Header.Set("Idempotency-Key", id)
		r.Header.Set("Content-Type", "application/json")
		// Do not let net/http replay an idempotent write on a reused connection.
		r.GetBody = nil
	}
	res, e := b.client.Do(r)
	if e != nil {
		return Receipt{}, ErrReceipt
	}
	defer res.Body.Close()
	if res.StatusCode != 200 && res.StatusCode != 201 {
		return Receipt{}, ErrReceipt
	}
	raw, e := io.ReadAll(io.LimitReader(res.Body, 8193))
	var v struct {
		ID       string `json:"id"`
		External string `json:"external"`
		Seal     string `json:"seal"`
		Monthly  int64  `json:"monthly"`
	}
	if e != nil || strictjson.Decode(raw, &v, 8192) != nil || v.ID != id || !external.MatchString(v.External) || len(v.Seal) != 64 || v.Monthly < 0 {
		return Receipt{}, ErrReceipt
	}
	return Receipt{ID: v.External, Seal: v.Seal, Monthly: v.Monthly}, nil
}
