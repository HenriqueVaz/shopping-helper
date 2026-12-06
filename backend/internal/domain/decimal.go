package domain

import (
	"math/big"
	"strconv"
	"strings"
)

// Decimal is an exact decimal number with four decimal places, enough for prices (cents), unit
// prices and pack sizes as the database stores them (numeric(12,4)). It avoids binary-float
// rounding when parsing and normalising scraped prices. The zero value is 0.
type Decimal struct{ units int64 } // value × 10⁴

const (
	decimalScale = 10_000
	maxIntDigits = 14 // keeps value × 10⁴ inside int64
)

// Dec returns the decimal n/den, rounded half up to four places. It panics if den is 0.
func Dec(n, den int64) Decimal {
	return Decimal{roundDiv(new(big.Int).Mul(big.NewInt(n), big.NewInt(decimalScale)), big.NewInt(den))}
}

// ParseDecimal reads "12", "-3.5" or "0.12345" (rounded half up to four places). It accepts only
// ASCII digits with an optional sign and one '.'; locale formats are handled by ParsePrice.
func ParseDecimal(s string) (Decimal, bool) {
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(strings.TrimPrefix(s, "-"), "+")
	intPart, frac, _ := strings.Cut(s, ".")
	if intPart == "" && frac == "" || len(intPart) > maxIntDigits || !digits(intPart) || !digits(frac) {
		return Decimal{}, false
	}
	n, _ := new(big.Int).SetString(intPart+frac+"0", 10) // only digits: always parses
	den := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(len(frac)+1)), nil)
	v := roundDiv(n.Mul(n, big.NewInt(decimalScale)), den)
	if neg {
		v = -v
	}
	return Decimal{v}, true
}

func digits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// roundDiv returns n/d rounded half away from zero.
func roundDiv(n, d *big.Int) int64 {
	q, r := new(big.Int).QuoRem(n, d, new(big.Int))
	twice := new(big.Int).Abs(r)
	twice.Lsh(twice, 1)
	if twice.Cmp(new(big.Int).Abs(d)) >= 0 {
		if (n.Sign() < 0) != (d.Sign() < 0) {
			q.Sub(q, big.NewInt(1))
		} else {
			q.Add(q, big.NewInt(1))
		}
	}
	return q.Int64()
}

// Mul returns d × o, rounded half up to four places.
func (d Decimal) Mul(o Decimal) Decimal {
	n := new(big.Int).Mul(big.NewInt(d.units), big.NewInt(o.units))
	return Decimal{roundDiv(n, big.NewInt(decimalScale))}
}

// MulRat returns d × num / den, rounded half up to four places. It panics if den is 0.
func (d Decimal) MulRat(num, den int64) Decimal {
	n := new(big.Int).Mul(big.NewInt(d.units), big.NewInt(num))
	return Decimal{roundDiv(n, big.NewInt(den))}
}

// Div returns d / o, rounded half up to four places. It panics if o is zero.
func (d Decimal) Div(o Decimal) Decimal {
	n := new(big.Int).Mul(big.NewInt(d.units), big.NewInt(decimalScale))
	return Decimal{roundDiv(n, big.NewInt(o.units))}
}

// Add returns d + o.
func (d Decimal) Add(o Decimal) Decimal { return Decimal{d.units + o.units} }

// MulInt returns d × n.
func (d Decimal) MulInt(n int64) Decimal { return Decimal{d.units * n} }

// MulDiv returns d × num / den rounded once, half up, to places decimal places (0 to 4). It panics
// if den is zero.
func (d Decimal) MulDiv(num, den Decimal, places int) Decimal {
	step := pow10(4 - places)
	n := new(big.Int).Mul(big.NewInt(d.units), big.NewInt(num.units))
	q := roundDiv(n, new(big.Int).Mul(big.NewInt(den.units), big.NewInt(step)))
	return Decimal{q * step}
}

// Round returns d rounded half up to places decimal places (0 to 4).
func (d Decimal) Round(places int) Decimal {
	step := pow10(4 - places)
	return Decimal{roundDiv(big.NewInt(d.units), big.NewInt(step)) * step}
}

func pow10(n int) int64 {
	p := int64(1)
	for range n {
		p *= 10
	}
	return p
}

// Sub returns d − o.
func (d Decimal) Sub(o Decimal) Decimal { return Decimal{d.units - o.units} }

// Cmp returns -1, 0 or 1 as d is less than, equal to or greater than o.
func (d Decimal) Cmp(o Decimal) int {
	switch {
	case d.units < o.units:
		return -1
	case d.units > o.units:
		return 1
	}
	return 0
}

// IsZero reports whether d is 0.
func (d Decimal) IsZero() bool { return d.units == 0 }

// Sign returns -1, 0 or 1.
func (d Decimal) Sign() int { return d.Cmp(Decimal{}) }

// String formats d without trailing zeros: "1", "0.15", "-2.5".
func (d Decimal) String() string {
	sign, u := "", d.units
	if u < 0 {
		sign, u = "-", -u
	}
	s := strconv.FormatInt(u/decimalScale, 10)
	if frac := u % decimalScale; frac != 0 {
		s += "." + strings.TrimRight(strconv.FormatInt(frac+decimalScale, 10)[1:], "0")
	}
	return sign + s
}

// Float64 returns the nearest float, for read models that still use floats.
func (d Decimal) Float64() float64 { return float64(d.units) / decimalScale }

// PercentOff returns how much lower price is than regular, in whole percent rounded half to even
// (29.5 → 30, 28.5 → 28). It reports false when regular is not above price.
func PercentOff(price, regular Decimal) (int64, bool) {
	if regular.Cmp(price) <= 0 {
		return 0, false
	}
	n := new(big.Int).Mul(big.NewInt(regular.units-price.units), big.NewInt(100))
	q, r := new(big.Int).QuoRem(n, big.NewInt(regular.units), new(big.Int))
	twice := r.Lsh(r, 1)
	if c := twice.Cmp(big.NewInt(regular.units)); c > 0 || c == 0 && q.Bit(0) == 1 {
		q.Add(q, big.NewInt(1))
	}
	return q.Int64(), true
}
