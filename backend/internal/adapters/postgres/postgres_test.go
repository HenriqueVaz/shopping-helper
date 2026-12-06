package postgres_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/adapters/postgres"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/adapters/postgres/pgtest"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
)

// Integration tests: each test gets its own migrated database (skipped without DATABASE_URL).

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

var ctx = context.Background()

const user int64 = 1

func ptr[T any](v T) *T { return &v }

// seed: two milks with the same barcode in two stores, a third milk, and biscuits on promotion.
func seed(t *testing.T) *postgres.DB {
	t.Helper()
	db := pgtest.DB(t)
	pgtest.Exec(t, db, `
		INSERT INTO products (store_id, store_sku, url, name, brand, ean, quantity, unit) VALUES
		 ('continente', '1', 'https://c/1', 'Leite Meio Gordo Mimosa', 'Mimosa', '5601', 1, 'l'),
		 ('auchan',     '2', 'https://a/2', 'Leite Meio-Gordo Mimosa 1 L', 'Mimosa', '5601', 1, 'l'),
		 ('pingodoce',  '3', 'https://p/3', 'Leite Meio Gordo Pingo Doce', 'Pingo Doce', NULL, 1, 'l'),
		 ('continente', '4', 'https://c/4', 'Bolacha Maria', 'Cuetara', '8434', 0.8, 'kg');
		INSERT INTO prices (product_id, scraped_at, price, regular_price, unit_price, unit, on_promo, promo_label, promo_ends) VALUES
		 (1, now() - interval '10 days', 0.99, NULL, 0.99, 'l', false, NULL, NULL),
		 (1, now(), 0.95, NULL, 0.95, 'l', false, NULL, NULL),
		 (2, now(), 0.89, 1.05, 0.89, 'l', true, '-15%', current_date + 3),
		 (3, now(), 0.79, NULL, 0.79, 'l', false, NULL, NULL),
		 (4, now(), 1.20, 1.60, 1.50, 'kg', true, '-25%', NULL);
		INSERT INTO scrape_runs (store_id, kind, started_at, finished_at, ok_count, error_count, last_error) VALUES
		 ('lidl', 'prices', now() - interval '2 days', now() - interval '2 days', 1, 0, NULL),
		 ('lidl', 'prices', now(), NULL, 0, 2, 'boom');
	`)
	return db
}

func TestMigrateIsIdempotentAndRecordsFiles(t *testing.T) {
	db := pgtest.DB(t)
	if err := db.Migrate(ctx, pgtest.MigrationsDir()); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(pgtest.MigrationsDir(), "*.sql"))
	if n != len(files) {
		t.Fatalf("%d migrations recorded, %d files", n, len(files))
	}
}

func TestMigrateErrors(t *testing.T) {
	db := pgtest.DB(t)
	if err := db.Migrate(ctx, t.TempDir()); err == nil || !strings.Contains(err.Error(), "no migrations found") {
		t.Fatalf("empty dir: %v", err)
	}
	if err := db.Migrate(ctx, "["); err == nil {
		t.Fatal("bad glob pattern should fail")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "999_broken.sql"), []byte("SELEC 1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, dir); err == nil || !strings.Contains(err.Error(), "999_broken.sql") {
		t.Fatalf("broken migration: %v", err)
	}
	if err := os.Chmod(filepath.Join(dir, "999_broken.sql"), 0o000); err == nil && os.Getuid() != 0 {
		if err := db.Migrate(ctx, dir); err == nil {
			t.Fatal("unreadable migration should fail")
		}
	}
}

func TestOpenFails(t *testing.T) {
	if _, err := postgres.Open(ctx, "postgres://nobody@127.0.0.1:1/none?connect_timeout=1"); err == nil {
		t.Fatal("expected a connection error")
	}
	if _, err := postgres.Open(ctx, "::not a url"); err == nil {
		t.Fatal("expected a parse error")
	}
}

