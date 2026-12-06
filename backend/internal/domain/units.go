package domain

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Pack sizes and unit prices are normalised to one of three units:
//
//	kg  weights: kg, g, gr, mg
//	l   volumes: l, lt, cl, ml, dl
//	un  pieces: un, unid, rolos, ...
const (
	UnitKg    = "kg"
	UnitLitre = "l"
	UnitPiece = "un"
)

type unitFactor struct {
	base     string
	num, den int64 // 1 of this unit = num/den of base
}

var unitFactors = map[string]unitFactor{
	"kg": {UnitKg, 1, 1}, "kgs": {UnitKg, 1, 1},
	"g": {UnitKg, 1, 1000}, "gr": {UnitKg, 1, 1000}, "grs": {UnitKg, 1, 1000},
	"mg": {UnitKg, 1, 1_000_000},
	"l":  {UnitLitre, 1, 1}, "lt": {UnitLitre, 1, 1}, "lts": {UnitLitre, 1, 1},
	"litro": {UnitLitre, 1, 1}, "litros": {UnitLitre, 1, 1},
	"dl": {UnitLitre, 1, 10}, "cl": {UnitLitre, 1, 100}, "ml": {UnitLitre, 1, 1000},
	"un": {UnitPiece, 1, 1}, "und": {UnitPiece, 1, 1}, "unid": {UnitPiece, 1, 1}, "unids": {UnitPiece, 1, 1},
	"uni": {UnitPiece, 1, 1}, "unidades": {UnitPiece, 1, 1}, "rolos": {UnitPiece, 1, 1},
	"doses": {UnitPiece, 1, 1}, "saquetas": {UnitPiece, 1, 1},
}

var (
	unitAlt = func() string {
		names := make([]string, 0, len(unitFactors))
		for n := range unitFactors {
			names = append(names, n)
		}
		// longest first, so "kgs" wins over "kg" and "ml" over "m..."
		sort.Slice(names, func(i, j int) bool {
			if len(names[i]) != len(names[j]) {
				return len(names[i]) > len(names[j])
			}
			return names[i] < names[j]
		})
		return strings.Join(names, "|")
	}()
	num = `\d+(?:[.,]\d+)?`
	sp  = `[\s\x{00a0}]*` // Python's \s also matches no-break spaces

	// \b in Python's re is Unicode-aware; (?:[^\pL\pN_]|$) is its equivalent after a unit.
	wordEnd = `(?:[^\pL\pN_]|$)`
	// "8x25cl", "8 x 25 cl", "4 x 125 g"
	multiRe = regexp.MustCompile(`(?i)(\d+)` + sp + `[x×]` + sp + `(` + num + `)` + sp + `(` + unitAlt + `)` + wordEnd)
	// "1 lt", "125 gr", "0.1 Kg", "750ml"
	simpleRe = regexp.MustCompile(`(?i)(` + num + `)` + sp + `(` + unitAlt + `)` + wordEnd)
	// "23,92€/kg", "14.24 €/Lt", "29,9 €/Kg", "2,17 €/L"
	unitPriceRe = regexp.MustCompile(`(?i)(` + num + `)` + sp + `€` + sp + `/` + sp + `(` + unitAlt + `)` + wordEnd)
	// "1 L = 5,05", "1 kg = 12,40" (Lidl)
	equalsPriceRe = regexp.MustCompile(`(?i)(` + num + `)?` + sp + `(` + unitAlt + `)` + sp + `=` + sp + `(` + num + `)`)
)

// Quantity is a pack size in a base unit.
type Quantity struct {
	Amount Decimal
	Unit   string // kg, l or un
}

// ParsePrice reads "2,99", "2.99", "1.234,56 €" or " 3.79" into a decimal.
func ParsePrice(text string) (Decimal, bool) {
	s := strings.NewReplacer("€", "", " ", "", " ", "").Replace(strings.TrimSpace(text))
	if strings.Contains(s, ",") && strings.Contains(s, ".") {
		s = strings.ReplaceAll(s, ".", "") // '.' thousands, ',' decimal
	}
	return ParseDecimal(strings.ReplaceAll(s, ",", "."))
}

// ParseQuantity finds the pack size in free text. Multipacks are multiplied out ("8x25cl" = 2 l).
func ParseQuantity(text string) (Quantity, bool) {
	if m := multiRe.FindStringSubmatch(text); m != nil {
		count, _ := ParseDecimal(m[1])
		value, _ := ParsePrice(m[2])
		f := unitFactors[strings.ToLower(m[3])]
		return Quantity{count.Mul(value).MulRat(f.num, f.den), f.base}, true
	}
	for _, loc := range simpleRe.FindAllStringSubmatchIndex(text, -1) {
		// skip the denominator of a unit price like "€/kg"
		if strings.HasSuffix(strings.TrimRightFunc(text[:loc[0]], unicode.IsSpace), "/") {
			continue
		}
		value, _ := ParsePrice(text[loc[2]:loc[3]])
		if value.IsZero() {
			continue
		}
		f := unitFactors[strings.ToLower(text[loc[4]:loc[5]])]
		return Quantity{value.MulRat(f.num, f.den), f.base}, true
	}
	return Quantity{}, false
}

// ParseUnitPrice reads a store's own unit price ("23,92€/kg", "1 L = 5,05") as a price per base
// unit.
func ParseUnitPrice(text string) (Decimal, string, bool) {
	if m := unitPriceRe.FindStringSubmatch(text); m != nil {
		value, _ := ParsePrice(m[1])
		f := unitFactors[strings.ToLower(m[2])]
		return value.MulRat(f.den, f.num), f.base, true
	}
	if m := equalsPriceRe.FindStringSubmatch(text); m != nil {
		amount, _ := ParsePrice(m[1])
		if amount.IsZero() { // "L = 5,05" (or a 0) means per 1 unit
			amount = Dec(1, 1)
		}
		f := unitFactors[strings.ToLower(m[2])]
		qty := amount.MulRat(f.num, f.den)
		value, _ := ParsePrice(m[3])
		if !qty.IsZero() {
			return value.Div(qty), f.base, true
		}
	}
	return Decimal{}, "", false
}
