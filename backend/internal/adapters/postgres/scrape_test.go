package postgres_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/adapters/postgres"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/adapters/postgres/pgtest"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/adapters/stores"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
)

// These tests run the scraping use cases with the real parsers and the real database; only the
// network is replaced by saved pages.

func page(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "stores", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func source(id string) app.Source {
	for _, s := range stores.All() {
		if s.ID() == id {
			return s
		}
	}
	panic(id)
}

func snapshot(t *testing.T, store, fixture, url string) domain.ProductSnapshot {
	t.Helper()
	s, err := source(store).ParseProduct(page(t, fixture), url)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type pages struct {
	html map[string]string
	errs map[string]error
	urls []string
}

func (p *pages) Page(_ context.Context, url string) (string, error) {
	p.urls = append(p.urls, url)
	if err := p.errs[url]; err != nil {
		return "", err
	}
	return p.html[url], nil
}

func (p *pages) SitemapURLs(context.Context, string) ([]string, error) { return nil, nil }

func scraper(db *postgres.DB, p *pages) *app.Scraper {
	return &app.Scraper{Store: db, Fetch: p, Sources: stores.All(), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func entry(store, sku, url, name string) domain.CatalogueEntry {
	return domain.CatalogueEntry{Store: store, SKU: sku, URL: url, Name: name}
}

func TestCatalogueThenSnapshot(t *testing.T) {
	db := pgtest.DB(t)
	url := "https://www.auchan.pt/pt/alimentacao/mercearia/bolachas-e-bolos/bolos-recheados/bolacha-cuetara-waffer-fresh-coco-150g/2479.html"
	if n, err := db.UpsertCatalogue(ctx, []domain.CatalogueEntry{entry("auchan", "2479", url, "Bolacha cuetara")}); err != nil || n != 1 {
		t.Fatalf("upsert: %d %v", n, err)
	}
	id, err := db.SaveSnapshot(ctx, snapshot(t, "auchan", "auchan_promo.html", url))
	if err != nil {
		t.Fatal(err)
	}
	var name, ean, unit, qty, price, regular, unitPrice, ends string
	var promo bool
	err = db.Pool.QueryRow(ctx, `SELECT p.name, p.ean, p.unit, p.quantity::text, lp.price::text, lp.regular_price::text,
		lp.unit_price::text, lp.on_promo, lp.promo_ends::text
		FROM products p JOIN latest_prices lp ON lp.product_id = p.id WHERE p.id = $1`, id).
		Scan(&name, &ean, &unit, &qty, &price, &regular, &unitPrice, &promo, &ends)
	if err != nil {
		t.Fatal(err)
	}
	got := []any{name, ean, unit, qty, price, regular, unitPrice, promo, ends}
	want := []any{"BOLACHA CUÉTARA WAFFER FRESH CÔCO 150G", "8434165442863", "kg", "0.1500", "0.99", "1.69", "6.6000", true, "2026-12-02"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("\n got %v\nwant %v", got, want)
	}
	var count int
	_ = db.Pool.QueryRow(ctx, `SELECT count(*) FROM products`).Scan(&count)
	if count != 1 {
		t.Fatalf("%d products", count)
	}
	// a later snapshot without details keeps the known ones
	bare := domain.ProductSnapshot{Store: "auchan", SKU: "2479", URL: url, Name: "Bolacha"}
	if _, err := db.SaveSnapshot(ctx, bare); err != nil {
		t.Fatal(err)
	}
	_ = db.Pool.QueryRow(ctx, `SELECT ean FROM products WHERE id = $1`, id).Scan(&ean)
	if ean != "8434165442863" {
		t.Fatalf("ean lost: %q", ean)
	}
	// upserting the catalogue again keeps the scraped name
	if _, err := db.UpsertCatalogue(ctx, []domain.CatalogueEntry{entry("auchan", "2479", url, "Slug name")}); err != nil {
		t.Fatal(err)
	}
	_ = db.Pool.QueryRow(ctx, `SELECT name FROM products WHERE id = $1`, id).Scan(&name)
	if name != "Bolacha" {
		t.Fatalf("name = %q", name)
	}
	if n, err := db.UpsertCatalogue(ctx, nil); err != nil || n != 0 {
		t.Fatalf("empty upsert: %d %v", n, err)
	}
}

func targetIDs(ts []domain.ScrapeTarget) []int64 {
	out := []int64{}
	for _, t := range ts {
		out = append(out, t.ProductID)
	}
	return out
}

func TestTrackedIncludesBarcodeTwins(t *testing.T) {
	db := pgtest.DB(t)
	cont := snapshot(t, "continente", "continente_regular.html", "u1")
	a, err := db.SaveSnapshot(ctx, cont)
	if err != nil {
		t.Fatal(err)
	}
	twin := snapshot(t, "auchan", "auchan_regular.html", "u2")
	twin.EAN = cont.EAN // pretend Auchan sells the same barcode
	b, err := db.SaveSnapshot(ctx, twin)
	if err != nil {
		t.Fatal(err)
	}
	pgtest.Exec(t, db, `INSERT INTO items (user_id, name) VALUES (1, 'Leite')`)
	pgtest.Exec(t, db, `INSERT INTO item_products (item_id, product_id) SELECT id, $1 FROM items`, a)
	got, _ := db.TrackedProducts(ctx, "auchan")
	if fmt.Sprint(targetIDs(got)) != fmt.Sprint([]int64{b}) {
		t.Fatalf("auchan: %v", got)
	}
	got, _ = db.TrackedProducts(ctx, "continente")
	if fmt.Sprint(targetIDs(got)) != fmt.Sprint([]int64{a}) {
		t.Fatalf("continente: %v", got)
	}
}

func TestSchedulerPricesNewFavouriteRightAway(t *testing.T) {
	db := pgtest.DB(t)
	url := "https://www.lidl.pt/p/gallo-azeite-subtil/p11511675"
	if _, err := db.UpsertCatalogue(ctx, []domain.CatalogueEntry{entry("lidl", "11511675", url, "Gallo azeite subtil")}); err != nil {
		t.Fatal(err)
	}
	// the catalogue and today's prices already ran
	pgtest.Exec(t, db, `INSERT INTO scrape_runs (store_id, kind, finished_at) VALUES ('lidl', 'index', now()), ('lidl', 'prices', now())`)
	pgtest.Exec(t, db, `INSERT INTO items (user_id, name) VALUES (1, 'Azeite')`)
	pgtest.Exec(t, db, `INSERT INTO item_products (item_id, product_id) SELECT i.id, p.id FROM items i, products p`)

	p := &pages{html: map[string]string{url: page(t, "lidl_promo.html")}}
	lisbon, _ := time.LoadLocation("Europe/Lisbon")
	due, err := scraper(db, p).Tick(ctx, time.Now(), 6, lisbon)
	if err != nil || len(due) != 0 {
		t.Fatalf("due %v, %v", due, err)
	}
	if len(p.urls) != 1 || p.urls[0] != url {
		t.Fatalf("fetched %v: only the new favourite should be", p.urls)
	}
	var price string
	_ = db.Pool.QueryRow(ctx, `SELECT price::text FROM latest_prices`).Scan(&price)
	if price != "3.79" {
		t.Fatalf("price %q", price)
	}
	last, err := db.LastRun(ctx, "prices")
	if err != nil || last == nil || time.Since(*last) > time.Minute {
		t.Fatalf("last run %v %v", last, err)
	}
}

func TestShoppingListMatchesDriveTracking(t *testing.T) {
	db := pgtest.DB(t)
	_, err := db.UpsertCatalogue(ctx, []domain.CatalogueEntry{
		entry("continente", "1", "https://www.continente.pt/produto/tomate-chucha-continente-1.html", "Tomate chucha continente"),
		entry("continente", "2", "https://www.continente.pt/produto/tomate-frito-guloso-2.html", "Tomate frito guloso"),
		entry("continente", "3", "https://www.continente.pt/produto/leite-mimosa-3.html", "Leite mimosa"),
		entry("auchan", "4", "https://www.auchan.pt/pt/beleza-e-higiene/rosto/mascara-tomate/4.html", "Mascara tomate"),
	})
	if err != nil {
		t.Fatal(err)
	}
	pgtest.Exec(t, db, `INSERT INTO items (user_id, name, query) VALUES (1, 'Tomate', 'tomate -frito')`)
	if n, err := db.RefreshAllMatches(ctx); err != nil || n != 1 {
		t.Fatalf("matches %d, %v", n, err)
	}
	got, _ := db.TrackedProducts(ctx, "continente")
	if len(got) != 1 || got[0].URL != "https://www.continente.pt/produto/tomate-chucha-continente-1.html" {
		t.Fatalf("continente: %v", got)
	}
	if got, _ := db.TrackedProducts(ctx, "auchan"); len(got) != 0 {
		t.Fatalf("a non-food URL is never matched: %v", got)
	}
	if got, _ := db.TrackedUnscraped(ctx, "continente"); len(got) != 1 {
		t.Fatalf("unscraped: %v", got)
	}
}

func TestPricesDeactivateDelistedAndStopOnBotCheck(t *testing.T) {
	db := pgtest.DB(t)
	gone := "https://www.auchan.pt/pt/alimentacao/frescos/tomate-kg-produto-local/9.html"
	entries := []domain.CatalogueEntry{entry("auchan", "9", gone, "Tomate kg produto local")}
	var cont []string
	for i := 10; i < 20; i++ {
		u := fmt.Sprintf("https://www.continente.pt/produto/tomate-%d-%d.html", i, i)
		cont = append(cont, u)
		entries = append(entries, entry("continente", fmt.Sprint(i), u, fmt.Sprintf("Tomate %d", i)))
	}
	if _, err := db.UpsertCatalogue(ctx, entries); err != nil {
		t.Fatal(err)
	}
	pgtest.Exec(t, db, `INSERT INTO items (user_id, name) VALUES (1, 'Tomate')`)
	if _, err := db.RefreshAllMatches(ctx); err != nil {
		t.Fatal(err)
	}

	p := &pages{html: map[string]string{gone: page(t, "auchan_not_found.html")}, errs: map[string]error{}}
	for _, u := range cont {
		p.errs[u] = fmt.Errorf("%w: HTTP 403", app.ErrBlocked)
	}
	s := scraper(db, p)
	if _, err := s.RefreshPrices(ctx, []app.Source{source("auchan"), source("continente")}, app.PriceOptions{OnlyNew: true}); err != nil {
		t.Fatal(err)
	}

	var active bool
	var matches int
	_ = db.Pool.QueryRow(ctx, `SELECT active FROM products WHERE store_sku = '9'`).Scan(&active)
	_ = db.Pool.QueryRow(ctx, `SELECT count(*) FROM item_matches m JOIN products p ON p.id = m.product_id WHERE p.store_sku = '9'`).Scan(&matches)
	if active || matches != 0 {
		t.Fatalf("delisted product: active %v, matches %d", active, matches)
	}
	var errs int
	var lastError string
	_ = db.Pool.QueryRow(ctx, `SELECT error_count, last_error FROM scrape_runs WHERE store_id = 'continente'`).Scan(&errs, &lastError)
	if errs != app.MaxBlocked || !strings.Contains(lastError, "stopped after") {
		t.Fatalf("continente run: %d %q", errs, lastError)
	}
	fetched := 0
	for _, u := range p.urls {
		if strings.Contains(u, "continente") {
			fetched++
		}
	}
	if fetched != app.MaxBlocked {
		t.Fatalf("fetched %d continente pages; should give up after %d", fetched, app.MaxBlocked)
	}
	var kind string
	_ = db.Pool.QueryRow(ctx, `SELECT kind FROM scrape_runs WHERE store_id = 'continente'`).Scan(&kind)
	if kind != "new_prices" {
		t.Fatalf("quick run recorded as %q", kind)
	}

	// and it doesn't knock again on the next quick run, or the daily one
	p.urls = nil
	if _, err := s.RefreshPrices(ctx, []app.Source{source("continente")}, app.PriceOptions{OnlyNew: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RefreshPrices(ctx, []app.Source{source("continente")}, app.PriceOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(p.urls) != 0 {
		t.Fatalf("contacted a blocked store again: %v", p.urls)
	}
}

func TestQuickRunsDontCountAsTheDailyRun(t *testing.T) {
	db := pgtest.DB(t)
	url := "https://www.lidl.pt/p/gallo-azeite-subtil/p11511675"
	if _, err := db.UpsertCatalogue(ctx, []domain.CatalogueEntry{entry("lidl", "11511675", url, "Gallo azeite subtil")}); err != nil {
		t.Fatal(err)
	}
	// catalogue indexed; yesterday's daily run done; a quick "new products" run 10 minutes ago
	pgtest.Exec(t, db, `INSERT INTO scrape_runs (store_id, kind, started_at, finished_at) VALUES
		('lidl', 'index', now() - interval '1 day', now() - interval '1 day'),
		('lidl', 'prices', now() - interval '1 day', now() - interval '1 day'),
		('lidl', 'new_prices', now() - interval '10 minutes', now() - interval '10 minutes')`)
	pgtest.Exec(t, db, `INSERT INTO items (user_id, name) VALUES (1, 'Azeite')`)
	pgtest.Exec(t, db, `INSERT INTO item_products (item_id, product_id) SELECT i.id, p.id FROM items i, products p`)

	p := &pages{html: map[string]string{url: page(t, "lidl_promo.html")}}
	due, err := scraper(db, p).Tick(ctx, time.Now(), 0, time.UTC)
	if err != nil || len(due) != 1 || due[0] != "prices" {
		t.Fatalf("due %v, %v", due, err)
	}
	if len(p.urls) != 1 || p.urls[0] != url {
		t.Fatalf("fetched %v", p.urls)
	}
}

func TestMigration005ReclassifiesBlockedQuickRuns(t *testing.T) {
	db := pgtest.DB(t)
	pgtest.Exec(t, db, `INSERT INTO scrape_runs (store_id, kind, finished_at, ok_count, last_error) VALUES
		('continente', 'prices', now(), 0, 'stopped after 5 refused requests in a row: x'),
		('auchan', 'prices', now(), 3, NULL)`)
	pgtest.Exec(t, db, `DELETE FROM schema_migrations WHERE name = '005_new_price_runs.sql'`)
	if err := db.Migrate(ctx, pgtest.MigrationsDir()); err != nil {
		t.Fatal(err)
	}
	var kinds string
	_ = db.Pool.QueryRow(ctx, `SELECT string_agg(store_id || '=' || kind, ',' ORDER BY store_id) FROM scrape_runs`).Scan(&kinds)
	if kinds != "auchan=prices,continente=new_prices" {
		t.Fatalf("kinds %s", kinds)
	}
	if blocked, err := db.RecentlyBlocked(ctx, "auchan", time.Hour); err != nil || blocked {
		t.Fatalf("auchan: %v %v", blocked, err)
	}
	if blocked, _ := db.RecentlyBlocked(ctx, "continente", time.Hour); !blocked {
		t.Fatal("continente should be blocked")
	}
	if blocked, _ := db.RecentlyBlocked(ctx, "lidl", time.Hour); blocked {
		t.Fatal("a store that never ran is not blocked")
	}
}

func TestManualPricesAreNeverScrapedOrDeactivated(t *testing.T) {
	db := pgtest.DB(t)
	pgtest.Exec(t, db, `INSERT INTO items (user_id, name) VALUES (1, 'Tomate')`)
	pgtest.Exec(t, db, `INSERT INTO products (store_id, store_sku, url, name, manual)
		SELECT 'continente', 'manual-item-' || id, '', 'Tomate', true FROM items`)
	pgtest.Exec(t, db, `INSERT INTO item_products (item_id, product_id) SELECT i.id, p.id FROM items i, products p`)
	if _, err := db.RefreshAllMatches(ctx); err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]func(context.Context, string) ([]domain.ScrapeTarget, error){
		"tracked": db.TrackedProducts, "unscraped": db.TrackedUnscraped, "active": db.AllActive,
	} {
		if got, err := f(ctx, "continente"); err != nil || len(got) != 0 {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
	if n, err := db.DeactivateMissing(ctx, "continente", []string{"123"}); err != nil || n != 0 {
		t.Fatalf("deactivated %d, %v", n, err)
	}
}

func TestRunsAndUnscraped(t *testing.T) {
	db := pgtest.DB(t)
	if last, err := db.LastRun(ctx, "index"); err != nil || last != nil {
		t.Fatalf("never ran: %v %v", last, err)
	}
	run, err := db.StartRun(ctx, "lidl", "index")
	if err != nil {
		t.Fatal(err)
	}
	if last, _ := db.LastRun(ctx, "index"); last != nil {
		t.Fatal("an unfinished run does not count")
	}
	msg := "boom"
	if err := db.FinishRun(ctx, run, 3, 1, &msg); err != nil {
		t.Fatal(err)
	}
	runs, _ := db.LatestRuns(ctx)
	if len(runs) != 1 || runs[0].OK != 3 || runs[0].Errors != 1 || *runs[0].LastError != "boom" || runs[0].FinishedAt == nil {
		t.Fatalf("runs %+v", runs)
	}

	var entries []domain.CatalogueEntry
	for i := 1; i <= 3; i++ {
		entries = append(entries, entry("lidl", fmt.Sprint(i), fmt.Sprintf("https://www.lidl.pt/p/x/p%d", i), "x"))
	}
	if _, err := db.UpsertCatalogue(ctx, entries); err != nil {
		t.Fatal(err)
	}
	got, _ := db.Unscraped(ctx, "lidl", 2)
	if len(got) != 2 || got[0].URL != "https://www.lidl.pt/p/x/p1" {
		t.Fatalf("unscraped: %v", got)
	}
	if err := db.Deactivate(ctx, got[0].ProductID); err != nil {
		t.Fatal(err)
	}
	if all, _ := db.AllActive(ctx, "lidl"); len(all) != 2 {
		t.Fatalf("active: %v", all)
	}
	if n, err := db.DeactivateMissing(ctx, "lidl", []string{"2"}); err != nil || n != 1 {
		t.Fatalf("missing: %d %v", n, err)
	}
}

func TestScrapeStoreErrorsFromAClosedPool(t *testing.T) {
	db := pgtest.DB(t)
	db.Close()
	_, e1 := db.UpsertCatalogue(ctx, []domain.CatalogueEntry{entry("lidl", "1", "u", "x")})
	_, e2 := db.SaveSnapshot(ctx, domain.ProductSnapshot{Store: "lidl"})
	_, e3 := db.TrackedProducts(ctx, "lidl")
	_, e4 := db.StartRun(ctx, "lidl", "index")
	_, e5 := db.LastRun(ctx, "index")
	_, e6 := db.RefreshAllMatches(ctx)
	_, e7 := db.DeactivateMissing(ctx, "lidl", nil)
	for i, err := range []error{e1, e2, e3, e4, e5, e6, e7, db.Deactivate(ctx, 1), db.FinishRun(ctx, 1, 0, 0, nil)} {
		if err == nil {
			t.Errorf("call %d should fail", i+1)
		}
	}
}

func TestSnapshotWithUnknownStoreFails(t *testing.T) {
	db := pgtest.DB(t)
	if _, err := db.SaveSnapshot(ctx, domain.ProductSnapshot{Store: "aldi", SKU: "1", URL: "u", Name: "x"}); err == nil {
		t.Fatal("unknown store should violate the foreign key")
	}
	p := domain.Dec(1, 1)
	bad := "xx" // violates the unit check on prices only
	snap := domain.ProductSnapshot{Store: "lidl", SKU: "1", URL: "u", Name: "x", Price: &p, Unit: &bad}
	if _, err := db.SaveSnapshot(ctx, snap); err == nil {
		t.Fatal("bad unit should fail")
	}
}
