package app_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
)

// ---------- fakes ----------

type fakeFetch struct {
	pages    map[string]string
	errs     map[string]error
	sitemaps map[string][]string
	urls     []string
}

func (f *fakeFetch) Page(_ context.Context, url string) (string, error) {
	f.urls = append(f.urls, url)
	if err := f.errs[url]; err != nil {
		return "", err
	}
	return f.pages[url], nil
}

func (f *fakeFetch) SitemapURLs(_ context.Context, url string) ([]string, error) {
	if err := f.errs[url]; err != nil {
		return nil, err
	}
	return f.sitemaps[url], nil
}

// fakeSource recognises URLs "https://<id>/p/<sku>" and parses pages "price=<x>".
type fakeSource struct {
	id   string
	full bool
}

func (s fakeSource) ID() string           { return s.id }
func (s fakeSource) FullCatalogue() bool  { return s.full }
func (s fakeSource) SitemapIndex() string { return "https://" + s.id + "/sitemap.xml" }
func (s fakeSource) ProductSitemaps(urls []string) []string {
	var out []string
	for _, u := range urls {
		if strings.Contains(u, "product") {
			out = append(out, u)
		}
	}
	return out
}
func (s fakeSource) CatalogueEntry(url string) (domain.CatalogueEntry, bool) {
	sku, ok := strings.CutPrefix(url, "https://"+s.id+"/p/")
	return domain.CatalogueEntry{Store: s.id, SKU: sku, URL: url, Name: "P" + sku}, ok
}
func (s fakeSource) ParseProduct(page, url string) (domain.ProductSnapshot, error) {
	switch {
	case page == "gone":
		return domain.ProductSnapshot{}, app.ErrProductGone
	case !strings.HasPrefix(page, "price="):
		return domain.ProductSnapshot{}, errors.New("layout changed")
	}
	p, _ := domain.ParseDecimal(strings.TrimPrefix(page, "price="))
	e, _ := s.CatalogueEntry(url)
	return domain.ProductSnapshot{Store: s.id, SKU: e.SKU, URL: url, Name: e.Name, Price: &p, Available: true}, nil
}

type run struct {
	store, kind string
	ok, errors  int
	lastError   string
	finished    bool
}

type fakeStore struct {
	entries      []domain.CatalogueEntry
	deactivated  map[string][]string // store -> seen skus
	saved        []domain.ProductSnapshot
	gone         []int64
	tracked      map[string][]domain.ScrapeTarget
	unscrapedNew map[string][]domain.ScrapeTarget
	active       map[string][]domain.ScrapeTarget
	backfill     map[string][]domain.ScrapeTarget
	runs         []run
	last         map[string]*time.Time
	blocked      map[string]bool
	refreshes    int
	fail         map[string]error
}

func newStore() *fakeStore {
	return &fakeStore{deactivated: map[string][]string{}, tracked: map[string][]domain.ScrapeTarget{},
		unscrapedNew: map[string][]domain.ScrapeTarget{}, active: map[string][]domain.ScrapeTarget{},
		backfill: map[string][]domain.ScrapeTarget{}, last: map[string]*time.Time{}, blocked: map[string]bool{},
		fail: map[string]error{}}
}

