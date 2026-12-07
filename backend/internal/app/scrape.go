package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
)

// MaxBlocked is how many bot checks in a row make the scraper give up on a store for the run.
const MaxBlocked = 5

// StoppedPrefix starts the last error of a run that gave up on bot checks; RecentlyBlocked and
// migration 005 look for it.
const StoppedPrefix = "stopped after"

const maxErrorLen = 500

// Scraper is the scraping use cases: indexing catalogues, refreshing prices and scheduling both.
type Scraper struct {
	Store   ScrapeStore
	Fetch   Fetcher
	Sources []Source
	Log     *slog.Logger
}

// SourcesFor returns the source with this id, or every source when id is empty.
func (s *Scraper) SourcesFor(id string) ([]Source, error) {
	if id == "" {
		return s.Sources, nil
	}
	ids := make([]string, len(s.Sources))
	for i, src := range s.Sources {
		if src.ID() == id {
			return []Source{src}, nil
		}
		ids[i] = src.ID()
	}
	return nil, domain.Invalid(fmt.Sprintf("unknown store %q; choose from %s", id, strings.Join(ids, ", ")))
}

// SourceForURL returns the source whose product URLs look like url.
func (s *Scraper) SourceForURL(url string) (Source, bool) {
	for _, src := range s.Sources {
		if _, ok := src.CatalogueEntry(url); ok {
			return src, true
		}
	}
	return nil, false
}

// IndexCatalogues refreshes each store's catalogue from its sitemaps, then re-matches every item.
// A failing store is recorded and skipped; it returns how many stores failed.
func (s *Scraper) IndexCatalogues(ctx context.Context, sources []Source) (int, error) {
	failed := 0
	for _, src := range sources {
		run, err := s.Store.StartRun(ctx, src.ID(), domain.JobIndex)
		if err != nil {
			return failed, err
		}
		n, gone, err := s.indexOne(ctx, src)
		if err != nil {
			failed++
			s.Log.Error("index failed", "store", src.ID(), "err", err)
			if err := s.Store.FinishRun(ctx, run, 0, 1, truncated(err.Error())); err != nil {
				return failed, err
			}
			continue
		}
		if err := s.Store.FinishRun(ctx, run, n, 0, nil); err != nil {
			return failed, err
		}
		s.Log.Info("catalogue indexed", "store", src.ID(), "products", n, "deactivated", gone)
	}
	n, err := s.Store.RefreshAllMatches(ctx)
	if err != nil {
		return failed, err
	}
	s.Log.Info("re-matched shopping-list items", "matches", n)
	return failed, nil
}

func (s *Scraper) indexOne(ctx context.Context, src Source) (n, gone int, err error) {
	index, err := s.Fetch.SitemapURLs(ctx, src.SitemapIndex())
	if err != nil {
		return 0, 0, err
	}
	sitemaps := src.ProductSitemaps(index)
	s.Log.Info("product sitemaps", "store", src.ID(), "count", len(sitemaps))
	var entries []domain.CatalogueEntry
	seen := map[string]bool{}
	skus := []string{}
	for _, sm := range sitemaps {
		urls, err := s.Fetch.SitemapURLs(ctx, sm)
		if err != nil {
			return 0, 0, err
		}
		for _, u := range urls {
			if e, ok := src.CatalogueEntry(u); ok && !seen[e.SKU] {
				seen[e.SKU] = true
				entries = append(entries, e)
				skus = append(skus, e.SKU)
			}
		}
	}
	if n, err = s.Store.UpsertCatalogue(ctx, entries); err != nil {
		return 0, 0, err
	}
	if len(entries) > 0 { // an empty sitemap is more likely a fault than an empty store
		if gone, err = s.Store.DeactivateMissing(ctx, src.ID(), skus); err != nil {
			return 0, 0, err
		}
	}
	return n, gone, nil
}

// PriceOptions narrows a price run.
type PriceOptions struct {
	Backfill int  // also scrape up to this many never-scraped products per store
	OnlyNew  bool // only tracked products that were never scraped (e.g. a favourite added today)
}

