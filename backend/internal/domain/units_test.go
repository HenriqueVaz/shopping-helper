package domain

import (
	"testing"
	"time"
)

func dec(s string) Decimal {
	d, ok := ParseDecimal(s)
	if !ok {
		panic("bad decimal " + s)
	}
	return d
}

func TestParseDecimal(t *testing.T) {
	for in, want := range map[string]string{
		"12": "12", "-3.5": "-3.5", "+2": "2", "0.12345": "0.1235", "0.12344": "0.1234", ".5": "0.5", "5.": "5",
		"-0.00005": "-0.0001", "1.10": "1.1", "0": "0",
	} {
		got, ok := ParseDecimal(in)
		if !ok || got.String() != want {
			t.Errorf("%q: got %s %v, want %s", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "-", ".", "1,5", "abc", "1.2.3", "1e5", "99999999999999999999999"} {
		if _, ok := ParseDecimal(bad); ok {
			t.Errorf("%q should not parse", bad)
		}
	}
}

func TestDecimalArithmetic(t *testing.T) {
	if got := dec("2.99").Div(dec("0.125")); got.String() != "23.92" {
		t.Errorf("div: %s", got)
	}
	if got := dec("1").Div(dec("3")); got.String() != "0.3333" {
		t.Errorf("div rounds: %s", got)
	}
	if got := dec("2").Div(dec("3")); got.String() != "0.6667" {
		t.Errorf("div rounds half up: %s", got)
	}
	if got := dec("-2").Div(dec("3")); got.String() != "-0.6667" {
		t.Errorf("negative div: %s", got)
	}
	if got := dec("8").Mul(dec("0.25")); got.String() != "2" {
		t.Errorf("mul: %s", got)
	}
	if got := dec("750").MulRat(1, 1000); got.String() != "0.75" {
		t.Errorf("mulrat: %s", got)
	}
	if got := Dec(3, 2); got.String() != "1.5" {
		t.Errorf("Dec: %s", got)
	}
	if got := dec("1.69").Sub(dec("0.99")); got.String() != "0.7" {
		t.Errorf("sub: %s", got)
	}
	if dec("1").Cmp(dec("2")) != -1 || dec("2").Cmp(dec("1")) != 1 || dec("1").Cmp(dec("1.0")) != 0 {
		t.Error("cmp")
	}
	if !(Decimal{}).IsZero() || dec("-1").Sign() != -1 || dec("0.0001").Sign() != 1 {
		t.Error("sign")
	}
	if dec("0.87").Float64() != 0.87 {
		t.Error("float")
	}
}

func TestDecimalRounding(t *testing.T) {
	cases := []struct{ got, want string }{
		{dec("1.005").Round(2).String(), "1.01"},   // half up
		{dec("-1.005").Round(2).String(), "-1.01"}, // half away from zero
		{dec("2.4999").Round(0).String(), "2"},
		{dec("0.1234").Round(4).String(), "0.1234"},
		{dec("1.5").Add(dec("2.25")).String(), "3.75"},
		{dec("0.87").MulInt(12).String(), "10.44"},
		// rounded once: 0.8 x 9.6 / 0.8 is exactly 9.6, and 1/3 is 0.333
		{dec("0.8").MulDiv(dec("9.6"), dec("0.8"), 2).String(), "9.6"},
		{dec("1").MulDiv(dec("1"), dec("3"), 3).String(), "0.333"},
		{dec("2").MulDiv(dec("1"), dec("3"), 4).String(), "0.6667"},
		// 1 / 20.0016 = 0.049996: rounds to 0, not to 0.1 by way of 0.0500
		{dec("1").MulDiv(dec("1"), dec("20.0016"), 1).String(), "0"},
	}
	for i, c := range cases {
		if c.got != c.want {
			t.Errorf("case %d: got %s, want %s", i, c.got, c.want)
		}
	}
}

func TestPercentOff(t *testing.T) {
	cases := []struct {
		price, regular string
		want           int64
		ok             bool
	}{
		{"2.99", "3.29", 9, true},  // 9.1
		{"0.99", "1.69", 41, true}, // 41.4
		{"4.35", "5.98", 27, true}, // 27.3
		{"1.41", "2", 30, true},    // 29.5 rounds to even
		{"1.43", "2", 28, true},    // 28.5 rounds to even
		{"1.42", "2", 29, true},    // 29.0
		{"1", "1", 0, false},
		{"2", "1", 0, false},
	}
	for _, c := range cases {
		got, ok := PercentOff(dec(c.price), dec(c.regular))
		if got != c.want || ok != c.ok {
			t.Errorf("%s/%s: got %d %v", c.price, c.regular, got, ok)
		}
	}
}

func TestParsePrice(t *testing.T) {
	for in, want := range map[string]string{"1.234,56 €": "1234.56", "2,99": "2.99", " 3.79 ": "3.79", "0,99 €": "0.99"} {
		if got, ok := ParsePrice(in); !ok || got.String() != want {
			t.Errorf("%q: got %s", in, got)
		}
	}
	if _, ok := ParsePrice(""); ok {
		t.Error("empty should not parse")
	}
}

func TestParseQuantity(t *testing.T) {
	cases := []struct{ text, amount, unit string }{
		{"emb. 1 lt", "1", "l"},
		{"emb. 125 gr", "0.125", "kg"},
		{"0.1 Kg | 29,9 €/Kg", "0.1", "kg"},
		{"FRIZE LIMÃO 8X25CL", "2", "l"},
		{"Iogurte Natural 4 x 125 g", "0.5", "kg"},
		{"Emb. 750 ml 1 L = 5,05", "0.75", "l"},
		{"Papel Higiénico 12 rolos", "12", "un"},
		{"Ovos M 12 un", "12", "un"},
		{"Leite 1,5 L", "1.5", "l"},
		{"Vitamina 500 mg", "0.0005", "kg"},
		{"Pack 0 kg 2 kg", "2", "kg"}, // a zero size is skipped
		{"Óleo 1,5 kgs.", "1.5", "kg"},
	}
	for _, c := range cases {
		q, ok := ParseQuantity(c.text)
		if !ok || q.Amount.String() != c.amount || q.Unit != c.unit {
			t.Errorf("%q: got %s %s %v", c.text, q.Amount, q.Unit, ok)
		}
	}
	for _, text := range []string{"Tablete de Chocolate de Leite", "23,92€/kg", "", "12 gramas", "5 lata", "1,20 €/ 100 g"} {
		if q, ok := ParseQuantity(text); ok {
			t.Errorf("%q: got %+v", text, q)
		}
	}
}

func TestParseUnitPrice(t *testing.T) {
	cases := []struct{ text, price, unit string }{
		{"23,92€/kg", "23.92", "kg"},
		{"14.24 €/Lt", "14.24", "l"},
		{"2 L | 2,17 €/L", "2.17", "l"},
		{"0,05 €/g", "50", "kg"},
		{"Emb. 750 ml 1 L = 5,05", "5.05", "l"},
		{"500 g = 2,50", "5", "kg"},
		{"L = 3", "3", "l"},
		{"0 L = 3", "3", "l"},
	}
	for _, c := range cases {
		price, unit, ok := ParseUnitPrice(c.text)
		if !ok || price.String() != c.price || unit != c.unit {
			t.Errorf("%q: got %s %s %v", c.text, price, unit, ok)
		}
	}
	for _, text := range []string{"", "1,20 €/100 g", "sem preço"} {
		if _, _, ok := ParseUnitPrice(text); ok {
			t.Errorf("%q should not parse", text)
		}
	}
}

func TestDueJobs(t *testing.T) {
	lisbon, err := time.LoadLocation("Europe/Lisbon")
	if err != nil {
		t.Fatal(err)
	}
	at := func(h, m, day int) *time.Time {
		v := time.Date(2026, 12, day, h, m, 0, 0, time.UTC) // Lisbon is UTC+0 in December
		return &v
	}
	due := func(now, idx, prices *time.Time) []string { return DueJobs(*now, idx, prices, 6, lisbon) }
	check := func(name string, got []string, want ...string) {
		t.Helper()
		if len(got) != len(want) {
			t.Errorf("%s: got %v, want %v", name, got, want)
			return
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%s: got %v, want %v", name, got, want)
			}
		}
	}
	check("first start, early", due(at(3, 0, 3), nil, nil), "index")
	check("first start, after hour", due(at(7, 0, 3), nil, nil), "index", "prices")
	check("prices once per day", due(at(9, 0, 3), at(1, 0, 3), at(6, 30, 3)))
	check("next day", due(at(9, 0, 4), at(1, 0, 3), at(6, 30, 3)), "prices")
	check("catch up after sleep", due(at(22, 0, 3), at(1, 0, 3), at(7, 0, 2)), "prices")
	check("weekly index", due(at(9, 0, 10), at(9, 0, 3), at(8, 0, 10)), "index")
	// summer time: 23:30 UTC on 30 June is already 1 July in Lisbon
	summerNow := time.Date(2026, 7, 1, 5, 30, 0, 0, time.UTC) // 06:30 Lisbon
	lastPrices := time.Date(2026, 6, 30, 23, 30, 0, 0, time.UTC)
	if got := DueJobs(summerNow, &summerNow, &lastPrices, 6, lisbon); len(got) != 0 {
		t.Errorf("summer: %v", got)
	}
}