func (s *fakeStore) UpsertCatalogue(_ context.Context, e []domain.CatalogueEntry) (int, error) {
	s.entries = append(s.entries, e...)
	return len(e), s.fail["UpsertCatalogue"]
}
func (s *fakeStore) DeactivateMissing(_ context.Context, store string, skus []string) (int, error) {
	s.deactivated[store] = skus
	return 1, s.fail["DeactivateMissing"]
}
func (s *fakeStore) SaveSnapshot(_ context.Context, snap domain.ProductSnapshot) (int64, error) {
	if err := s.fail["SaveSnapshot"]; err != nil {
		return 0, err
	}
	s.saved = append(s.saved, snap)
	return int64(len(s.saved)), nil
}
func (s *fakeStore) Deactivate(_ context.Context, id int64) error {
	s.gone = append(s.gone, id)
	return s.fail["Deactivate"]
}
func (s *fakeStore) TrackedProducts(_ context.Context, store string) ([]domain.ScrapeTarget, error) {
	return s.tracked[store], s.fail["TrackedProducts"]
}
func (s *fakeStore) TrackedUnscraped(_ context.Context, store string) ([]domain.ScrapeTarget, error) {
	return s.unscrapedNew[store], s.fail["TrackedUnscraped"]
}
func (s *fakeStore) AllActive(_ context.Context, store string) ([]domain.ScrapeTarget, error) {
	return s.active[store], s.fail["AllActive"]
}
func (s *fakeStore) Unscraped(_ context.Context, store string, limit int) ([]domain.ScrapeTarget, error) {
	t := s.backfill[store]
	if len(t) > limit {
		t = t[:limit]
	}
	return t, s.fail["Unscraped"]
}
func (s *fakeStore) StartRun(_ context.Context, store, kind string) (int64, error) {
	s.runs = append(s.runs, run{store: store, kind: kind})
	return int64(len(s.runs)), s.fail["StartRun"]
}
func (s *fakeStore) FinishRun(_ context.Context, id int64, ok, errs int, last *string) error {
	r := &s.runs[id-1]
	r.ok, r.errors, r.finished = ok, errs, true
	if last != nil {
		r.lastError = *last
	}
	return s.fail["FinishRun"]
}
func (s *fakeStore) RecentlyBlocked(_ context.Context, store string, within time.Duration) (bool, error) {
	if within != domain.BlockedPause {
		return false, fmt.Errorf("unexpected pause %v", within)
	}
	return s.blocked[store], s.fail["RecentlyBlocked"]
}
func (s *fakeStore) LastRun(_ context.Context, kind string) (*time.Time, error) {
	return s.last[kind], s.fail["LastRun:"+kind]
}
func (s *fakeStore) RefreshAllMatches(context.Context) (int, error) {
	s.refreshes++
	return 3, s.fail["RefreshAllMatches"]
}

func newScraper() (*app.Scraper, *fakeStore, *fakeFetch) {
	st, f := newStore(), &fakeFetch{pages: map[string]string{}, errs: map[string]error{}, sitemaps: map[string][]string{}}
	return &app.Scraper{Store: st, Fetch: f, Sources: []app.Source{fakeSource{"cont", true}, fakeSource{"lidl", false}},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}, st, f
}

func target(id int64, store string) domain.ScrapeTarget {
	return domain.ScrapeTarget{ProductID: id, URL: fmt.Sprintf("https://%s/p/%d", store, id)}
}

// ---------- tests ----------

func TestSourcesFor(t *testing.T) {
	s, _, _ := newScraper()
	if all, err := s.SourcesFor(""); err != nil || len(all) != 2 {
		t.Fatalf("all: %v %v", all, err)
	}
	if one, err := s.SourcesFor("lidl"); err != nil || one[0].ID() != "lidl" {
		t.Fatalf("one: %v %v", one, err)
	}
	_, err := s.SourcesFor("aldi")
	wantErr(t, err, `unknown store "aldi"; choose from cont, lidl`)
	if src, ok := s.SourceForURL("https://lidl/p/9"); !ok || src.ID() != "lidl" {
		t.Fatal("url routing")
	}
	if _, ok := s.SourceForURL("https://aldi/p/9"); ok {
		t.Fatal("unknown url")
	}
}

func TestIndexCatalogues(t *testing.T) {
	s, st, f := newScraper()
	f.sitemaps["https://cont/sitemap.xml"] = []string{"https://cont/product-1.xml", "https://cont/category.xml", "https://cont/product-2.xml"}
	f.sitemaps["https://cont/product-1.xml"] = []string{"https://cont/p/1", "https://cont/p/2", "https://cont/about"}
	f.sitemaps["https://cont/product-2.xml"] = []string{"https://cont/p/2", "https://cont/p/3"}
	f.errs["https://lidl/sitemap.xml"] = errors.New("timeout")

	failed, err := s.IndexCatalogues(ctx, s.Sources)
	if err != nil || failed != 1 {
		t.Fatalf("failed %d, %v", failed, err)
	}
	if len(st.entries) != 3 || st.entries[2].SKU != "3" || len(st.deactivated["cont"]) != 3 {
		t.Fatalf("entries %+v, seen %v", st.entries, st.deactivated)
	}
	if st.runs[0] != (run{store: "cont", kind: "index", ok: 3, finished: true}) {
		t.Errorf("cont run %+v", st.runs[0])
	}
	if r := st.runs[1]; r.errors != 1 || r.lastError != "timeout" || !r.finished {
		t.Errorf("lidl run %+v", r)
	}
	if st.refreshes != 1 {
		t.Errorf("refreshes %d", st.refreshes)
	}
}

func TestIndexKeepsProductsWhenSitemapsAreEmpty(t *testing.T) {
	s, st, _ := newScraper()
	if _, err := s.IndexCatalogues(ctx, s.Sources[:1]); err != nil {
		t.Fatal(err)
	}
	if _, called := st.deactivated["cont"]; called {
		t.Fatal("an empty sitemap must not deactivate the whole store")
	}
}

