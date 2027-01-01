package terminal

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fastcat.local/platform/sdk/client"
)

func TestPaymentMethodsChoice(t *testing.T) {
	order := strings.Repeat("a", 48)
	path := "/v1/orders/" + order
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + path + "/methods":
			fmt.Fprint(w, `[{"channel":"second","revision":3},{"channel":"first","revision":1}]`)
		case "POST " + path + "/pay":
			body, err := io.ReadAll(r.Body)
			if err != nil || strings.TrimSpace(string(body)) != `{"channel":"second","revision":3}` {
				t.Errorf("unexpected payment payload %s", body)
			}
			fmt.Fprint(w, `{}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer server.Close()
	m := Engine{c: client.Client{Base: server.URL, Token: "customer", Platform: "ios", Key: device{testKey("ios")}}}
	ctx := context.Background()
	prefix := `{"id":"` + order + `"`
	if _, err := m.run(ctx, "paymentMethods", []byte(prefix+"}")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.run(ctx, "pay", []byte(prefix+`,"channel":"second"}`)); err == nil {
		t.Fatal("missing revision accepted")
	}
	if _, err := m.run(ctx, "pay", []byte(prefix+`,"channel":"second","revision":3}`)); err != nil {
		t.Fatal(err)
	}
}
