// Package match decides which equivalent product is cheapest and ranks equivalence suggestions.
package match

import (
	"math"
	"sort"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/store"
)

// Offer is one product of an item with the figure used to compare it.
type Offer struct {
	Product   store.Product `json:"product"`
	Compare   float64       `json:"compare"`    // value used for ranking (unit price or shelf price)
	CompareBy string        `json:"compare_by"` // "unit_price" or "price"
}

type StoreBest struct {
	StoreID string  `json:"store_id"`
	Offer   Offer   `json:"offer"`
	Total   float64 `json:"total"` // price x item quantity
}

type Comparison struct {
	Item      store.Item  `json:"item"`
	Cheapest  *Offer      `json:"cheapest"`
	ByStore   []StoreBest `json:"by_store"`
	CompareBy string      `json:"compare_by"`
	Savings   *float64    `json:"savings,omitempty"` // cheapest vs most expensive store, for the item quantity
}

// Compare picks the cheapest equivalent. When every priced product has a unit price in the same unit,
// it compares price per kg/l/un ("cheapest equivalent"); otherwise it falls back to shelf price.
func Compare(it store.Item) Comparison {
	priced := []store.Product{}
	for _, p := range it.Products {
		if p.Latest != nil && p.Latest.Available && p.Latest.Price != nil {
			priced = append(priced, p)
		}
	}
	by := "price"
	if len(priced) > 0 {
		by = "unit_price"
		var unit string
		for _, p := range priced {
			if p.Latest.UnitPrice == nil || p.Latest.Unit == nil {
				by = "price"
				break
			}
			if unit == "" {
				unit = *p.Latest.Unit
			} else if unit != *p.Latest.Unit {
				by = "price"
				break
			}
		}
	}
	offers := make([]Offer, 0, len(priced))
	for _, p := range priced {
		v := *p.Latest.Price
		if by == "unit_price" {
			v = *p.Latest.UnitPrice
		}
		offers = append(offers, Offer{Product: p, Compare: v, CompareBy: by})
	}
	sort.SliceStable(offers, func(i, j int) bool { return offers[i].Compare < offers[j].Compare })

	c := Comparison{Item: it, CompareBy: by, ByStore: []StoreBest{}}
	if len(offers) == 0 {
		return c
	}
	c.Cheapest = &offers[0]
	seen := map[string]bool{}
	for _, o := range offers {
		if seen[o.Product.StoreID] {
			continue
		}
		seen[o.Product.StoreID] = true
		c.ByStore = append(c.ByStore, StoreBest{
			StoreID: o.Product.StoreID,
			Offer:   o,
			Total:   round2(*o.Product.Latest.Price * float64(it.Quantity)),
		})
	}
	if len(c.ByStore) > 1 {
		lo, hi := math.Inf(1), math.Inf(-1)
		for _, sb := range c.ByStore {
			lo, hi = math.Min(lo, sb.Total), math.Max(hi, sb.Total)
		}
		s := round2(hi - lo)
		c.Savings = &s
	}
	return c
}

// Basket totals the cheapest option per store across all items, plus the best mix across stores.
type Basket struct {
	Stores  []BasketStore `json:"stores"`
	BestMix float64       `json:"best_mix"`
	Items   int           `json:"items"`
}

type BasketStore struct {
	StoreID string  `json:"store_id"`
	Total   float64 `json:"total"`
	Covered int     `json:"covered"` // how many items this store has a price for
	Missing int     `json:"missing"`
}

func BuildBasket(cs []Comparison) Basket {
	totals := map[string]*BasketStore{}
	b := Basket{Items: len(cs), Stores: []BasketStore{}}
	for _, c := range cs {
		if c.Cheapest != nil {
			b.BestMix += *c.Cheapest.Product.Latest.Price * float64(c.Item.Quantity)
		}
		for _, sb := range c.ByStore {
			t := totals[sb.StoreID]
			if t == nil {
				t = &BasketStore{StoreID: sb.StoreID}
				totals[sb.StoreID] = t
			}
			t.Total += sb.Total
			t.Covered++
		}
	}
	for _, t := range totals {
		t.Total = round2(t.Total)
		t.Missing = len(cs) - t.Covered
		b.Stores = append(b.Stores, *t)
	}
	sort.Slice(b.Stores, func(i, j int) bool {
		if b.Stores[i].Covered != b.Stores[j].Covered {
			return b.Stores[i].Covered > b.Stores[j].Covered
		}
		return b.Stores[i].Total < b.Stores[j].Total
	})
	b.BestMix = round2(b.BestMix)
	return b
}

// RankSuggestions refines database candidates: barcode matches first, then name similarity
// boosted when the pack size is close to one of the item's products.
func RankSuggestions(it store.Item, cands []store.Product, limit int) []store.Product {
	for i := range cands {
		c := &cands[i]
		if c.MatchedBy == "barcode" {
			c.Score = 2
			continue
		}
		best := 0.0
		for _, p := range it.Products {
			if sizeClose(p, *c) {
				best = 0.25
				break
			}
		}
		c.Score += best
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].Score > cands[j].Score })
	if len(cands) > limit {
		cands = cands[:limit]
	}
	return cands
}

func sizeClose(a, b store.Product) bool {
	if a.Quantity == nil || b.Quantity == nil || a.Unit == nil || b.Unit == nil || *a.Unit != *b.Unit || *a.Quantity == 0 {
		return false
	}
	r := *b.Quantity / *a.Quantity
	return r >= 0.8 && r <= 1.25
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }
