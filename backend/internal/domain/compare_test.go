package domain

import (
	"strconv"
	"testing"
)

// f turns a float literal into a decimal, to keep the tables short.
func f(v float64) *Decimal { return dp(strconv.FormatFloat(v, 'f', -1, 64)) }
func s(v string) *string   { return &v }

func prod(storeID string, price, unitPrice float64, unit string) Product {
	p := Product{StoreID: storeID, Name: storeID + " product", Latest: &Price{Price: f(price), Available: true}}
	if unit != "" {
		p.Latest.UnitPrice, p.Latest.Unit = f(unitPrice), s(unit)
	}
	return p
}

func TestCompareUsesUnitPriceForEquivalents(t *testing.T) {
	// 1L at 0.87 vs 6x1L pack at 4.80 (0.80/L): the pack is the cheapest equivalent.
	it := Item{Name: "Leite", Quantity: 2, Products: []Product{
		prod("continente", 0.87, 0.87, "l"),
		prod("auchan", 4.80, 0.80, "l"),
		prod("pingodoce", 0.89, 0.89, "l"),
	}}
	c := Compare(it)
	if c.CompareBy != "unit_price" {
		t.Fatalf("compare_by = %s", c.CompareBy)
	}
	if c.Cheapest == nil || c.Cheapest.Product.StoreID != "auchan" {
		t.Fatalf("cheapest = %+v", c.Cheapest)
	}
	if len(c.ByStore) != 3 || c.ByStore[0].StoreID != "auchan" || c.ByStore[1].StoreID != "continente" {
		t.Fatalf("by_store order = %+v", c.ByStore)
	}
	// totals compare the same amount everywhere: the cheapest pack (6 L) x quantity 2
	if c.RefAmount == nil || c.RefAmount.String() != "6" {
		t.Fatalf("ref_amount = %v", c.RefAmount)
	}
	if c.ByStore[0].Total.String() != "9.6" || c.ByStore[1].Total.String() != "10.44" {
		t.Fatalf("totals = %v / %v", c.ByStore[0].Total, c.ByStore[1].Total)
	}
}

func TestCompareUsesDominantUnitAndKeepsOthersAside(t *testing.T) {
	// garlic: most matches sold per kg; a jar priced only per unit can't be ranked against them
	it := Item{Quantity: 1, Products: []Product{
		prod("continente", 2.00, 8.0, "kg"),
		prod("auchan", 1.00, 4.0, "kg"),
		prod("auchan", 0.80, 5.0, "kg"),
		prod("pingodoce", 0.50, 0.5, "un"),
		prod("lidl", 1.50, 0, ""),
	}}
	c := Compare(it)
	if c.CompareBy != "unit_price" || c.Unit != "kg" {
		t.Fatalf("got %s / %s", c.CompareBy, c.Unit)
	}
	if c.Cheapest.Product.StoreID != "auchan" || c.Cheapest.Compare.String() != "4" {
		t.Fatalf("cheapest = %+v", c.Cheapest)
	}
	if len(c.ByStore) != 2 || c.ByStore[1].StoreID != "continente" {
		t.Fatalf("by_store = %+v", c.ByStore)
	}
	if c.ByStore[0].Matches != 2 || len(c.ByStore[0].Alternatives) != 1 || c.ByStore[0].Alternatives[0].Compare.String() != "5" {
		t.Fatalf("auchan alternatives = %+v", c.ByStore[0])
	}
	if c.SavingsPct == nil || c.SavingsPct.String() != "50" {
		t.Fatalf("savings pct = %v", c.SavingsPct)
	}
}

func TestCompareItemUnitOverridesMajority(t *testing.T) {
	un := "un"
	it := Item{Quantity: 1, Unit: &un, Products: []Product{
		prod("continente", 2.00, 8.0, "kg"),
		prod("auchan", 1.00, 4.0, "kg"),
		prod("pingodoce", 0.50, 0.5, "un"),
	}}
	c := Compare(it)
	if c.Unit != "un" || c.Cheapest.Product.StoreID != "pingodoce" || len(c.ByStore) != 1 {
		t.Fatalf("got %+v", c)
	}
}

func TestCompareFallsBackToPriceWithoutUnitPrices(t *testing.T) {
	it := Item{Quantity: 2, Products: []Product{prod("continente", 2.00, 0, ""), prod("lidl", 1.50, 0, "")}}
	c := Compare(it)
	if c.CompareBy != "price" || c.Cheapest.Product.StoreID != "lidl" {
		t.Fatalf("got %s / %s", c.CompareBy, c.Cheapest.Product.StoreID)
	}
	if c.Savings == nil || c.Savings.String() != "1" {
		t.Fatalf("savings = %v", c.Savings)
	}
}

