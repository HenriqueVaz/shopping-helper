package domain

// Compare, BuildBasket and RankSuggestions decide which matched product is cheapest for a
// shopping-list item, per store and overall.

import "sort"

// Offer is one product of an item with the figure used to compare it.
type Offer struct {
	Product    Product
	Compare    Decimal // value used for ranking (unit price or shelf price)
	CompareBy  string  // "unit_price" or "price"
	Comparable bool    // false when sold in another unit than the item's comparison unit
}

// StoreBest is the cheapest comparable offer of one store for an item.
type StoreBest struct {
	StoreID      string
	Offer        Offer
	Total        Decimal // pack price x item quantity
	Alternatives []Offer // next cheapest matches in the same store
	Matches      int     // matched products with a comparable price in this store
}

// Comparison is an item with its offers ranked, per store and overall.
type Comparison struct {
	Item       Item
	Cheapest   *Offer
	ByStore    []StoreBest
	CompareBy  string
	Unit       string   // unit of the unit price comparison (kg, l, un)
	Savings    *Decimal // cheapest vs dearest store, for the item quantity (price mode)
	SavingsPct *Decimal // cheapest vs dearest store best, in percent (one decimal place)
	Unpriced   int      // matched products still waiting for a price
	// RefAmount is the amount (in Unit) each store's total is priced for: the cheapest pack's size,
	// so per-store totals compare the same quantity of product. Absent in price mode.
	RefAmount *Decimal
}

const maxAlternatives = 4

// Compare ranks an item's matched products. Products are compared by price per kg / l / un in the
// item's unit, or else the unit most of its priced matches use; products in other units are kept but
// not ranked against them. Without any unit prices it falls back to the shelf price.
func Compare(it Item) Comparison {
	c := Comparison{Item: it, ByStore: []StoreBest{}, CompareBy: "price"}
	priced := []Product{}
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
		return offers[i].Compare.Cmp(offers[j].Compare) < 0
	})
	if !offers[0].Comparable {
		return c
	}
	c.Cheapest = &offers[0]
	// Totals per store: same amount of product everywhere (cheapest pack size x quantity) in unit
	// mode, one pack x quantity in price mode.
	qty := int64(it.Quantity)
	total := func(o Offer) Decimal { return o.Product.Latest.Price.MulInt(qty).Round(2) }
	if c.CompareBy == "unit_price" && c.Cheapest.Compare.Sign() > 0 {
		cheapPrice, cheapUnit := *c.Cheapest.Product.Latest.Price, c.Cheapest.Compare
		r := cheapPrice.MulDiv(Dec(1, 1), cheapUnit, 3)
		c.RefAmount = &r
		total = func(o Offer) Decimal { return o.Compare.MulDiv(cheapPrice.MulInt(qty), cheapUnit, 2) }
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
				Total:        total(o),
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
		if hi.Sign() > 0 {
			pct := hi.Sub(lo).MulDiv(Dec(100, 1), hi, 1)
			c.SavingsPct = &pct
		}
		if c.CompareBy == "price" {
			s := hi.Sub(lo).MulInt(qty).Round(2)
			c.Savings = &s
		}
	}
	return c
}

// Basket totals the cheapest match per store across all items, plus the best mix across stores.
// Items compared by unit price count the same amount of product in every store (see RefAmount), so
// store totals are comparable; Missing says how many items a store's total leaves out.
type Basket struct {
	Stores  []BasketStore
	BestMix Decimal
	Items   int
}

// BasketStore totals one store across all items.
type BasketStore struct {
	StoreID  string
	Total    Decimal
	Covered  int // how many items this store has a price for
	Missing  int
	Cheapest int // how many items are cheapest here
}

func BuildBasket(cs []Comparison) Basket {
	totals := map[string]*BasketStore{}
	b := Basket{Items: len(cs), Stores: []BasketStore{}}
	for _, c := range cs {
		if len(c.ByStore) > 0 {
			b.BestMix = b.BestMix.Add(c.ByStore[0].Total)
		}
		for i, sb := range c.ByStore {
			t := totals[sb.StoreID]
			if t == nil {
				t = &BasketStore{StoreID: sb.StoreID}
				totals[sb.StoreID] = t
			}
			t.Total = t.Total.Add(sb.Total)
			t.Covered++
			if i == 0 {
				t.Cheapest++
			}
		}
	}
	for _, t := range totals {
		t.Missing = len(cs) - t.Covered
		b.Stores = append(b.Stores, *t)
	}
	sort.Slice(b.Stores, func(i, j int) bool {
		if b.Stores[i].Cheapest != b.Stores[j].Cheapest {
			return b.Stores[i].Cheapest > b.Stores[j].Cheapest
		}
		return b.Stores[i].Total.Cmp(b.Stores[j].Total) < 0
	})
	return b
}

// RankSuggestions refines database candidates: barcode matches first, then name similarity
// boosted when the pack size is close to one of the item's products.
func RankSuggestions(it Item, cands []Product, limit int) []Product {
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

func sizeClose(a, b Product) bool {
	if a.Quantity == nil || b.Quantity == nil || a.Unit == nil || b.Unit == nil || *a.Unit != *b.Unit || a.Quantity.Sign() <= 0 {
		return false
	}
	// 0.8 <= b/a <= 1.25, without dividing
	bq := b.Quantity.MulInt(100)
	return bq.Cmp(a.Quantity.MulInt(80)) >= 0 && bq.Cmp(a.Quantity.MulInt(125)) <= 0
}