func TestCatalogueReads(t *testing.T) {
	db := seed(t)

	stores, err := db.Stores(ctx)
	if err != nil || len(stores) != 7 || stores[0].ID != "auchan" {
		t.Fatalf("stores: %+v, %v", stores, err)
	}

	found, err := db.SearchProducts(ctx, app.ProductQuery{Text: "leite mimosa", Limit: 10})
	if err != nil || len(found) != 2 || found[0].Score <= 0 || found[0].Latest == nil {
		t.Fatalf("search: %+v, %v", found, err)
	}
	found, _ = db.SearchProducts(ctx, app.ProductQuery{Text: "leite", StoreID: "pingodoce", Limit: 10})
	if len(found) != 1 || found[0].StoreID != "pingodoce" {
		t.Fatalf("search by store: %+v", found)
	}

	p, err := db.Product(ctx, 2)
	if err != nil || p.Name != "Leite Meio-Gordo Mimosa 1 L" || *p.EAN != "5601" || p.Quantity.String() != "1" ||
		!p.Latest.OnPromo || p.Latest.RegularPrice.String() != "1.05" || p.Latest.PromoEnds == nil {
		t.Fatalf("product: %+v %+v, %v", p, p.Latest, err)
	}
	if _, err := db.Product(ctx, 999); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing product: %v", err)
	}

	hist, err := db.PriceHistory(ctx, 1, 30)
	if err != nil || len(hist) != 2 || hist[0].Price.String() != "0.99" {
		t.Fatalf("history: %+v, %v", hist, err)
	}
	if hist, _ := db.PriceHistory(ctx, 1, 5); len(hist) != 1 {
		t.Fatalf("history window: %+v", hist)
	}

	runs, err := db.LatestRuns(ctx)
	if err != nil || len(runs) != 1 || runs[0].FinishedAt != nil || *runs[0].LastError != "boom" || runs[0].Errors != 2 {
		t.Fatalf("runs: %+v, %v", runs, err)
	}
}

func TestPromotions(t *testing.T) {
	db := seed(t)
	all, err := db.Promotions(ctx, app.PromoFilter{UserID: user, Limit: 10})
	if err != nil || len(all) != 2 || all[0].ID != 4 { // 25% off before 15% off
		t.Fatalf("all: %+v, %v", all, err)
	}
	if got, _ := db.Promotions(ctx, app.PromoFilter{UserID: user, StoreID: "auchan", Limit: 10}); len(got) != 1 {
		t.Fatalf("auchan: %+v", got)
	}
	fav, _ := db.Promotions(ctx, app.PromoFilter{UserID: user, FavouritesOnly: true, Limit: 10})
	if len(fav) != 0 {
		t.Fatalf("no favourites yet: %+v", fav)
	}
	// pinning the Continente milk makes its barcode twin at Auchan a favourite promotion
	if _, err := db.CreateItem(ctx, user, domain.ItemInput{Name: ptr("Leite"), ProductIDs: []int64{1}}.WithDefaults()); err != nil {
		t.Fatal(err)
	}
	fav, _ = db.Promotions(ctx, app.PromoFilter{UserID: user, FavouritesOnly: true, Limit: 10})
	if len(fav) != 1 || fav[0].ID != 2 {
		t.Fatalf("favourites: %+v", fav)
	}
}

func itemByID(t *testing.T, db *postgres.DB, id int64) domain.Item {
	t.Helper()
	items, err := db.Items(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.ID == id {
			return it
		}
	}
	t.Fatalf("item %d not found", id)
	return domain.Item{}
}

func productIDs(it domain.Item) map[int64]bool {
	m := map[int64]bool{}
	for _, p := range it.Products {
		m[p.ID] = true
	}
	return m
}

