// Package match decides which matched product is cheapest for a shopping-list item, per store and overall.
package match

import (
	"math"
	"sort"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/store"
)

// Offer is one product of an item with the figure used to compare it.
type Offer struct {
	Product    store.Product `json:"product"`
	Compare    float64       `json:"compare"`    // value used for ranking (unit price or shelf price)
	CompareBy  string        `json:"compare_by"` // "unit_price" or "price"
	Comparable bool          `json:"comparable"` // false when sold in another unit than the item's comparison unit
}

type StoreBest struct {
	StoreID      string  `json:"store_id"`
	Offer        Offer   `json:"offer"`
	Total        float64 `json:"total"`        // pack price x item quantity
	Alternatives []Offer `json:"alternatives"` // next cheapest matches in the same store
	Matches      int     `json:"matches"`      // matched products with a comparable price in this store
}

type Comparison struct {
	Item       store.Item  `json:"item"`
	Cheapest   *Offer      `json:"cheapest"`
	ByStore    []StoreBest `json:"by_store"`
	CompareBy  string      `json:"compare_by"`
	Unit       string      `json:"unit,omitempty"`        // unit of the unit price comparison (kg, l, un)
	Savings    *float64    `json:"savings,omitempty"`     // cheapest vs dearest store, for the item quantity (price mode)
	SavingsPct *float64    `json:"savings_pct,omitempty"` // cheapest vs dearest store best, in percent
	Unpriced   int         `json:"unpriced"`              // matched products still waiting for a price
	// RefAmount is the amount (in Unit) each store's total is priced for: the cheapest pack's size,
	// so per-store totals compare the same quantity of product. Absent in price mode.
	RefAmount *float64 `json:"ref_amount,omitempty"`
}

const maxAlternatives = 4

// Compare ranks an item's matched products. Products are compared by price per kg / l / un in the
// item's unit, or else the unit most of its priced matches use; products in other units are kept but
// not ranked against them. Without any unit prices it falls back to the shelf price.
func Compare(it store.Item) Comparison {
	c := Comparison{Item: it, ByStore: []StoreBest{}, CompareBy: "price"}
	priced := []store.Product{}
	for _, p := range it.Products {
		if p.Latest != nil && p.Latest.Available && p.Latest.Price != nil {
			priced = append(priced, p)
		} else {
			c.Unpriced++
		}
	}
	if len(priced) == 0 {
		return c
	}

	unit := ""
	if it.Unit != nil {
		unit = *it.Unit
	} else {
		counts := map[string]int{}
		for _, p := range priced {
			if p.Latest.UnitPrice != nil && p.Latest.Unit != nil {
				counts[*p.Latest.Unit]++
			}
		}
		best := 0
		for _, u := range []string{"kg", "l", "un"} { // fixed order keeps ties deterministic
			if counts[u] > best {
				unit, best = u, counts[u]
			}
		}
	}
	if unit != "" {
		c.CompareBy, c.Unit = "unit_price", unit
	}

	offers := make([]Offer, 0, len(priced))
	for _, p := range priced {
		o := Offer{Product: p, Compare: *p.Latest.Price, CompareBy: "price", Comparable: c.CompareBy == "price"}
		if c.CompareBy == "unit_price" && p.Latest.UnitPrice != nil && p.Latest.Unit != nil && *p.Latest.Unit == unit {
			o.Compare, o.CompareBy, o.Comparable = *p.Latest.UnitPrice, "unit_price", true
		}
		offers = append(offers, o)
	}
	sort.SliceStable(offers, func(i, j int) bool {
		if offers[i].Comparable != offers[j].Comparable {
			return offers[i].Comparable
		}
		return offers[i].Compare < offers[j].Compare
	})
	if !offers[0].Comparable {
		return c
	}
	c.Cheapest = &offers[0]
	// Totals per store: same amount of product everywhere (cheapest pack size x quantity) in unit
	// mode, one pack x quantity in price mode.
	total := func(o Offer) float64 { return *o.Product.Latest.Price * float64(it.Quantity) }
	if c.CompareBy == "unit_price" && c.Cheapest.Compare > 0 {
		ref := *c.Cheapest.Product.Latest.Price / c.Cheapest.Compare
		r := math.Round(ref*1000) / 1000
		c.RefAmount = &r
		total = func(o Offer) float64 { return o.Compare * ref * float64(it.Quantity) }
	}

	idx := map[string]int{}
	for _, o := range offers {
		if !o.Comparable {
			continue
		}
		i, seen := idx[o.Product.StoreID]
		if !seen {
			idx[o.Product.StoreID] = len(c.ByStore)
			c.ByStore = append(c.ByStore, StoreBest{
				StoreID:      o.Product.StoreID,
				Offer:        o,
				Total:        round2(total(o)),
				Alternatives: []Offer{},
				Matches:      1,
			})
			continue
		}
		sb := &c.ByStore[i]
		sb.Matches++
		if len(sb.Alternatives) < maxAlternatives {
			sb.Alternatives = append(sb.Alternatives, o)
		}
	}
	if len(c.ByStore) > 1 {
		lo, hi := c.ByStore[0].Offer.Compare, c.ByStore[len(c.ByStore)-1].Offer.Compare
		if hi > 0 {
			pct := math.Round((hi-lo)/hi*1000) / 10
			c.SavingsPct = &pct
		}
		if c.CompareBy == "price" {
			s := round2((hi - lo) * float64(it.Quantity))
			c.Savings = &s
		}
	}
	return c
}

// Basket totals the cheapest match per store across all items, plus the best mix across stores.
// Items compared by unit price count the same amount of product in every store (see RefAmount), so
// store totals are comparable; Missing says how many items a store's total leaves out.
type Basket struct {
	Stores  []BasketStore `json:"stores"`
	BestMix float64       `json:"best_mix"`
	Items   int           `json:"items"`
}

type BasketStore struct {
	StoreID  string  `json:"store_id"`
	Total    float64 `json:"total"`
	Covered  int     `json:"covered"` // how many items this store has a price for
	Missing  int     `json:"missing"`
	Cheapest int     `json:"cheapest"` // how many items are cheapest here
}

func BuildBasket(cs []Comparison) Basket {
	totals := map[string]*BasketStore{}
	b := Basket{Items: len(cs), Stores: []BasketStore{}}
	for _, c := range cs {
		if len(c.ByStore) > 0 {
			b.BestMix += c.ByStore[0].Total
		}
		for i, sb := range c.ByStore {
			t := totals[sb.StoreID]
			if t == nil {
				t = &BasketStore{StoreID: sb.StoreID}
				totals[sb.StoreID] = t
			}
			t.Total += sb.Total
			t.Covered++
			if i == 0 {
				t.Cheapest++
			}
		}
	}
	for _, t := range totals {
		t.Total = round2(t.Total)
		t.Missing = len(cs) - t.Covered
		b.Stores = append(b.Stores, *t)
	}
	sort.Slice(b.Stores, func(i, j int) bool {
		if b.Stores[i].Cheapest != b.Stores[j].Cheapest {
			return b.Stores[i].Cheapest > b.Stores[j].Cheapest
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
		for _, p := range it.Products {
			if sizeClose(p, *c) {
				c.Score += 0.25
				break
			}
		}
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