func TestIndexErrors(t *testing.T) {
	for _, m := range []string{"StartRun", "FinishRun", "RefreshAllMatches", "UpsertCatalogue", "DeactivateMissing", "sitemap"} {
		s, st, f := newScraper()
		f.sitemaps["https://cont/sitemap.xml"] = []string{"https://cont/product-1.xml"}
		f.sitemaps["https://cont/product-1.xml"] = []string{"https://cont/p/1"}
		if m == "sitemap" {
			f.errs["https://cont/product-1.xml"] = errors.New("boom")
		} else {
			st.fail[m] = errBoom
		}
		failed, err := s.IndexCatalogues(ctx, s.Sources[:1])
		switch m {
		case "UpsertCatalogue", "DeactivateMissing", "sitemap": // recorded as a failed store
			if err != nil || failed != 1 {
				t.Errorf("%s: %d %v", m, failed, err)
			}
		default:
			if !errors.Is(err, errBoom) {
				t.Errorf("%s: %v", m, err)
			}
		}
	}
	// FinishRun failing after a store failed
	s, st, f := newScraper()
	f.errs["https://cont/sitemap.xml"] = errors.New("down")
	st.fail["FinishRun"] = errBoom
	if _, err := s.IndexCatalogues(ctx, s.Sources[:1]); !errors.Is(err, errBoom) {
		t.Errorf("finish after failure: %v", err)
	}
}

func TestRefreshPrices(t *testing.T) {
	s, st, f := newScraper()
	st.tracked["cont"] = []domain.ScrapeTarget{target(1, "cont"), target(2, "cont"), target(3, "cont")}
	st.backfill["cont"] = []domain.ScrapeTarget{target(3, "cont"), target(4, "cont")}
	st.active["lidl"] = []domain.ScrapeTarget{target(5, "lidl")}
	f.pages["https://cont/p/1"] = "price=0.99"
	f.pages["https://cont/p/2"] = "gone"
	f.errs["https://cont/p/3"] = app.ErrProductGone
	f.pages["https://cont/p/4"] = "<html>changed</html>"
	f.pages["https://lidl/p/5"] = "price=3.79"

	unhealthy, err := s.RefreshPrices(ctx, s.Sources, app.PriceOptions{Backfill: 5})
	if err != nil || unhealthy != 0 {
		t.Fatalf("unhealthy %d, %v", unhealthy, err)
	}
	if len(f.urls) != 5 || f.urls[3] != "https://cont/p/4" {
		t.Fatalf("fetched %v (backfill must skip already-tracked 3)", f.urls)
	}
	if len(st.saved) != 2 || st.saved[1].Store != "lidl" || len(st.gone) != 2 {
		t.Fatalf("saved %+v, gone %v", st.saved, st.gone)
	}
	if r := st.runs[0]; r.ok != 1 || r.errors != 1 || r.lastError != "https://cont/p/4: layout changed" {
		t.Errorf("cont run %+v", r)
	}
	if st.refreshes != 2 {
		t.Errorf("refreshes %d", st.refreshes)
	}
}

func TestRefreshPricesMarksMostlyFailingStoresUnhealthy(t *testing.T) {
	s, st, f := newScraper()
	st.tracked["cont"] = []domain.ScrapeTarget{target(1, "cont"), target(2, "cont"), target(3, "cont")}
	f.errs["https://cont/p/1"] = errors.New("timeout")
	f.errs["https://cont/p/2"] = errors.New("timeout")
	f.pages["https://cont/p/3"] = "price=1"
	unhealthy, err := s.RefreshPrices(ctx, s.Sources[:1], app.PriceOptions{})
	if err != nil || unhealthy != 1 {
		t.Fatalf("unhealthy %d, %v", unhealthy, err)
	}
}

