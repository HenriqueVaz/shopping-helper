package httpapi_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/app/apptest"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/httpapi"
)

// Handler tests run on in-memory fakes; e2e_test.go covers the same routes against Postgres.

func fakeServer(t *testing.T) (*apptest.Store, http.Handler, *bytes.Buffer) {
	t.Helper()
	f := apptest.New()
	a := app.NewShopping(f, f)
	a.Now = func() time.Time { return time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC) }
	var logs bytes.Buffer
	web := t.TempDir()
	if err := os.WriteFile(filepath.Join(web, "index.html"), []byte("<h1>hi</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &httpapi.Server{App: a, WebDir: web, Log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	return f, s.Routes(), &logs
}

func do(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("bad json %q", rec.Body.String())
	}
	return m
}

func TestRoutesHappyPath(t *testing.T) {
	f, h, logs := fakeServer(t)
	price, regular, unitPrice, ends := domain.Dec(89, 100), domain.Dec(105, 100), domain.Dec(89, 100), time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	l := "l"
	f.Products[1] = domain.Product{ID: 1, StoreID: "auchan", Name: "Leite", Unit: &l, Latest: &domain.Price{
		Price: &price, RegularPrice: &regular, UnitPrice: &unitPrice, Unit: &l, OnPromo: true, PromoEnds: &ends, Available: true}}
	f.Products[2] = domain.Product{ID: 2, StoreID: "lidl", Name: "Leite Lidl"}
	done := time.Date(2026, 12, 6, 11, 0, 0, 0, time.UTC)
	f.Runs = []domain.RunStatus{{StoreID: "lidl", Kind: "prices", StartedAt: done, FinishedAt: &done, OK: 3}}

	cases := []struct {
		method, path, body string
		status             int
		contains           string
	}{
		{"GET", "/api/health", "", 200, `"scrapers_healthy":true`},
		{"GET", "/api/stores", "", 200, `"id":"auchan"`},
		{"GET", "/api/products?q=leite&limit=5", "", 200, `"promo_ends":"2026-12-09T00:00:00Z"`},
		{"GET", "/api/products/1?days=7", "", 200, `"history":[]`},
		{"POST", "/api/items", `{"name":"Leite","product_ids":[1]}`, 201, `"cheapest":{"product":{"id":1`},
		{"GET", "/api/items", "", 200, `"compare_by":"unit_price"`},
		{"GET", "/api/basket", "", 200, `"stores":[{"store_id":"auchan","total":0.89`},
		{"PATCH", "/api/items/1", `{"quantity":2}`, 200, `"quantity":2`},
		{"POST", "/api/items/1/products", `{"product_id":2}`, 200, `"id":2`},
		{"DELETE", "/api/items/1/products/2", "", 204, ""},
		{"POST", "/api/items/1/exclusions", `{"product_id":1}`, 200, `"excluded":1`},
		{"DELETE", "/api/items/1/exclusions", "", 200, `"excluded":0`},
		{"POST", "/api/items/1/manual-prices", `{"store_id":"lidl","price":1.2,"quantity":1,"unit":"l"}`, 200, `"name":"Leite"`},
		{"GET", "/api/items/1/suggestions", "", 200, `[]`},
		{"POST", "/api/items/bulk", `{"text":"Arroz\nleite"}`, 201, `{"created":[2]}`},
		{"GET", "/api/basket", "", 200, `"best_mix":0`},
		{"GET", "/api/promotions?scope=all&store=auchan&limit=3", "", 200, `"on_promo":true`},
		{"DELETE", "/api/items/2", "", 204, ""},
		{"GET", "/", "", 200, "<h1>hi</h1>"},
	}
	for _, c := range cases {
		rec := do(h, c.method, c.path, c.body)
		if rec.Code != c.status || !strings.Contains(rec.Body.String(), c.contains) {
			t.Errorf("%s %s: %d %s", c.method, c.path, rec.Code, rec.Body.String())
		}
	}
	if f.LastPromo != (app.PromoFilter{UserID: httpapi.DefaultUserID, StoreID: "auchan", Limit: 3}) {
		t.Errorf("promo filter = %+v", f.LastPromo)
	}
	if !strings.Contains(logs.String(), "path=/api/health") {
		t.Errorf("requests are not logged: %s", logs.String())
	}
}

