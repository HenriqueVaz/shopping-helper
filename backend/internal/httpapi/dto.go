package httpapi

import (
	"fmt"
	"time"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
)

// number is a decimal written as a plain JSON number ("1.99", "2"), so amounts reach the client
// exactly as stored instead of going through a binary float.
type number domain.Decimal

func (n number) MarshalJSON() ([]byte, error) { return []byte(domain.Decimal(n).String()), nil }

// UnmarshalJSON accepts a plain JSON number with at most four decimal places' worth of precision kept
// (more is rounded); exponents and strings are rejected. null leaves the value unchanged.
func (n *number) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	d, ok := domain.ParseDecimal(string(b))
	if !ok {
		return fmt.Errorf("invalid number %s", b)
	}
	*n = number(d)
	return nil
}

func toNum(d *domain.Decimal) *number { return (*number)(d) }

func fromNum(n *number) *domain.Decimal { return (*domain.Decimal)(n) }

// The JSON shapes below are the contract with web/app.js. Change them together.

type storeJSON struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	BaseURL       string `json:"base_url"`
	FullCatalogue bool   `json:"full_catalogue"`
}

type priceJSON struct {
	ScrapedAt    time.Time  `json:"scraped_at"`
	Price        *number    `json:"price"`
	RegularPrice *number    `json:"regular_price,omitempty"`
	UnitPrice    *number    `json:"unit_price,omitempty"`
	Unit         *string    `json:"unit,omitempty"`
	OnPromo      bool       `json:"on_promo"`
	PromoLabel   *string    `json:"promo_label,omitempty"`
	PromoEnds    *time.Time `json:"promo_ends,omitempty"`
	Available    bool       `json:"available"`
}

type productJSON struct {
	ID        int64      `json:"id"`
	StoreID   string     `json:"store_id"`
	SKU       string     `json:"sku"`
	URL       string     `json:"url"`
	Name      string     `json:"name"`
	Brand     *string    `json:"brand,omitempty"`
	EAN       *string    `json:"ean,omitempty"`
	Category  *string    `json:"category,omitempty"`
	ImageURL  *string    `json:"image_url,omitempty"`
	Quantity  *number    `json:"quantity,omitempty"`
	Unit      *string    `json:"unit,omitempty"`
	Latest    *priceJSON `json:"latest,omitempty"`
	Score     float64    `json:"score,omitempty"`
	Rank      int        `json:"rank,omitempty"`
	Pinned    bool       `json:"pinned,omitempty"`
	MatchedBy string     `json:"matched_by,omitempty"`
	Manual    bool       `json:"manual,omitempty"`
}

type itemJSON struct {
	ID         int64         `json:"id"`
	Name       string        `json:"name"`
	Query      *string       `json:"query,omitempty"`
	Unit       *string       `json:"unit,omitempty"`
	Preference string        `json:"preference"`
	Quantity   int           `json:"quantity"`
	CreatedAt  time.Time     `json:"created_at"`
	Products   []productJSON `json:"products"`
	Excluded   int           `json:"excluded"`
}

type offerJSON struct {
	Product    productJSON `json:"product"`
	Compare    number      `json:"compare"`
	CompareBy  string      `json:"compare_by"`
	Comparable bool        `json:"comparable"`
}

type storeBestJSON struct {
	StoreID      string      `json:"store_id"`
	Offer        offerJSON   `json:"offer"`
	Total        number      `json:"total"`
	Alternatives []offerJSON `json:"alternatives"`
	Matches      int         `json:"matches"`
}

type comparisonJSON struct {
	Item       itemJSON        `json:"item"`
	Cheapest   *offerJSON      `json:"cheapest"`
	ByStore    []storeBestJSON `json:"by_store"`
	CompareBy  string          `json:"compare_by"`
	Unit       string          `json:"unit,omitempty"`
	Savings    *number         `json:"savings,omitempty"`
	SavingsPct *number         `json:"savings_pct,omitempty"`
	Unpriced   int             `json:"unpriced"`
	RefAmount  *number         `json:"ref_amount,omitempty"`
}

type basketStoreJSON struct {
	StoreID  string `json:"store_id"`
	Total    number `json:"total"`
	Covered  int    `json:"covered"`
	Missing  int    `json:"missing"`
	Cheapest int    `json:"cheapest"`
}

type basketJSON struct {
	Stores  []basketStoreJSON `json:"stores"`
	BestMix number            `json:"best_mix"`
	Items   int               `json:"items"`
}