func TestRefreshPricesStopsAfterRepeatedBotChecks(t *testing.T) {
	s, st, f := newScraper()
	for i := int64(1); i <= 10; i++ {
		st.tracked["cont"] = append(st.tracked["cont"], target(i, "cont"))
		f.errs[target(i, "cont").URL] = fmt.Errorf("%w: HTTP 403", app.ErrBlocked)
	}
	f.pages["https://cont/p/1"], f.errs["https://cont/p/1"] = "price=1", nil // a success resets the count
	if _, err := s.RefreshPrices(ctx, s.Sources[:1], app.PriceOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(f.urls) != 1+app.MaxBlocked {
		t.Fatalf("fetched %d pages", len(f.urls))
	}
	r := st.runs[0]
	if r.errors != app.MaxBlocked || !strings.HasPrefix(r.lastError, "stopped after 5 refused requests in a row: https://cont/p/6") {
		t.Fatalf("run %+v", r)
	}
	if st.refreshes != 1 {
		t.Fatal("a saved price should still re-match")
	}
}

func TestRefreshOnlyNew(t *testing.T) {
	s, st, f := newScraper()
	st.unscrapedNew["lidl"] = []domain.ScrapeTarget{target(5, "lidl")}
	f.pages["https://lidl/p/5"] = "price=3.79"
	if _, err := s.RefreshPrices(ctx, s.Sources, app.PriceOptions{OnlyNew: true}); err != nil {
		t.Fatal(err)
	}
	if len(st.runs) != 1 || st.runs[0].store != "lidl" || st.runs[0].kind != "new_prices" {
		t.Fatalf("a store with nothing new gets no run; quick runs are new_prices: %+v", st.runs)
	}
}

func TestRecentlyBlockedStoresAreLeftAlone(t *testing.T) {
	s, st, f := newScraper()
	st.tracked["cont"] = []domain.ScrapeTarget{target(1, "cont")}
	st.active["lidl"] = []domain.ScrapeTarget{target(5, "lidl")}
	f.pages["https://lidl/p/5"] = "price=1"
	st.blocked["cont"] = true
	if _, err := s.RefreshPrices(ctx, s.Sources, app.PriceOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(f.urls) != 1 || f.urls[0] != "https://lidl/p/5" || len(st.runs) != 1 || st.runs[0].kind != "prices" {
		t.Fatalf("fetched %v, runs %+v", f.urls, st.runs)
	}
}

func TestRefreshPricesErrors(t *testing.T) {
	for _, m := range []string{"TrackedProducts", "Unscraped", "RecentlyBlocked", "StartRun", "FinishRun", "RefreshAllMatches", "SaveSnapshot", "Deactivate"} {
		s, st, f := newScraper()
		st.tracked["cont"] = []domain.ScrapeTarget{target(1, "cont"), target(2, "cont")}
		f.pages["https://cont/p/1"] = "price=1"
		f.pages["https://cont/p/2"] = "gone"
		st.fail[m] = errBoom
		_, err := s.RefreshPrices(ctx, s.Sources[:1], app.PriceOptions{Backfill: 1})
		switch m {
		case "SaveSnapshot", "Deactivate": // a failing page is counted, the run goes on
			if err != nil || st.runs[0].errors != 1 || !strings.Contains(st.runs[0].lastError, "boom") {
				t.Errorf("%s: %v %+v", m, err, st.runs)
			}
		default:
			if !errors.Is(err, errBoom) {
				t.Errorf("%s: %v", m, err)
			}
		}
	}
}

func TestScrapeURL(t *testing.T) {
	s, st, f := newScraper()
	f.pages["https://lidl/p/5"] = "price=3.79"
	snap, id, err := s.ScrapeURL(ctx, "https://lidl/p/5", false)
	if err != nil || id != 0 || snap.Price.String() != "3.79" || len(st.saved) != 0 {
		t.Fatalf("dry run: %+v %d %v", snap, id, err)
	}
	if _, id, err := s.ScrapeURL(ctx, "https://lidl/p/5", true); err != nil || id != 1 {
		t.Fatalf("save: %d %v", id, err)
	}
	_, _, err = s.ScrapeURL(ctx, "https://aldi/p/1", false)
	wantErr(t, err, "unsupported URL: https://aldi/p/1")
	f.errs["https://lidl/p/6"] = errBoom
	if _, _, err := s.ScrapeURL(ctx, "https://lidl/p/6", false); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
	f.pages["https://lidl/p/7"] = "junk"
	if _, _, err := s.ScrapeURL(ctx, "https://lidl/p/7", true); err == nil {
		t.Fatal("parse errors are returned")
	}
}

func TestCountProductSitemaps(t *testing.T) {
	s, _, f := newScraper()
	f.sitemaps["https://cont/sitemap.xml"] = []string{"https://cont/product-1.xml", "https://cont/category.xml"}
	all, products, err := s.CountProductSitemaps(ctx, s.Sources[0])
	if err != nil || all != 2 || products != 1 {
		t.Fatalf("%d %d %v", all, products, err)
	}
	f.errs["https://lidl/sitemap.xml"] = errBoom
	if _, _, err := s.CountProductSitemaps(ctx, s.Sources[1]); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
}

func TestSampleProductURLs(t *testing.T) {
	s, _, f := newScraper()
	f.sitemaps["https://cont/sitemap.xml"] = []string{"https://cont/category.xml", "https://cont/product-1.xml", "https://cont/product-2.xml"}
	f.sitemaps["https://cont/product-1.xml"] = []string{"https://cont/about", "https://cont/p/1", "https://cont/p/2", "https://cont/p/3", "https://cont/p/4"}
	if urls, err := s.SampleProductURLs(ctx, s.Sources[0], 2); err != nil || strings.Join(urls, " ") != "https://cont/p/1 https://cont/p/3" {
		t.Fatalf("%q %v", urls, err)
	}
	if urls, _ := s.SampleProductURLs(ctx, s.Sources[0], 9); len(urls) != 4 {
		t.Fatalf("more than listed: %q", urls)
	}
	// no product URL in the first product sitemap: try the next
	f.sitemaps["https://cont/product-1.xml"] = []string{"https://cont/about"}
	f.sitemaps["https://cont/product-2.xml"] = []string{"https://cont/p/9"}
	if urls, err := s.SampleProductURLs(ctx, s.Sources[0], 3); err != nil || len(urls) != 1 || urls[0] != "https://cont/p/9" {
		t.Fatalf("%q %v", urls, err)
	}
	f.sitemaps["https://cont/product-2.xml"] = nil
	if _, err := s.SampleProductURLs(ctx, s.Sources[0], 1); err == nil || !strings.Contains(err.Error(), "no product URL") {
		t.Fatal(err)
	}
	f.errs["https://cont/product-1.xml"] = errBoom
	if _, err := s.SampleProductURLs(ctx, s.Sources[0], 1); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
	f.errs["https://lidl/sitemap.xml"] = errBoom
	if _, err := s.SampleProductURLs(ctx, s.Sources[1], 1); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
}

func TestTick(t *testing.T) {
	lisbon, _ := time.LoadLocation("Europe/Lisbon")
	morning := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	yesterday, earlier := morning.Add(-24*time.Hour), morning.Add(-2*time.Hour)

	// fresh install: index, then the full daily price run
	s, st, _ := newScraper()
	due, err := s.Tick(ctx, morning, 6, lisbon)
	if err != nil || len(due) != 2 || len(st.runs) != 4 || st.runs[0].kind != "index" || st.runs[3].kind != "prices" {
		t.Fatalf("first tick: %v %v %+v", due, err, st.runs)
	}

	// prices already ran today: only favourites added since
	s, st, f := newScraper()
	st.last["index"], st.last["prices"] = &yesterday, &earlier
	st.unscrapedNew["lidl"] = []domain.ScrapeTarget{target(5, "lidl")}
	st.tracked["cont"] = []domain.ScrapeTarget{target(1, "cont")}
	f.pages["https://lidl/p/5"] = "price=1"
	due, err = s.Tick(ctx, morning, 6, lisbon)
	if err != nil || len(due) != 0 || len(f.urls) != 1 || f.urls[0] != "https://lidl/p/5" {
		t.Fatalf("new favourites only: %v %v %v", due, err, f.urls)
	}

	// prices due today: the full run
	s, st, f = newScraper()
	st.last["index"], st.last["prices"] = &yesterday, &yesterday
	st.tracked["cont"] = []domain.ScrapeTarget{target(1, "cont")}
	f.pages["https://cont/p/1"] = "price=1"
	if due, _ := s.Tick(ctx, morning, 6, lisbon); len(due) != 1 || due[0] != "prices" || len(st.saved) != 1 {
		t.Fatalf("daily run: %v %+v", due, st.saved)
	}

	for _, m := range []string{"LastRun:index", "LastRun:prices", "RefreshAllMatches", "StartRun"} {
		s, st, _ := newScraper()
		st.fail[m] = errBoom
		if _, err := s.Tick(ctx, morning, 6, lisbon); !errors.Is(err, errBoom) {
			t.Errorf("%s: %v", m, err)
		}
	}
}

func TestLongErrorsAreTruncated(t *testing.T) {
	s, st, f := newScraper()
	st.tracked["cont"] = []domain.ScrapeTarget{target(1, "cont")}
	f.errs["https://cont/p/1"] = errors.New(strings.Repeat("é", 600))
	if _, err := s.RefreshPrices(ctx, s.Sources[:1], app.PriceOptions{}); err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(st.runs[0].lastError)); n != 500 {
		t.Fatalf("last error has %d runes", n)
	}
}
