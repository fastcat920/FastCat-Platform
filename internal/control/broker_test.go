package control_test

import (
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/operations"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestResourceBroker(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	offers, e := operations.ReadCatalog(`[{"account":"ops","region":"west","kind":"host","monthly":6800}]`)
	must(t, e)
	f.svc.Offers = offers
	var created, checked atomic.Int32
	var saved atomic.Value
	token := strings.Repeat("a", 48)
	h := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "auth", 401)
			return
		}
		if r.Method == "POST" {
			var j api.ResourceJob
			if json.NewDecoder(r.Body).Decode(&j) != nil || j.ID == "" || r.Header.Get("Idempotency-Key") != j.ID || j.Spec.Monthly != 6800 || r.URL.Path != "/v1/resources/"+j.ID {
				t.Error("request")
				w.WriteHeader(400)
				return
			}
			saved.Store(j)
			created.Add(1)
			// A completed billable action whose first response was lost.
			w.WriteHeader(504)
			return
		}
		if saved.Load() == nil {
			t.Error("lookup first")
			w.WriteHeader(404)
			return
		}
		j := saved.Load().(api.ResourceJob)
		if r.Method != "GET" || r.URL.Path != "/v1/resources/"+j.ID {
			t.Error("wrong receipt")
		}
		checked.Add(1)
		json.NewEncoder(w).Encode(map[string]any{"id": j.ID, "external": "provisioned-1", "seal": j.Seal, "monthly": j.Spec.Monthly})
	}))
	defer h.Close()
	broker, e := operations.NewBroker(h.URL, token, offers, h.Client().Transport)
	must(t, e)
	in := api.ResourceRequest{Key: "managed-1", Spec: api.ResourceSpec{Provider: "managed", Account: "ops", Kind: "host", Name: "west-1", Value: "192.0.2.122", Region: "west", Monthly: 1}}
	var job api.ResourceJob
	post := func(path string, body, out any) error {
		return f.admin.Do(ctx, "POST", "/v1/admin/cloud/"+path, body, out)
	}
	wrong := in
	wrong.Spec.Region = "other"
	expect(t, post("preview", wrong, nil) != nil, "undeclared region")
	must(t, post("preview", in, &job))
	expect(t, job.Spec.Monthly == 6800, "trusted submitted price")
	confirm := api.Confirmation{ID: job.ID, Seal: job.Seal, Monthly: 6800}
	must(t, post("confirm", confirm, nil))
	now := time.Now().Unix() + 1
	local := operations.Worker{DB: f.db, Cloud: operations.Lab{DB: f.db}}
	ok, e := local.RunCloud(ctx, now)
	must(t, e)
	expect(t, !ok, "lab handled real work")
	worker := operations.Worker{DB: f.db, Cloud: broker}
	ok, e = worker.RunCloud(ctx, now)
	must(t, e)
	expect(t, ok && created.Load() == 1, "missing create")
	concurrent(t, 4, func() error { _, e := worker.RunCloud(ctx, now+62); return e })
	var state, ext string
	must(t, f.db.QueryRow(ctx, "SELECT state,external_id FROM resource_jobs WHERE id=$1", job.ID).Scan(&state, &ext))
	expect(t, state == "active" && ext == "provisioned-1" && created.Load() == 1 && checked.Load() == 1, "job %s creates %d checks %d", state, created.Load(), checked.Load())
	in.Key = "managed-2"
	in.Spec.Name = "west-2"
	must(t, post("preview", in, &job))
	must(t, post("confirm", api.Confirmation{ID: job.ID, Seal: job.Seal, Monthly: 6800}, nil))
	changed := append(operations.Catalog(nil), offers...)
	changed[0].Monthly = 7200
	worker.Cloud, e = operations.NewBroker(h.URL, token, changed, h.Client().Transport)
	must(t, e)
	ok, e = worker.RunCloud(ctx, now+70)
	must(t, e)
	must(t, f.db.QueryRow(ctx, "SELECT state FROM resource_jobs WHERE id=$1", job.ID).Scan(&state))
	expect(t, state == "review" && ok && created.Load() == 1, "price rise did not stop a creation")
}