type runJSON struct {
	StoreID    string     `json:"store_id"`
	Kind       string     `json:"kind"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	OK         int        `json:"ok"`
	Errors     int        `json:"errors"`
	LastError  *string    `json:"last_error,omitempty"`
	Healthy    bool       `json:"healthy"`
}

type healthJSON struct {
	OK              bool      `json:"ok"`
	ScrapersHealthy bool      `json:"scrapers_healthy"`
	Runs            []runJSON `json:"runs"`
}

type productDetailJSON struct {
	Product productJSON `json:"product"`
	History []priceJSON `json:"history"`
}

// ---------- requests ----------

type itemRequest struct {
	Name       *string `json:"name"`
	Query      *string `json:"query"`
	Unit       *string `json:"unit"`
	Preference *string `json:"preference"`
	Quantity   *int    `json:"quantity"`
	ProductIDs []int64 `json:"product_ids"`
}

func (r itemRequest) toDomain() domain.ItemInput {
	return domain.ItemInput{Name: r.Name, Query: r.Query, Unit: r.Unit, Preference: r.Preference, Quantity: r.Quantity, ProductIDs: r.ProductIDs}
}

type productRef struct {
	ProductID int64 `json:"product_id"`
}

type manualPriceRequest struct {
	StoreID  string  `json:"store_id"`
	Name     string  `json:"name"`
	Price    number  `json:"price"`
	Quantity *number `json:"quantity"`
	Unit     *string `json:"unit"`
	PerUnit  bool    `json:"per_unit"`
}

func (r manualPriceRequest) toDomain() domain.ManualPrice {
	return domain.ManualPrice{StoreID: r.StoreID, Name: r.Name, Price: domain.Decimal(r.Price), Quantity: fromNum(r.Quantity), Unit: r.Unit, PerUnit: r.PerUnit}
}

type bulkRequest struct {
	Text  string   `json:"text"`
	Names []string `json:"names"`
}

type bulkResponse struct {
	Created []int64 `json:"created"`
}

// ---------- mapping ----------

func mapSlice[T, U any](in []T, f func(T) U) []U {
	out := make([]U, len(in))
	for i, v := range in {
		out[i] = f(v)
	}
	return out
}

func toStore(s domain.Store) storeJSON {
	return storeJSON{ID: s.ID, Name: s.Name, BaseURL: s.BaseURL, FullCatalogue: s.FullCatalogue}
}

func toPrice(p domain.Price) priceJSON {
	return priceJSON{ScrapedAt: p.ScrapedAt, Price: toNum(p.Price), RegularPrice: toNum(p.RegularPrice), UnitPrice: toNum(p.UnitPrice),
		Unit: p.Unit, OnPromo: p.OnPromo, PromoLabel: p.PromoLabel, PromoEnds: p.PromoEnds, Available: p.Available}
}

func toProduct(p domain.Product) productJSON {
	out := productJSON{ID: p.ID, StoreID: p.StoreID, SKU: p.SKU, URL: p.URL, Name: p.Name, Brand: p.Brand, EAN: p.EAN,
		Category: p.Category, ImageURL: p.ImageURL, Quantity: toNum(p.Quantity), Unit: p.Unit, Score: p.Score, Rank: p.Rank,
		Pinned: p.Pinned, MatchedBy: p.MatchedBy, Manual: p.Manual}
	if p.Latest != nil {
		l := toPrice(*p.Latest)
		out.Latest = &l
	}
	return out
}

func toItem(it domain.Item) itemJSON {
	return itemJSON{ID: it.ID, Name: it.Name, Query: it.Query, Unit: it.Unit, Preference: it.Preference,
		Quantity: it.Quantity, CreatedAt: it.CreatedAt, Products: mapSlice(it.Products, toProduct), Excluded: it.Excluded}
}

func toOffer(o domain.Offer) offerJSON {
	return offerJSON{Product: toProduct(o.Product), Compare: number(o.Compare), CompareBy: o.CompareBy, Comparable: o.Comparable}
}

func toStoreBest(sb domain.StoreBest) storeBestJSON {
	return storeBestJSON{StoreID: sb.StoreID, Offer: toOffer(sb.Offer), Total: number(sb.Total),
		Alternatives: mapSlice(sb.Alternatives, toOffer), Matches: sb.Matches}
}

func toComparison(c domain.Comparison) comparisonJSON {
	out := comparisonJSON{Item: toItem(c.Item), ByStore: mapSlice(c.ByStore, toStoreBest), CompareBy: c.CompareBy,
		Unit: c.Unit, Savings: toNum(c.Savings), SavingsPct: toNum(c.SavingsPct), Unpriced: c.Unpriced, RefAmount: toNum(c.RefAmount)}
	if c.Cheapest != nil {
		o := toOffer(*c.Cheapest)
		out.Cheapest = &o
	}
	return out
}

func toBasket(b domain.Basket) basketJSON {
	return basketJSON{BestMix: number(b.BestMix), Items: b.Items, Stores: mapSlice(b.Stores, func(s domain.BasketStore) basketStoreJSON {
		return basketStoreJSON{StoreID: s.StoreID, Total: number(s.Total), Covered: s.Covered, Missing: s.Missing, Cheapest: s.Cheapest}
	})}
}

func toHealth(h app.Health) healthJSON {
	return healthJSON{OK: true, ScrapersHealthy: h.ScrapersHealthy, Runs: mapSlice(h.Runs, func(r domain.RunStatus) runJSON {
		return runJSON{StoreID: r.StoreID, Kind: r.Kind, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, OK: r.OK,
			Errors: r.Errors, LastError: r.LastError, Healthy: r.Healthy}
	})}
}

func toProductDetail(d app.ProductDetail) productDetailJSON {
	return productDetailJSON{Product: toProduct(d.Product), History: mapSlice(d.History, toPrice)}
}