func TestItemLifecycle(t *testing.T) {
	db := seed(t)
	id, err := db.CreateItem(ctx, user, domain.ItemInput{Name: ptr("Leite meio gordo"), Unit: ptr("l"), ProductIDs: []int64{4}}.WithDefaults())
	if err != nil {
		t.Fatal(err)
	}
	it := itemByID(t, db, id)
	if it.Preference != "usual" || it.Quantity != 1 || *it.Unit != "l" || it.CreatedAt.IsZero() {
		t.Fatalf("created: %+v", it)
	}
	// the three milks match by name; the pinned biscuits stay
	if got := productIDs(it); len(got) != 4 || !got[4] {
		t.Fatalf("matches: %+v", it.Products)
	}

	if err := db.UpdateItem(ctx, user, id, domain.ItemInput{Query: ptr("leite -doce"), Unit: ptr(""), Quantity: ptr(6), Preference: ptr("liked")}); err != nil {
		t.Fatal(err)
	}
	it = itemByID(t, db, id)
	if it.Unit != nil || *it.Query != "leite -doce" || it.Quantity != 6 || it.Preference != "liked" || productIDs(it)[3] {
		t.Fatalf("updated: %+v", it)
	}
	if err := db.UpdateItem(ctx, user, id, domain.ItemInput{Query: ptr("")}); err != nil {
		t.Fatal(err)
	}
	if it = itemByID(t, db, id); it.Query != nil {
		t.Fatalf("query not cleared: %v", *it.Query)
	}

	if err := db.ExcludeProduct(ctx, user, id, 2); err != nil {
		t.Fatal(err)
	}
	if it = itemByID(t, db, id); it.Excluded != 1 || productIDs(it)[2] {
		t.Fatalf("excluded: %+v", it)
	}
	if err := db.LinkProduct(ctx, user, id, 2); err != nil { // linking un-rejects
		t.Fatal(err)
	}
	if it = itemByID(t, db, id); it.Excluded != 0 || !productIDs(it)[2] {
		t.Fatalf("relinked: %+v", it)
	}
	if err := db.ExcludeProduct(ctx, user, id, 3); err != nil {
		t.Fatal(err)
	}
	if err := db.ClearExclusions(ctx, user, id); err != nil {
		t.Fatal(err)
	}
	if it = itemByID(t, db, id); it.Excluded != 0 {
		t.Fatalf("cleared: %+v", it)
	}
	if err := db.UnlinkProduct(ctx, user, id, 4); err != nil {
		t.Fatal(err)
	}
	if it = itemByID(t, db, id); productIDs(it)[4] {
		t.Fatalf("unlinked: %+v", it)
	}

	if err := db.DeleteItem(ctx, user, id); err != nil {
		t.Fatal(err)
	}
	if items, _ := db.Items(ctx, user); len(items) != 0 {
		t.Fatalf("deleted: %+v", items)
	}
}