func TestBadRequests(t *testing.T) {
	_, h, _ := fakeServer(t)
	cases := []struct{ method, path, body, msg string }{
		{"GET", "/api/products/abc", "", "invalid id"},
		{"GET", "/api/items/0/suggestions", "", "invalid id"},
		{"PATCH", "/api/items/x", `{}`, "invalid id"},
		{"DELETE", "/api/items/-1", "", "invalid id"},
		{"POST", "/api/items/x/products", `{}`, "invalid id"},
		{"DELETE", "/api/items/x/products/1", "", "invalid id"},
		{"DELETE", "/api/items/1/products/x", "", "invalid pid"},
		{"POST", "/api/items/x/manual-prices", `{}`, "invalid id"},
		{"POST", "/api/items/x/exclusions", `{}`, "invalid id"},
		{"DELETE", "/api/items/x/exclusions", "", "invalid id"},
		{"POST", "/api/items", `{"nam":"x"}`, `invalid JSON: json: unknown field "nam"`},
		{"PATCH", "/api/items/1", `{`, "invalid JSON: unexpected EOF"},
		{"POST", "/api/items/1/products", `[]`, "invalid JSON"},
		{"POST", "/api/items/1/manual-prices", `x`, "invalid JSON"},
		{"POST", "/api/items/1/manual-prices", `{"store_id":"lidl","price":1e2}`, "invalid JSON: invalid number 1e2"},
		{"POST", "/api/items/1/manual-prices", `{"store_id":"lidl","price":null}`, "price must be between 0 and 10000"},
		{"POST", "/api/items/1/exclusions", `x`, "invalid JSON"},
		{"POST", "/api/items/bulk", `x`, "invalid JSON"},
		{"POST", "/api/items", `{"name":""}`, "name cannot be empty"},
		{"POST", "/api/items/1/products", `{"product_id":0}`, "product_id is required"},
	}
	for _, c := range cases {
		rec := do(h, c.method, c.path, c.body)
		if rec.Code != 400 || !strings.Contains(decode(t, rec)["error"].(string), c.msg) {
			t.Errorf("%s %s: %d %s", c.method, c.path, rec.Code, rec.Body.String())
		}
	}
}

func TestNotFoundAndInternalErrors(t *testing.T) {
	f, h, logs := fakeServer(t)
	if rec := do(h, "GET", "/api/products/9", ""); rec.Code != 404 || decode(t, rec)["error"] != "not found" {
		t.Errorf("product: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(h, "DELETE", "/api/items/9", ""); rec.Code != 404 {
		t.Errorf("delete: %d", rec.Code)
	}
	boom := errors.New("connection refused")
	for _, m := range []string{"LatestRuns", "Stores", "SearchProducts", "Items", "Promotions"} {
		f.Fail[m] = boom
	}
	for _, path := range []string{"/api/health", "/api/stores", "/api/products?q=x", "/api/items", "/api/basket", "/api/promotions"} {
		rec := do(h, "GET", path, "")
		if rec.Code != 500 || decode(t, rec)["error"] != "internal error" {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	if !strings.Contains(logs.String(), "connection refused") {
		t.Error("internal errors are not logged")
	}
}

func TestServerWithoutWebDirOrLogger(t *testing.T) {
	f := apptest.New()
	f.Fail["Stores"] = errors.New("down")
	h := (&httpapi.Server{App: app.NewShopping(f, f)}).Routes()
	if rec := do(h, "GET", "/", ""); rec.Code != 404 {
		t.Errorf("no web dir: %d", rec.Code)
	}
	rec := do(h, "GET", "/api/stores", "")
	body, _ := io.ReadAll(rec.Body)
	if rec.Code != 500 || rec.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Errorf("got %d %s", rec.Code, body)
	}
}
