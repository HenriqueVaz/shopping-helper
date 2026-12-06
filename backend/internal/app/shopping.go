package app

import (
	"context"
	"strings"
	"time"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
)

// Limits applied when the caller asks for none or too many.
const (
	DefaultSearchLimit   = 30
	MaxSearchLimit       = 100
	DefaultPromoLimit    = 200
	MaxPromoLimit        = 500
	DefaultHistoryDays   = 90
	MaxHistoryDays       = 730
	suggestionCandidates = 60
	maxSuggestions       = 20
)

// Shopping is the API's use cases: browsing the catalogue and managing the shopping list.
type Shopping struct {
	Catalogue Catalogue
	Items     Items
	Now       func() time.Time
}

// NewShopping wires the use cases to their ports, with the real clock.
func NewShopping(c Catalogue, i Items) *Shopping {
	return &Shopping{Catalogue: c, Items: i, Now: time.Now}
}

// Health is the scraper status per store and kind.
type Health struct {
	ScrapersHealthy bool
	Runs            []domain.RunStatus
}

// Health reports the latest scraper runs and whether every store's prices are fresh.
func (s *Shopping) Health(ctx context.Context) (Health, error) {
	runs, err := s.Catalogue.LatestRuns(ctx)
	if err != nil {
		return Health{}, err
	}
	return Health{ScrapersHealthy: domain.AssessRuns(runs, s.Now()), Runs: runs}, nil
}

// Stores lists the supermarkets.
func (s *Shopping) Stores(ctx context.Context) ([]domain.Store, error) {
	return s.Catalogue.Stores(ctx)
}

// SearchProducts finds catalogue products; an empty query finds nothing.
func (s *Shopping) SearchProducts(ctx context.Context, q ProductQuery) ([]domain.Product, error) {
	q.Text = strings.TrimSpace(q.Text)
	if q.Text == "" {
		return []domain.Product{}, nil
	}
	q.Limit = clamp(q.Limit, MaxSearchLimit, DefaultSearchLimit)
	return s.Catalogue.SearchProducts(ctx, q)
}

// ProductDetail is a product and its price history.
type ProductDetail struct {
	Product domain.Product
	History []domain.Price
}

// ProductDetail returns a product with its prices over the last days.
func (s *Shopping) ProductDetail(ctx context.Context, id int64, days int) (ProductDetail, error) {
	p, err := s.Catalogue.Product(ctx, id)
	if err != nil {
		return ProductDetail{}, err
	}
	hist, err := s.Catalogue.PriceHistory(ctx, id, clamp(days, MaxHistoryDays, DefaultHistoryDays))
	if err != nil {
		return ProductDetail{}, err
	}
	return ProductDetail{Product: p, History: hist}, nil
}

// Promotions lists current promotions, most discounted first.
func (s *Shopping) Promotions(ctx context.Context, f PromoFilter) ([]domain.Product, error) {
	f.Limit = clamp(f.Limit, MaxPromoLimit, DefaultPromoLimit)
	return s.Catalogue.Promotions(ctx, f)
}

func clamp(n, max, def int) int {
	if n <= 0 || n > max {
		return def
	}
	return n
}
