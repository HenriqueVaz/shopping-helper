package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/store"
)

// Integration tests need a Postgres: DATABASE_URL=postgres://... go test ./...
func setup(t *testing.T) (*store.DB, http.Handler) {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	db, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx, "../../../db/migrations"); err != nil {
		t.Fatal(err)
	}
	_, err = db.Pool.Exec(ctx, `
		TRUNCATE products, prices, items, item_products, scrape_runs RESTART IDENTITY CASCADE;
		INSERT INTO products (store_id, store_sku, url, name, brand, ean, quantity, unit) VALUES
		 ('continente', '1', 'https://c/1', 'Leite Meio Gordo Mimosa', 'Mimosa', '5601', 1, 'l'),
		 ('auchan',     '2', 'https://a/2', 'Leite Meio-Gordo Mimosa 1 L', 'Mimosa', '5601', 1, 'l'),
		 ('pingodoce',  '3', 'https://p/3', 'Leite Meio Gordo Pingo Doce', 'Pingo Doce', NULL, 1, 'l'),
		 ('continente', '4', 'https://c/4', 'Bolacha Maria', 'Cuetara', '8434', 0.8, 'kg');
		INSERT INTO prices (product_id, price, regular_price, unit_price, unit, on_promo, promo_label) VALUES
		 (1, 0.95, NULL, 0.95, 'l', false, NULL),
		 (2, 0.89, 1.05, 0.89, 'l', true, '-15%'),
		 (3, 0.79, NULL, 0.79, 'l', false, NULL),
		 (4, 1.20, 1.60, 1.50, 'kg', true, '-25%');
		INSERT INTO scrape_runs (store_id, kind, finished_at, ok_count, error_count) VALUES ('continente', 'prices', now(), 10, 0);
	`)
	if err != nil {
		t.Fatal(err)
	}
	return db, (&Server{DB: db}).Routes()
}

func call(t *testing.T, h http.Handler, method, path string, body any, out any) int {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, &buf))
	if out != nil && rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("%s %s: bad json %q", method, path, rec.Body.String())
		}
	}
	return rec.Code
}

func TestFlow(t *testing.T) {
	_, h := setup(t)

	var found []store.Product
	if code := call(t, h, "GET", "/api/products?q=leite%20mimosa", nil, &found); code != 200 || len(found) != 2 {
		t.Fatalf("search: %d %+v", code, found)
	}
	// accent-insensitive, all words required
	if call(t, h, "GET", "/api/products?q=bolacha%20maria", nil, &found); len(found) != 1 || found[0].ID != 4 {
		t.Fatalf("search bolacha: %+v", found)
	}

	var created struct {
		Item     store.Item `json:"item"`
		Cheapest *struct {
			Product store.Product `json:"product"`
		} `json:"cheapest"`
	}
	code := call(t, h, "POST", "/api/items", map[string]any{"name": "Leite 1L", "quantity": 6, "product_ids": []int{1}}, &created)
	if code != 201 || created.Item.ID == 0 || created.Cheapest.Product.ID != 1 {
		t.Fatalf("create: %d %+v", code, created)
	}
	id := created.Item.ID

	var sugg []store.Product
	call(t, h, "GET", "/api/items/1/suggestions", nil, &sugg)
	if len(sugg) < 2 || sugg[0].ID != 2 || sugg[0].MatchedBy != "barcode" {
		t.Fatalf("suggestions: %+v", sugg)
	}
	hasPD := false
	for _, s := range sugg {
		if s.ID == 3 {
			hasPD = true
		}
	}
	if !hasPD {
		t.Fatalf("expected Pingo Doce equivalent by name: %+v", sugg)
	}

	for _, pid := range []int64{2, 3} {
		if code := call(t, h, "POST", "/api/items/1/products", map[string]any{"product_id": pid}, nil); code != 200 {
			t.Fatalf("link %d: %d", pid, code)
		}
	}

	var items []struct {
		Cheapest struct {
			Product store.Product `json:"product"`
		} `json:"cheapest"`
		ByStore []struct {
			StoreID string  `json:"store_id"`
			Total   float64 `json:"total"`
		} `json:"by_store"`
	}
	call(t, h, "GET", "/api/items", nil, &items)
	if len(items) != 1 || items[0].Cheapest.Product.StoreID != "pingodoce" || len(items[0].ByStore) != 3 {
		t.Fatalf("items: %+v", items)
	}
	if items[0].ByStore[0].Total != 4.74 {
		t.Fatalf("pingo doce total for 6 = %v", items[0].ByStore[0].Total)
	}

	var promos []store.Product
	call(t, h, "GET", "/api/promotions", nil, &promos)
	if len(promos) != 1 || promos[0].ID != 2 {
		t.Fatalf("favourite promos: %+v", promos)
	}
	call(t, h, "GET", "/api/promotions?scope=all", nil, &promos)
	if len(promos) != 2 || promos[0].ID != 4 {
		t.Fatalf("all promos: %+v", promos)
	}

	var basket struct {
		BestMix float64 `json:"best_mix"`
	}
	call(t, h, "GET", "/api/basket", nil, &basket)
	if basket.BestMix != 4.74 {
		t.Fatalf("basket: %+v", basket)
	}

	if code := call(t, h, "PATCH", "/api/items/1", map[string]any{"preference": "nope"}, nil); code != 400 {
		t.Fatalf("bad preference accepted: %d", code)
	}
	if code := call(t, h, "DELETE", "/api/items/1/products/3", nil, nil); code != 204 {
		t.Fatalf("unlink: %d", code)
	}
	if code := call(t, h, "DELETE", "/api/items/999", nil, nil); code != 404 {
		t.Fatalf("delete missing: %d", code)
	}
	if code := call(t, h, "DELETE", "/api/items/1", nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	_ = id

	var detail struct {
		History []store.Price `json:"history"`
	}
	if code := call(t, h, "GET", "/api/products/2", nil, &detail); code != 200 || len(detail.History) != 1 {
		t.Fatalf("product detail: %d %+v", code, detail)
	}
	var health struct {
		OK bool `json:"ok"`
	}
	if code := call(t, h, "GET", "/api/health", nil, &health); code != 200 || !health.OK {
		t.Fatalf("health: %d", code)
	}
}
