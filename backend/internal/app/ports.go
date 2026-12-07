// Package app holds shopping-helper's use cases and the ports (interfaces) they need. Adapters
// implement the ports; delivery code (HTTP, CLI) calls the use cases and never the adapters.
package app

import (
	"context"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
)

// ProductQuery searches the catalogue: every word must appear in the name or brand.
type ProductQuery struct {
	Text    string
	StoreID string // empty = all stores
	Limit   int
}

// PromoFilter selects products whose latest price is a promotion.
type PromoFilter struct {
	UserID         int64
	FavouritesOnly bool // only products linked to the user's items, and their barcode twins
	StoreID        string
	Limit          int
}

// Catalogue reads stores, products, prices and scraper runs.
type Catalogue interface {
	Stores(ctx context.Context) ([]domain.Store, error)
	SearchProducts(ctx context.Context, q ProductQuery) ([]domain.Product, error)
	Product(ctx context.Context, id int64) (domain.Product, error)
	PriceHistory(ctx context.Context, productID int64, days int) ([]domain.Price, error)
	Promotions(ctx context.Context, f PromoFilter) ([]domain.Product, error)
	LatestRuns(ctx context.Context) ([]domain.RunStatus, error)
}

// Items stores shopping-list items and their links to products. Every method is scoped by user
// and returns domain.ErrNotFound for an item the user does not own. Changing an item or its links
// re-matches it against the catalogue.
type Items interface {
	Items(ctx context.Context, userID int64) ([]domain.Item, error)
	CreateItem(ctx context.Context, userID int64, in domain.ItemInput) (int64, error)
	UpdateItem(ctx context.Context, userID, itemID int64, in domain.ItemInput) error
	DeleteItem(ctx context.Context, userID, itemID int64) error
	LinkProduct(ctx context.Context, userID, itemID, productID int64) error
	UnlinkProduct(ctx context.Context, userID, itemID, productID int64) error
	ExcludeProduct(ctx context.Context, userID, itemID, productID int64) error
	ClearExclusions(ctx context.Context, userID, itemID int64) error
	SetManualPrice(ctx context.Context, userID, itemID int64, m domain.ManualPrice) error
	// Candidates returns products in other stores that could be equivalent to the item's products.
	Candidates(ctx context.Context, itemID int64, limit int) ([]domain.Product, error)
}
