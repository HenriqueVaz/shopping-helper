package domain

import (
	"strings"
	"time"
)

// Item is something the user buys, described generically ("peito de frango"). It is matched
// against every store's catalogue; the user can refine the query, reject products, or pin some.
type Item struct {
	ID         int64
	Name       string
	Query      *string // search terms; defaults to Name
	Unit       *string // only compare products sold per kg / l / un
	Preference string
	Quantity   int
	CreatedAt  time.Time
	Products   []Product // matched products, best match first within each store
	Excluded   int       // how many products the user rejected
}

// ItemInput creates or changes an item. Nil fields are left as they are; an empty Query or Unit
// clears it.
type ItemInput struct {
	Name       *string
	Query      *string
	Unit       *string
	Preference *string
	Quantity   *int
	ProductIDs []int64
}

const (
	maxQueryLen    = 2000
	maxListNameLen = 120
	maxManualName  = 200
	maxManualPrice = 10000
	maxManualQty   = 1000
)

// Validate checks the fields that are set.
func (in ItemInput) Validate() error {
	if in.Preference != nil {
		switch *in.Preference {
		case "usual", "liked", "preferred":
		default:
			return Invalid("preference must be usual, liked or preferred")
		}
	}
	if in.Unit != nil {
		switch *in.Unit {
		case "", "kg", "l", "un":
		default:
			return Invalid("unit must be kg, l, un or empty")
		}
	}
	if in.Query != nil && len(*in.Query) > maxQueryLen {
		return Invalid("query is too long")
	}
	if in.Quantity != nil && *in.Quantity < 1 {
		return Invalid("quantity must be at least 1")
	}
	if in.Name != nil && *in.Name == "" {
		return Invalid("name cannot be empty")
	}
	return nil
}

// ValidateNew checks an input for a new item, which needs a name.
func (in ItemInput) ValidateNew() error {
	if err := in.Validate(); err != nil {
		return err
	}
	if in.Name == nil {
		return Invalid("name is required")
	}
	return nil
}

// WithDefaults fills preference and quantity for a new item.
func (in ItemInput) WithDefaults() ItemInput {
	if in.Preference == nil {
		p := "usual"
		in.Preference = &p
	}
	if in.Quantity == nil {
		q := 1
		in.Quantity = &q
	}
	return in
}

// NewListNames turns a pasted shopping list (one name per line, optionally bulleted with -, *, •)
// plus extra names into the names to add: blank, overlong and already-listed names are skipped,
// case-insensitively, and so are repeats.
func NewListNames(text string, names []string, existing []string) []string {
	have := map[string]bool{}
	for _, n := range existing {
		have[strings.ToLower(n)] = true
	}
	out := []string{}
	for _, n := range append(append([]string{}, names...), strings.Split(text, "\n")...) {
		n = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(n), "-*•·"))
		key := strings.ToLower(n)
		if n == "" || len(n) > maxListNameLen || have[key] {
			continue
		}
		have[key] = true
		out = append(out, n)
	}
	return out
}

// ManualPrice is a price the user saw in a store: a pack price with its size, or a price per
// kg / l / un when PerUnit is set (loose produce).
type ManualPrice struct {
	StoreID  string
	Name     string
	Price    Decimal
	Quantity *Decimal
	Unit     *string
	PerUnit  bool
}

// Validate checks the price against the rules; knownStore says whether StoreID exists.
func (m ManualPrice) Validate(knownStore bool) error {
	switch {
	case !knownStore:
		return Invalid("unknown store_id")
	case m.Price.Sign() <= 0 || m.Price.Cmp(Dec(maxManualPrice, 1)) >= 0:
		return Invalid("price must be between 0 and 10000")
	case m.Unit != nil && *m.Unit != "kg" && *m.Unit != "l" && *m.Unit != "un":
		return Invalid("unit must be kg, l or un")
	case (m.PerUnit || m.Quantity != nil) && m.Unit == nil:
		return Invalid("unit is required with quantity or per_unit")
	case m.Quantity != nil && (m.Quantity.Sign() <= 0 || m.Quantity.Cmp(Dec(maxManualQty, 1)) > 0):
		return Invalid("quantity must be between 0 and 1000")
	case len(m.Name) > maxManualName:
		return Invalid("name is too long")
	}
	return nil
}

// PackSize is the quantity the price buys: 1 unit when priced per unit, else Quantity.
func (m ManualPrice) PackSize() *Decimal {
	if m.PerUnit {
		one := Dec(1, 1)
		return &one
	}
	return m.Quantity
}

// UnitPrice is the price per kg / l / un, when the pack size and unit are known.
func (m ManualPrice) UnitPrice() *Decimal {
	q := m.PackSize()
	if q == nil || q.Sign() <= 0 || m.Unit == nil {
		return nil
	}
	up := m.Price.MulDiv(Dec(1, 1), *q, 4)
	return &up
}