// RefreshPrices fetches the current price of each store's tracked products. A store is unhealthy
// when more than half its pages fail; it returns how many stores were.
func (s *Scraper) RefreshPrices(ctx context.Context, sources []Source, opt PriceOptions) (int, error) {
	unhealthy := 0
	for _, src := range sources {
		targets, err := s.priceTargets(ctx, src, opt)
		if err != nil {
			return unhealthy, err
		}
		if opt.OnlyNew && len(targets) == 0 {
			continue
		}
		blocked, err := s.Store.RecentlyBlocked(ctx, src.ID(), domain.BlockedPause)
		if err != nil {
			return unhealthy, err
		}
		if blocked {
			s.Log.Info("refused us with a bot check recently; not trying again yet", "store", src.ID())
			continue
		}
		kind := domain.JobPrices
		if opt.OnlyNew {
			kind = domain.JobNewPrices
		}
		run, err := s.Store.StartRun(ctx, src.ID(), kind)
		if err != nil {
			return unhealthy, err
		}
		r := s.scrapeAll(ctx, src, targets)
		if err := s.Store.FinishRun(ctx, run, r.ok, r.errors, r.lastError); err != nil {
			return unhealthy, err
		}
		s.Log.Info("prices refreshed", "store", src.ID(), "saved", r.ok, "delisted", r.gone, "errors", r.errors, "of", len(targets))
		if len(targets) > 0 && r.errors*2 > len(targets) {
			unhealthy++
		}
		if r.ok > 0 || r.gone > 0 {
			// scraped pages add categories and sizes, which can change what matches an item
			if _, err := s.Store.RefreshAllMatches(ctx); err != nil {
				return unhealthy, err
			}
		}
	}
	return unhealthy, nil
}

func (s *Scraper) priceTargets(ctx context.Context, src Source, opt PriceOptions) ([]domain.ScrapeTarget, error) {
	var targets []domain.ScrapeTarget
	var err error
	switch {
	case opt.OnlyNew:
		targets, err = s.Store.TrackedUnscraped(ctx, src.ID())
	case src.FullCatalogue():
		targets, err = s.Store.TrackedProducts(ctx, src.ID())
	default:
		targets, err = s.Store.AllActive(ctx, src.ID()) // offers-only stores are small: refresh all
	}
	if err != nil || opt.Backfill <= 0 {
		return targets, err
	}
	extra, err := s.Store.Unscraped(ctx, src.ID(), opt.Backfill)
	if err != nil {
		return nil, err
	}
	known := map[int64]bool{}
	for _, t := range targets {
		known[t.ProductID] = true
	}
	for _, t := range extra {
		if !known[t.ProductID] {
			targets = append(targets, t)
		}
	}
	return targets, nil
}

type runResult struct {
	ok, errors, gone int
	lastError        *string
}

func (s *Scraper) scrapeAll(ctx context.Context, src Source, targets []domain.ScrapeTarget) runResult {
	var r runResult
	blocked := 0
	for _, t := range targets {
		err := s.scrapeOne(ctx, src, t.URL)
		switch {
		case err == nil:
			r.ok++
			blocked = 0
		case errors.Is(err, ErrProductGone):
			if derr := s.Store.Deactivate(ctx, t.ProductID); derr != nil {
				r.errors++
				r.lastError = truncated(t.URL + ": " + derr.Error())
				continue
			}
			r.gone++
			s.Log.Info("no longer sold, marked inactive", "url", t.URL)
		case errors.Is(err, ErrBlocked):
			r.errors++
			blocked++
			r.lastError = truncated(t.URL + ": " + err.Error())
			s.Log.Warn("refused", "url", t.URL, "err", err)
			if blocked >= MaxBlocked {
				// don't keep knocking on a door that's closed to us
				r.lastError = truncated(fmt.Sprintf("%s %d refused requests in a row: %s", StoppedPrefix, blocked, *r.lastError))
				s.Log.Warn("giving up on store for this run", "store", src.ID())
				return r
			}
		default:
			r.errors++
			r.lastError = truncated(t.URL + ": " + err.Error())
			s.Log.Warn("scrape failed", "url", t.URL, "err", err)
		}
	}
	return r
}