func TestCompareIgnoresUnavailable(t *testing.T) {
	gone := prod("auchan", 0.10, 0.10, "l")
	gone.Latest.Available = false
	never := Product{StoreID: "pingodoce"}
	c := Compare(Item{Quantity: 1, Products: []Product{gone, never, prod("continente", 1, 1, "l")}})
	if c.Cheapest.Product.StoreID != "continente" || len(c.ByStore) != 1 {
		t.Fatalf("got %+v", c)
	}
	if empty := Compare(Item{Quantity: 1}); empty.Cheapest != nil {
		t.Fatal("expected no cheapest for empty item")
	}
}

func TestBuildBasket(t *testing.T) {
	a := Compare(Item{Quantity: 1, Products: []Product{prod("continente", 1, 1, "l"), prod("auchan", 2, 2, "l")}})
	b := Compare(Item{Quantity: 3, Products: []Product{prod("continente", 3, 3, "kg"), prod("auchan", 1, 1, "kg")}})
	c := Compare(Item{Quantity: 1, Products: []Product{prod("continente", 5, 5, "un")}})
	bk := BuildBasket([]Comparison{a, b, c})
	if bk.BestMix.String() != "9" {
		t.Fatalf("best mix = %v", bk.BestMix)
	}
	// continente is cheapest for a and c, auchan for b
	if bk.Stores[0].StoreID != "continente" || bk.Stores[0].Total.String() != "15" || bk.Stores[0].Missing != 0 || bk.Stores[0].Cheapest != 2 {
		t.Fatalf("continente = %+v", bk.Stores[0])
	}
	if bk.Stores[1].StoreID != "auchan" || bk.Stores[1].Total.String() != "5" || bk.Stores[1].Missing != 1 || bk.Stores[1].Cheapest != 1 {
		t.Fatalf("auchan = %+v", bk.Stores[1])
	}
}

func TestRankSuggestions(t *testing.T) {
	one := Dec(1, 1)
	l := "l"
	it := Item{Products: []Product{{Quantity: &one, Unit: &l}}}
	sameSize, otherSize := Dec(1, 1), Dec(6, 1)
	cands := []Product{
		{ID: 1, Score: 0.6, MatchedBy: "name", Quantity: &otherSize, Unit: &l},
		{ID: 2, Score: 0.5, MatchedBy: "name", Quantity: &sameSize, Unit: &l},
		{ID: 3, Score: 1, MatchedBy: "barcode"},
	}
	got := RankSuggestions(it, cands, 10)
	if got[0].ID != 3 || got[1].ID != 2 || got[2].ID != 1 {
		t.Fatalf("order = %d %d %d", got[0].ID, got[1].ID, got[2].ID)
	}
}

func TestCompareWithoutComparableOffers(t *testing.T) {
	// the item asks for a price per unit but every match is sold by weight
	un := "un"
	c := Compare(Item{Quantity: 1, Unit: &un, Products: []Product{prod("continente", 2, 8, "kg")}})
	if c.Cheapest != nil || len(c.ByStore) != 0 || c.CompareBy != "unit_price" {
		t.Fatalf("got %+v", c)
	}
}

func TestBuildBasketBreaksTiesByTotal(t *testing.T) {
	a := Compare(Item{Quantity: 1, Products: []Product{prod("continente", 1, 1, "l"), prod("auchan", 2, 2, "l")}})
	b := Compare(Item{Quantity: 1, Products: []Product{prod("continente", 9, 9, "kg"), prod("auchan", 1, 1, "kg")}})
	bk := BuildBasket([]Comparison{a, b})
	// one cheapest item each: the store with the lower total comes first
	if bk.Stores[0].StoreID != "auchan" || bk.Stores[0].Total.String() != "3" || bk.Stores[1].Total.String() != "10" {
		t.Fatalf("stores = %+v", bk.Stores)
	}
}

func TestRankSuggestionsLimitAndUnknownSizes(t *testing.T) {
	one, zero := Dec(1, 1), Decimal{}
	l, kg := "l", "kg"
	it := Item{Products: []Product{{Quantity: &zero, Unit: &l}, {Quantity: &one, Unit: &kg}, {}}}
	cands := []Product{
		{ID: 1, Score: 0.3, Quantity: &one, Unit: &l},  // the only same-unit product has size 0
		{ID: 2, Score: 0.2},                            // no size at all
		{ID: 3, Score: 0.1, Quantity: &one, Unit: &kg}, // same size: boosted
	}
	got := RankSuggestions(it, cands, 2)
	if len(got) != 2 || got[0].ID != 3 || got[0].Score != 0.35 || got[1].ID != 1 {
		t.Fatalf("got %+v", got)
	}
}