func TestOtherUsersItemsAreNotFound(t *testing.T) {
	db := seed(t)
	pgtest.Exec(t, db, `INSERT INTO users (id, name) VALUES (2, 'other')`)
	id, err := db.CreateItem(ctx, 2, domain.ItemInput{Name: ptr("Leite")}.WithDefaults())
	if err != nil {
		t.Fatal(err)
	}
	checks := map[string]error{
		"update":  db.UpdateItem(ctx, user, id, domain.ItemInput{}),
		"delete":  db.DeleteItem(ctx, user, id),
		"link":    db.LinkProduct(ctx, user, id, 1),
		"unlink":  db.UnlinkProduct(ctx, user, id, 1),
		"exclude": db.ExcludeProduct(ctx, user, id, 1),
		"clear":   db.ClearExclusions(ctx, user, id),
		"manual":  db.SetManualPrice(ctx, user, id, domain.ManualPrice{StoreID: "lidl", Price: domain.Dec(1, 1)}),
	}
	for name, err := range checks {
		if !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if items, _ := db.Items(ctx, user); len(items) != 0 {
		t.Fatalf("user 1 sees user 2's items: %+v", items)
	}
}

func TestManualPrices(t *testing.T) {
	db := seed(t)
	id, err := db.CreateItem(ctx, user, domain.ItemInput{Name: ptr("Leite meio gordo"), Unit: ptr("l")}.WithDefaults())
	if err != nil {
		t.Fatal(err)
	}
	m := domain.ManualPrice{StoreID: "mercadona", Name: "Leite Hacendado", Price: domain.Dec(85, 100), Quantity: ptr(domain.Dec(1, 1)), Unit: ptr("l")}
	if err := db.SetManualPrice(ctx, user, id, m); err != nil {
		t.Fatal(err)
	}
	var manual domain.Product
	for _, p := range itemByID(t, db, id).Products {
		if p.Manual {
			manual = p
		}
	}
	if manual.StoreID != "mercadona" || manual.Name != "Leite Hacendado" || manual.Latest.UnitPrice.String() != "0.85" {
		t.Fatalf("manual product: %+v %+v", manual, manual.Latest)
	}
	// a second price for the same store replaces the first in the comparison
	m.Price, m.Quantity, m.PerUnit = domain.Dec(80, 100), nil, true
	if err := db.SetManualPrice(ctx, user, id, m); err != nil {
		t.Fatal(err)
	}
	p, _ := db.Product(ctx, manual.ID)
	if p.Latest.Price.String() != "0.8" || p.Quantity.String() != "1" {
		t.Fatalf("replaced price: %+v %+v", p, p.Latest)
	}
	// excluding a manual product retires it instead of recording an exclusion
	if err := db.ExcludeProduct(ctx, user, id, manual.ID); err != nil {
		t.Fatal(err)
	}
	it := itemByID(t, db, id)
	if productIDs(it)[manual.ID] || it.Excluded != 0 {
		t.Fatalf("manual product not retired: %+v", it)
	}
	// unlinking a manual product retires it too
	if err := db.SetManualPrice(ctx, user, id, m); err != nil {
		t.Fatal(err)
	}
	if err := db.UnlinkProduct(ctx, user, id, manual.ID); err != nil {
		t.Fatal(err)
	}
	if p, _ := db.Product(ctx, manual.ID); productIDs(itemByID(t, db, id))[manual.ID] || false {
		t.Fatalf("manual product still linked: %+v", p)
	}
	if err := db.SetManualPrice(ctx, user, id, domain.ManualPrice{StoreID: "nope", Price: domain.Dec(1, 1)}); err == nil {
		t.Fatal("unknown store should violate the foreign key")
	}
}

func TestCandidates(t *testing.T) {
	db := seed(t)
	id, err := db.CreateItem(ctx, user, domain.ItemInput{Name: ptr("Bolacha"), ProductIDs: []int64{1}}.WithDefaults())
	if err != nil {
		t.Fatal(err)
	}
	pgtest.Exec(t, db, `DELETE FROM item_matches WHERE item_id = $1 AND product_id <> 1`, id)
	cands, err := db.Candidates(ctx, id, 10)
	if err != nil || len(cands) < 2 {
		t.Fatalf("candidates: %+v, %v", cands, err)
	}
	if cands[0].ID != 2 || cands[0].MatchedBy != "barcode" || cands[0].Score != 1 {
		t.Fatalf("barcode twin first: %+v", cands[0])
	}
	for _, c := range cands {
		if c.ID == 1 {
			t.Fatal("the item's own product is not a candidate")
		}
	}
}

func TestErrorsFromAClosedPool(t *testing.T) {
	db := pgtest.DB(t)
	db.Close()
	in := domain.ItemInput{Name: ptr("x")}.WithDefaults()
	errs := []error{
		db.Migrate(ctx, pgtest.MigrationsDir()),
		db.UpdateItem(ctx, user, 1, in),
		db.DeleteItem(ctx, user, 1),
		db.LinkProduct(ctx, user, 1, 1),
		db.UnlinkProduct(ctx, user, 1, 1),
		db.ExcludeProduct(ctx, user, 1, 1),
		db.ClearExclusions(ctx, user, 1),
		db.SetManualPrice(ctx, user, 1, domain.ManualPrice{}),
	}
	_, err := db.Stores(ctx)
	errs = append(errs, err)
	_, err = db.LatestRuns(ctx)
	errs = append(errs, err)
	_, err = db.SearchProducts(ctx, app.ProductQuery{Text: "x"})
	errs = append(errs, err)
	_, err = db.Product(ctx, 1)
	errs = append(errs, err)
	_, err = db.PriceHistory(ctx, 1, 1)
	errs = append(errs, err)
	_, err = db.Promotions(ctx, app.PromoFilter{})
	errs = append(errs, err)
	_, err = db.Items(ctx, user)
	errs = append(errs, err)
	_, err = db.CreateItem(ctx, user, in)
	errs = append(errs, err)
	_, err = db.Candidates(ctx, 1, 1)
	errs = append(errs, err)
	for i, err := range errs {
		if err == nil || errors.Is(err, domain.ErrNotFound) {
			t.Errorf("call %d: got %v", i, err)
		}
	}
}
