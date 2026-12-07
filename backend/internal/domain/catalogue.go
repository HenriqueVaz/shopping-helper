// Package domain holds shopping-helper's entities and pure rules: products and their prices, shopping
// list items, the cheapest-offer comparison and the basket. It depends on the standard library only.
package domain

import (
	"errors"
	"time"
)

// ErrNotFound means the entity does not exist or does not belong to the user.
var ErrNotFound = errors.New("not found")

// ValidationError is input that breaks a rule. Its message is safe to show to the user.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// Invalid returns a ValidationError with the given message.
func Invalid(msg string) error { return &ValidationError{Msg: msg} }

// Store is a supermarket chain.
type Store struct {
	ID            string
	Name          string
	BaseURL       string
	FullCatalogue bool // false when the store only publishes some products (e.g. Lidl's offers)
}

// Price is one price observation of a product.
type Price struct {
	ScrapedAt    time.Time
	Price        *float64 // what you pay now; nil when unavailable
	RegularPrice *float64 // price before discount, only when on promotion
	UnitPrice    *float64 // price per kg / l / un
	Unit         *string
	OnPromo      bool
	PromoLabel   *string
	PromoEnds    *time.Time
	Available    bool
}

// Product is one product page at a store, with its latest price.
type Product struct {
	ID        int64
	StoreID   string
	SKU       string
	URL       string
	Name      string
	Brand     *string
	EAN       *string
	Category  *string
	ImageURL  *string
	Quantity  *float64 // pack size in Unit
	Unit      *string  // kg, l or un
	Latest    *Price
	Score     float64 // search / suggestion relevance
	Rank      int     // position among an item's matches in its store
	Pinned    bool
	MatchedBy string // "barcode" or "name" for suggestions
	Manual    bool   // price typed in by the user, not scraped
}

// RunStatus is the latest scraper run of one kind for one store.
type RunStatus struct {
	StoreID    string
	Kind       string // "index" or "prices"
	StartedAt  time.Time
	FinishedAt *time.Time
	OK         int
	Errors     int
	LastError  *string
	Healthy    bool
}

// MaxRunAge is how old the latest run may be before the store counts as unhealthy.
const MaxRunAge = 36 * time.Hour

// AssessRuns marks each run healthy when it finished recently with at most half its pages failing,
// and reports whether every price run is healthy.
func AssessRuns(runs []RunStatus, now time.Time) bool {
	all := true
	for i := range runs {
		r := &runs[i]
		total := r.OK + r.Errors
		r.Healthy = r.FinishedAt != nil && (total == 0 || r.Errors*2 <= total) && now.Sub(r.StartedAt) < MaxRunAge
		if r.Kind == "prices" && !r.Healthy {
			all = false
		}
	}
	return all
}
