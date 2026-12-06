package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/adapters/postgres"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/adapters/postgres/pgtest"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/httpapi"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

// End-to-end tests through the router against a real Postgres (skipped without DATABASE_URL).
func setup(t *testing.T) (*postgres.DB, http.Handler) {
	t.Helper()
	db := pgtest.DB(t)
	pgtest.Exec(t, db, `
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
	return db, (&httpapi.Server{App: app.NewShopping(db, db)}).Routes()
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

type product struct {
	ID      int64  `json:"id"`
	StoreID string `json:"store_id"`
	Name    string `json:"name"`
	Manual  bool   `json:"manual"`
}

type comparison struct {
	Item struct {
		ID       int64     `json:"id"`
		Name     string    `json:"name"`
		Products []product `json:"products"`
		Excluded int       `json:"excluded"`
	} `json:"item"`
	Cheapest *struct {
		Product product `json:"product"`
		Compare float64 `json:"compare"`
	} `json:"cheapest"`
	CompareBy string `json:"compare_by"`
	Unit      string `json:"unit"`
	ByStore   []struct {
		StoreID      string  `json:"store_id"`
		Total        float64 `json:"total"`
		Matches      int     `json:"matches"`
		Alternatives []any   `json:"alternatives"`
	} `json:"by_store"`
}

func TestShoppingListItems(t *testing.T) {
	db, h := setup(t)
	ctx := context.Background()
	_, err := db.Pool.Exec(ctx, `
		INSERT INTO products (store_id, store_sku, url, name, quantity, unit, category) VALUES
		 ('continente', '10', 'https://c/10', 'Tomate chucha continente', 1, 'kg', 'Frutas e Legumes'),
		 ('continente', '11', 'https://c/11', 'Tomate frito guloso', 0.3, 'kg', 'Mercearia'),
		 ('auchan',     '12', 'https://www.auchan.pt/pt/produtos-frescos/frutas-e-legumes/tomate-kg/12.html', 'Tomate kg', 1, 'kg', NULL),
		 ('auchan',     '13', 'https://www.auchan.pt/pt/produtos-frescos/frutas-e-legumes/tomate-cherry-250g/13.html', 'Tomate cherry 250g', 0.25, 'kg', NULL),
		 ('pingodoce',  '14', 'https://p/14', 'Tomates nossa fruta e legumes', 1, 'kg', 'Legumes'),
		 ('auchan',     '15', 'https://www.auchan.pt/pt/beleza-e-higiene/x/creme-tomate-15.html', 'Mascara de tomate', 0.1, 'kg', NULL),
		 ('continente', '16', 'https://c/16', 'Brocolos continente', 0.5, 'kg', 'Legumes'),
		 ('continente', '17', 'https://c/17', 'Molho napolitano com tomate', 0.4, 'kg', 'Mercearia');
		INSERT INTO prices (product_id, price, unit_price, unit)
		SELECT id, v.price, v.up, 'kg' FROM products p JOIN (VALUES
		 ('10', 2.49, 2.49), ('11', 0.99, 3.30), ('12', 1.99, 1.99), ('13', 1.29, 5.16), ('14', 2.19, 2.19), ('15', 3.00, 30.0), ('16', 1.20, 2.40), ('17', 0.50, 1.25)
		) v(sku, price, up) ON v.sku = p.store_sku AND p.id > 4;
	`)
	if err != nil {
		t.Fatal(err)
	}

	var created struct {
		Created []int64 `json:"created"`
	}
	code := call(t, h, "POST", "/api/items/bulk", map[string]any{"text": "* Tomate\n- broculos\n\n tomate \n"}, &created)
	if code != 201 || len(created.Created) != 2 {
		t.Fatalf("bulk: %d %+v", code, created)
	}
	tomate, broc := created.Created[0], created.Created[1]

	var cs []comparison
	call(t, h, "GET", "/api/items", nil, &cs)
	byName := map[string]comparison{}
	for _, c := range cs {
		byName[c.Item.Name] = c
	}
	tc := byName["Tomate"]
	// matches every tomato product except the beauty mask and the sauce (tomato isn't its head word);
	// plural "Tomates" matches too
	if len(tc.Item.Products) != 5 {
		t.Fatalf("tomate matches: %+v", tc.Item.Products)
	}
	if tc.CompareBy != "unit_price" || tc.Unit != "kg" || tc.Cheapest.Product.StoreID != "auchan" || tc.Cheapest.Compare != 1.99 {
		t.Fatalf("tomate cheapest: %+v", tc)
	}
	if len(tc.ByStore) != 3 || tc.ByStore[1].StoreID != "pingodoce" || tc.ByStore[2].StoreID != "continente" || tc.ByStore[2].Matches != 2 {
		t.Fatalf("tomate by store: %+v", tc.ByStore)
	}
	// "broculos" is a misspelling: no match until the query lists the right spelling
	if len(byName["broculos"].Item.Products) != 0 {
		t.Fatalf("broculos should not match yet: %+v", byName["broculos"].Item.Products)
	}

	var one comparison
	if code := call(t, h, "PATCH", "/api/items/"+itoa(broc), map[string]any{"query": "brocolos, broculos", "name": "Brócolos"}, &one); code != 200 {
		t.Fatalf("patch: %d", code)
	}
	if one.Cheapest == nil || one.Cheapest.Product.Name != "Brocolos continente" {
		t.Fatalf("brocolos after query edit: %+v", one)
	}

	// refine tomate: exclude cherry by query, reject the auchan one by hand
	call(t, h, "PATCH", "/api/items/"+itoa(tomate), map[string]any{"query": "tomate -cherry"}, &one)
	if len(one.Item.Products) != 4 {
		t.Fatalf("tomate -cherry: %+v", one.Item.Products)
	}
	var auchanID int64
	for _, p := range one.Item.Products {
		if p.StoreID == "auchan" {
			auchanID = p.ID
		}
	}
	call(t, h, "POST", "/api/items/"+itoa(tomate)+"/exclusions", map[string]any{"product_id": auchanID}, &one)
	if one.Item.Excluded != 1 || one.Cheapest.Product.StoreID != "pingodoce" {
		t.Fatalf("after exclusion: %+v", one)
	}
	call(t, h, "DELETE", "/api/items/"+itoa(tomate)+"/exclusions", nil, &one)
	if one.Item.Excluded != 0 || one.Cheapest.Product.StoreID != "auchan" {
		t.Fatalf("after clearing exclusions: %+v", one)
	}

	if code := call(t, h, "PATCH", "/api/items/"+itoa(tomate), map[string]any{"unit": "g"}, nil); code != 400 {
		t.Fatalf("bad unit accepted: %d", code)
	}

	var basket struct {
		BestMix float64 `json:"best_mix"`
		Stores  []struct {
			StoreID  string `json:"store_id"`
			Cheapest int    `json:"cheapest"`
		} `json:"stores"`
	}
	call(t, h, "GET", "/api/basket", nil, &basket)
	if basket.BestMix != 1.99+1.20 || basket.Stores[0].Cheapest != 1 {
		t.Fatalf("basket: %+v", basket)
	}

	var health struct {
		OK bool `json:"ok"`
	}
	if code := call(t, h, "GET", "/api/health", nil, &health); code != 200 || !health.OK {
		t.Fatalf("health: %d", code)
	}
	var found []product
	if code := call(t, h, "GET", "/api/products?q=leite%20mimosa", nil, &found); code != 200 || len(found) != 2 {
		t.Fatalf("search: %d %+v", code, found)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestManualPrices(t *testing.T) {
	db, h := setup(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO products (store_id, store_sku, url, name, quantity, unit) VALUES
		 ('auchan', '20', 'https://a/20', 'Tomate rama kg', 1, 'kg');
		INSERT INTO prices (product_id, price, unit_price, unit)
		SELECT id, 2.49, 2.49, 'kg' FROM products WHERE store_sku = '20';
		INSERT INTO items (user_id, name, unit) VALUES (1, 'Tomate', 'kg'), (1, 'Tomate cherry', 'kg');
		SELECT refresh_all_item_matches();
	`); err != nil {
		t.Fatal(err)
	}
	var items []comparison
	call(t, h, "GET", "/api/items", nil, &items)
	var tomate, cherry int64
	for _, c := range items {
		switch c.Item.Name {
		case "Tomate":
			tomate = c.Item.ID
		case "Tomate cherry":
			cherry = c.Item.ID
		}
	}

	var c comparison
	// loose tomatoes seen at Continente for 1.99/kg
	if code := call(t, h, "POST", "/api/items/"+itoa(tomate)+"/manual-prices",
		map[string]any{"store_id": "continente", "price": 1.99, "unit": "kg", "per_unit": true}, &c); code != 200 {
		t.Fatalf("manual price: %d", code)
	}
	if c.Cheapest == nil || c.Cheapest.Product.StoreID != "continente" || !c.Cheapest.Product.Manual || c.Cheapest.Compare != 1.99 {
		t.Fatalf("cheapest after manual price: %+v", c.Cheapest)
	}
	if c.Cheapest.Product.Name != "Tomate" || len(c.ByStore) != 2 {
		t.Fatalf("manual product: %+v / %+v", c.Cheapest.Product, c.ByStore)
	}
	// a pack: 500 g for 1.30 -> 2.60/kg; replaces the earlier price for the same store
	call(t, h, "POST", "/api/items/"+itoa(tomate)+"/manual-prices",
		map[string]any{"store_id": "continente", "name": "Tomate 500g", "price": 1.30, "quantity": 0.5, "unit": "kg"}, &c)
	if c.Cheapest.Product.StoreID != "auchan" || c.ByStore[1].StoreID != "continente" || len(c.Item.Products) != 2 {
		t.Fatalf("after second manual price: %+v", c)
	}
	// manual products never match other items by name
	var other comparison
	call(t, h, "GET", "/api/items", nil, &items)
	for _, x := range items {
		if x.Item.ID == cherry {
			other = x
		}
	}
	for _, p := range other.Item.Products {
		if p.Manual {
			t.Fatalf("manual product leaked into another item: %+v", p)
		}
	}
	// "not this" on a manual price removes it
	var manualID int64
	for _, p := range c.Item.Products {
		if p.Manual {
			manualID = p.ID
		}
	}
	call(t, h, "POST", "/api/items/"+itoa(tomate)+"/exclusions", map[string]any{"product_id": manualID}, &c)
	if len(c.Item.Products) != 1 || c.Item.Products[0].Manual {
		t.Fatalf("manual price not removed: %+v", c.Item.Products)
	}

	for _, bad := range []map[string]any{
		{"store_id": "nope", "price": 1},
		{"store_id": "continente", "price": 0},
		{"store_id": "continente", "price": 1, "per_unit": true},
		{"store_id": "continente", "price": 1, "quantity": 0.5, "unit": "g"},
	} {
		if code := call(t, h, "POST", "/api/items/"+itoa(tomate)+"/manual-prices", bad, nil); code != 400 {
			t.Fatalf("%v: got %d", bad, code)
		}
	}
}