func (s *Scraper) scrapeOne(ctx context.Context, src Source, url string) error {
	html, err := s.Fetch.Page(ctx, url)
	if err != nil {
		return err
	}
	snap, err := src.ParseProduct(html, url)
	if err != nil {
		return err
	}
	_, err = s.Store.SaveSnapshot(ctx, snap)
	return err
}

// ScrapeURL fetches and parses one product page; with save it is stored too (product id > 0).
func (s *Scraper) ScrapeURL(ctx context.Context, url string, save bool) (domain.ProductSnapshot, int64, error) {
	src, ok := s.SourceForURL(url)
	if !ok {
		return domain.ProductSnapshot{}, 0, domain.Invalid("unsupported URL: " + url)
	}
	html, err := s.Fetch.Page(ctx, url)
	if err != nil {
		return domain.ProductSnapshot{}, 0, err
	}
	snap, err := src.ParseProduct(html, url)
	if err != nil || !save {
		return snap, 0, err
	}
	id, err := s.Store.SaveSnapshot(ctx, snap)
	return snap, id, err
}

// CountProductSitemaps reads a store's sitemap index and returns how many product sitemaps it
// lists (a cheap live check that the store is reachable and its layout unchanged).
func (s *Scraper) CountProductSitemaps(ctx context.Context, src Source) (all, products int, err error) {
	index, err := s.Fetch.SitemapURLs(ctx, src.SitemapIndex())
	if err != nil {
		return 0, 0, err
	}
	return len(index), len(src.ProductSitemaps(index)), nil
}

// SampleProductURLs returns up to n product URLs from the store's first product sitemap that lists
// any, spread evenly through it, for live checks that need pages the store sells today (Lidl's
// offers come and go, and its sitemap keeps some that have ended).
func (s *Scraper) SampleProductURLs(ctx context.Context, src Source, n int) ([]string, error) {
	index, err := s.Fetch.SitemapURLs(ctx, src.SitemapIndex())
	if err != nil {
		return nil, err
	}
	for _, sm := range src.ProductSitemaps(index) {
		urls, err := s.Fetch.SitemapURLs(ctx, sm)
		if err != nil {
			return nil, err
		}
		products := []string{}
		for _, u := range urls {
			if _, ok := src.CatalogueEntry(u); ok {
				products = append(products, u)
			}
		}
		if len(products) == 0 {
			continue
		}
		n = min(n, len(products))
		out := make([]string, n)
		for i := range out {
			out[i] = products[i*len(products)/n]
		}
		return out, nil
	}
	return nil, fmt.Errorf("%s: no product URL in its sitemaps", src.ID())
}

// Tick runs whatever is due: the weekly catalogue index, the daily price run after hour (local
// time in loc), or else a price run for favourites added since the last one. It returns the jobs
// that were due.
func (s *Scraper) Tick(ctx context.Context, now time.Time, hour int, loc *time.Location) ([]string, error) {
	lastIndex, err := s.Store.LastRun(ctx, domain.JobIndex)
	if err != nil {
		return nil, err
	}
	lastPrices, err := s.Store.LastRun(ctx, domain.JobPrices)
	if err != nil {
		return nil, err
	}
	due := domain.DueJobs(now, lastIndex, lastPrices, hour, loc)
	opt := PriceOptions{OnlyNew: true}
	for _, job := range due {
		switch job {
		case domain.JobIndex:
			s.Log.Info("catalogue index is due")
			if _, err := s.IndexCatalogues(ctx, s.Sources); err != nil {
				return due, err
			}
		case domain.JobPrices:
			s.Log.Info("daily prices are due")
			opt.OnlyNew = false
		}
	}
	_, err = s.RefreshPrices(ctx, s.Sources, opt)
	return due, err
}

func truncated(s string) *string {
	if r := []rune(s); len(r) > maxErrorLen {
		s = string(r[:maxErrorLen])
	}
	return &s
}
