package app

import (
	"context"
	"errors"
	"time"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
)

// Errors a Fetcher or a Source reports so the scraper can react to them.
var (
	// ErrProductGone means the store no longer sells the product (HTTP 404, or a "not found" page).
	ErrProductGone = errors.New("product no longer sold")
	// ErrBlocked means the store refused the request with a bot check.
	ErrBlocked = errors.New("blocked by a bot check")
)

// Fetcher downloads pages politely (one at a time, with a delay and retries).
type Fetcher interface {
	// Page returns a page's HTML. It returns ErrProductGone for a 404 and ErrBlocked for a bot check.
	Page(ctx context.Context, url string) (string, error)
	// SitemapURLs returns the <loc> URLs of a sitemap (gzipped or not).
	SitemapURLs(ctx context.Context, url string) ([]string, error)
}

// Source is one store's website: where its catalogue is and how to read its product pages.
type Source interface {
	ID() string
	// FullCatalogue is false when the store only publishes some products (Lidl's offers), so
	// every active product is refreshed rather than only the tracked ones.
	FullCatalogue() bool
	SitemapIndex() string
	ProductSitemaps(sitemaps []string) []string
	// CatalogueEntry recognises a product URL from a sitemap.
	CatalogueEntry(url string) (domain.CatalogueEntry, bool)
	// ParseProduct reads a product page. It returns ErrProductGone for a delisted product.
	ParseProduct(html, url string) (domain.ProductSnapshot, error)
}

// ScrapeStore stores what the scraper finds and decides what it should fetch.
type ScrapeStore interface {
	// UpsertCatalogue adds new products from sitemaps and marks known ones as seen.
	UpsertCatalogue(ctx context.Context, entries []domain.CatalogueEntry) (int, error)
	// DeactivateMissing hides a store's scraped products that are no longer in its sitemaps.
	DeactivateMissing(ctx context.Context, storeID string, seenSKUs []string) (int, error)
	// SaveSnapshot records a product page and its price; it returns the product id.
	SaveSnapshot(ctx context.Context, s domain.ProductSnapshot) (int64, error)
	// Deactivate hides a product the store no longer sells.
	Deactivate(ctx context.Context, productID int64) error
	// TrackedProducts are the products to refresh daily: matched to an item, or a barcode twin.
	TrackedProducts(ctx context.Context, storeID string) ([]domain.ScrapeTarget, error)
	// TrackedUnscraped are tracked products that were never scraped (e.g. a favourite added today).
	TrackedUnscraped(ctx context.Context, storeID string) ([]domain.ScrapeTarget, error)
	// AllActive is every active scraped product of a store.
	AllActive(ctx context.Context, storeID string) ([]domain.ScrapeTarget, error)
	// Unscraped is up to limit active products of a store that were never scraped.
	Unscraped(ctx context.Context, storeID string, limit int) ([]domain.ScrapeTarget, error)
	StartRun(ctx context.Context, storeID, kind string) (int64, error)
	FinishRun(ctx context.Context, runID int64, ok, errors int, lastError *string) error
	// RecentlyBlocked reports whether the store's latest price run (daily or quick) gave up on
	// bot checks less than within ago.
	RecentlyBlocked(ctx context.Context, storeID string, within time.Duration) (bool, error)
	// LastRun is when the latest finished run of a kind started, across stores (nil if never).
	LastRun(ctx context.Context, kind string) (*time.Time, error)
	// RefreshAllMatches re-matches every item against the catalogue; it returns the match count.
	RefreshAllMatches(ctx context.Context) (int, error)
}
