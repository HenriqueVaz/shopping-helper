package domain

import "testing"

func dp(s string) *Decimal { d := dec(s); return &d }

func TestFinishFillsSizeAndUnitPrice(t *testing.T) {
	s := ProductSnapshot{Price: dp("2.99"), Available: true}.Finish("", "Tablete 100 g", "1 kg")
	if s.Quantity.String() != "0.1" || *s.Unit != "kg" || s.UnitPrice.String() != "29.9" || !s.Available {
		t.Fatalf("got %+v", s)
	}
	// a size or unit price the store gave is kept
	s = ProductSnapshot{Price: dp("3"), Quantity: dp("2"), Unit: ptr("l"), UnitPrice: dp("1.4"), Available: true}.Finish("1 kg")
	if s.Quantity.String() != "2" || *s.Unit != "l" || s.UnitPrice.String() != "1.4" {
		t.Fatalf("got %+v", s)
	}
	// a unit price per another unit than the pack size ("1.69 €/un" for 100 g) is worked out again
	s = ProductSnapshot{Price: dp("1.69"), UnitPrice: dp("1.69"), Unit: ptr("un"), Available: true}.Finish("100 g")
	if *s.Unit != "kg" || s.UnitPrice.String() != "16.9" {
		t.Fatalf("got %s per %s", s.UnitPrice, *s.Unit)
	}
	// and kept when the units agree
	s = ProductSnapshot{Price: dp("1.69"), UnitPrice: dp("16.9"), Unit: ptr("kg"), Available: true}.Finish("100 g")
	if *s.Unit != "kg" || s.UnitPrice.String() != "16.9" {
		t.Fatalf("got %s per %s", s.UnitPrice, *s.Unit)
	}
	// zero size: no unit price
	s = ProductSnapshot{Price: dp("3"), Quantity: dp("0"), Unit: ptr("l"), Available: true}.Finish()
	if s.UnitPrice != nil {
		t.Fatalf("got %+v", s)
	}
}

func TestFinishPriceRules(t *testing.T) {
	s := ProductSnapshot{Price: dp("0"), UnitPrice: dp("1"), Available: true}.Finish()
	if s.Price != nil || s.Available || s.UnitPrice != nil {
		t.Fatalf("zero price: %+v", s)
	}
	s = ProductSnapshot{Available: true}.Finish("1 kg")
	if s.Available || s.UnitPrice != nil || s.Quantity.String() != "1" {
		t.Fatalf("no price: %+v", s)
	}
	s = ProductSnapshot{Price: dp("0.99"), RegularPrice: dp("1.69"), Available: true}.Finish()
	if !s.OnPromo || s.RegularPrice.String() != "1.69" || s.DiscountLabel() != "-41%" {
		t.Fatalf("promo: %+v", s)
	}
	s = ProductSnapshot{Price: dp("1.69"), RegularPrice: dp("1.69"), Available: true}.Finish()
	if s.OnPromo || s.RegularPrice != nil || s.DiscountLabel() != "" {
		t.Fatalf("regular = price is no promo: %+v", s)
	}
	if _, ok := (ProductSnapshot{RegularPrice: dp("2")}).DiscountPct(); ok {
		t.Fatal("no price, no discount")
	}
}

func TestNameFromSlug(t *testing.T) {
	for in, want := range map[string]string{"leite-meio-gordo": "Leite meio gordo", "água-com-gás": "Água com gás", "-": "", "": ""} {
		if got := NameFromSlug(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
}
