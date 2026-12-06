package domain

import (
	"reflect"
	"strings"
	"testing"
)

func ptr[T any](v T) *T { return &v }

func TestItemInputValidate(t *testing.T) {
	cases := []struct {
		in   ItemInput
		want string
	}{
		{ItemInput{}, ""},
		{ItemInput{Name: ptr("Leite"), Preference: ptr("liked"), Unit: ptr(""), Quantity: ptr(2), Query: ptr("leite")}, ""},
		{ItemInput{Preference: ptr("meh")}, "preference must be usual, liked or preferred"},
		{ItemInput{Unit: ptr("g")}, "unit must be kg, l, un or empty"},
		{ItemInput{Query: ptr(strings.Repeat("x", 2001))}, "query is too long"},
		{ItemInput{Quantity: ptr(0)}, "quantity must be at least 1"},
		{ItemInput{Name: ptr("")}, "name cannot be empty"},
	}
	for _, c := range cases {
		err := c.in.Validate()
		if (err == nil && c.want != "") || (err != nil && err.Error() != c.want) {
			t.Errorf("%+v: got %v, want %q", c.in, err, c.want)
		}
	}
}

func TestItemInputValidateNew(t *testing.T) {
	if err := (ItemInput{}).ValidateNew(); err == nil || err.Error() != "name is required" {
		t.Fatalf("got %v", err)
	}
	if err := (ItemInput{Name: ptr("")}).ValidateNew(); err == nil || err.Error() != "name cannot be empty" {
		t.Fatalf("got %v", err)
	}
	if err := (ItemInput{Name: ptr("Leite")}).ValidateNew(); err != nil {
		t.Fatal(err)
	}
}

func TestItemInputWithDefaults(t *testing.T) {
	got := ItemInput{}.WithDefaults()
	if *got.Preference != "usual" || *got.Quantity != 1 {
		t.Fatalf("got %+v", got)
	}
	got = ItemInput{Preference: ptr("liked"), Quantity: ptr(3)}.WithDefaults()
	if *got.Preference != "liked" || *got.Quantity != 3 {
		t.Fatalf("got %+v", got)
	}
}

func TestNewListNames(t *testing.T) {
	got := NewListNames("* Tomate\n- broculos\n\n tomate \n• Arroz\n"+strings.Repeat("x", 121), []string{"Café", "leite"}, []string{"Leite"})
	want := []string{"Café", "Tomate", "broculos", "Arroz"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
	if got := NewListNames("", nil, nil); len(got) != 0 || got == nil {
		t.Fatalf("empty list: %#v", got)
	}
}

func TestManualPriceValidate(t *testing.T) {
	kg := ptr("kg")
	cases := []struct {
		m     ManualPrice
		known bool
		want  string
	}{
		{ManualPrice{Price: *f(1)}, false, "unknown store_id"},
		{ManualPrice{Price: *f(0)}, true, "price must be between 0 and 10000"},
		{ManualPrice{Price: *f(10000)}, true, "price must be between 0 and 10000"},
		{ManualPrice{Price: *f(1), Unit: ptr("g")}, true, "unit must be kg, l or un"},
		{ManualPrice{Price: *f(1), PerUnit: true}, true, "unit is required with quantity or per_unit"},
		{ManualPrice{Price: *f(1), Quantity: f(0.5)}, true, "unit is required with quantity or per_unit"},
		{ManualPrice{Price: *f(1), Quantity: f(0.0), Unit: kg}, true, "quantity must be between 0 and 1000"},
		{ManualPrice{Price: *f(1), Quantity: f(1001.0), Unit: kg}, true, "quantity must be between 0 and 1000"},
		{ManualPrice{Price: *f(1), Name: strings.Repeat("x", 201)}, true, "name is too long"},
		{ManualPrice{Price: *f(1), Quantity: f(0.5), Unit: ptr("l")}, true, ""},
		{ManualPrice{Price: *f(1), PerUnit: true, Unit: ptr("un")}, true, ""},
	}
	for _, c := range cases {
		err := c.m.Validate(c.known)
		if (err == nil && c.want != "") || (err != nil && err.Error() != c.want) {
			t.Errorf("%+v: got %v, want %q", c.m, err, c.want)
		}
	}
}

func TestManualPriceUnitPrice(t *testing.T) {
	kg := ptr("kg")
	if up := (ManualPrice{Price: *f(1.99), PerUnit: true, Unit: kg}).UnitPrice(); up == nil || up.String() != "1.99" {
		t.Fatalf("per kg: %v", up)
	}
	m := ManualPrice{Price: *f(1.30), Quantity: f(0.5), Unit: kg}
	if m.PackSize().String() != "0.5" || m.UnitPrice().String() != "2.6" {
		t.Fatalf("pack: %v %v", *m.PackSize(), *m.UnitPrice())
	}
	if (ManualPrice{Price: *f(1)}).UnitPrice() != nil || (ManualPrice{Price: *f(1), Quantity: f(0.5)}).UnitPrice() != nil {
		t.Fatal("no unit price without size and unit")
	}
	if (ManualPrice{Price: *f(1), Quantity: f(0.0), Unit: kg}).UnitPrice() != nil {
		t.Fatal("no unit price for a zero size")
	}
}
