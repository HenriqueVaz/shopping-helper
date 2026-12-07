package domain

import (
	"strconv"
	"strings"
	"time"
)

// ProductSnapshot is what a store's product page says right now, normalised across stores.
type ProductSnapshot struct {
	Store        string
	SKU          string
	URL          string
	Name         string
	Brand        *string
	EAN          *string
	Category     *string
	ImageURL     *string
	Quantity     *Decimal // pack size in Unit
	Unit         *string  // kg, l or un
	Price        *Decimal // what you pay now; nil when unavailable
	RegularPrice *Decimal // price before discount, only when on promotion
	UnitPrice    *Decimal // price per kg / l / un
	OnPromo      bool
	PromoLabel   *string
	PromoEnds    *time.Time // a date (midnight UTC)
	Available    bool
}

// DiscountPct is the promotion's discount in whole percent, when there is one.
func (s ProductSnapshot) DiscountPct() (int64, bool) {
	if s.Price == nil || s.RegularPrice == nil {
		return 0, false
	}
	return PercentOff(*s.Price, *s.RegularPrice)
}

// DiscountLabel is "-27%" for a 27% discount, or "" without one.
func (s ProductSnapshot) DiscountLabel() string {
	if pct, ok := s.DiscountPct(); ok {
		return "-" + strconv.FormatInt(pct, 10) + "%"
	}
	return ""
}

// Finish fills the pack size and unit price from the first of sizeTexts that names a size (dropping a
// shown unit price whose unit differs from that size's), and
// applies the price rules every store shares: no price means unavailable, and a regular price only
// counts when it is above the price (which makes it a promotion).
func (s ProductSnapshot) Finish(sizeTexts ...string) ProductSnapshot {
	var shownUnit string
	if s.UnitPrice != nil && s.Unit != nil {
		shownUnit = *s.Unit
	}
	if s.Quantity == nil {
		for _, t := range sizeTexts {
			if q, ok := ParseQuantity(t); ok {
				s.Quantity, s.Unit = &q.Amount, &q.Unit
				break
			}
		}
	}
	if shownUnit != "" && (s.Unit == nil || *s.Unit != shownUnit) {
		// the page's figure is per another unit (e.g. "1.69 €/un" for a 100 g pack): it can't be a
		// price per kg / l, so work it out from the pack size instead
		s.UnitPrice = nil
	}
	if s.UnitPrice == nil && s.Quantity != nil && s.Price != nil && !s.Quantity.IsZero() {
		up := s.Price.Div(*s.Quantity)
		s.UnitPrice = &up
	}
	if s.Price != nil && s.Price.Sign() <= 0 {
		s.Price = nil
	}
	if s.Price == nil {
		s.Available = false
		s.UnitPrice = nil
	}
	if s.RegularPrice != nil && s.Price != nil && s.RegularPrice.Cmp(*s.Price) > 0 {
		s.OnPromo = true
	} else {
		s.RegularPrice = nil
	}
	return s
}

// CatalogueEntry is a product URL found in a store's sitemap, before its page is fetched.
type CatalogueEntry struct {
	Store string
	SKU   string
	URL   string
	Name  string // best guess from the URL slug; replaced by the real name once scraped
}

// NameFromSlug turns "leite-meio-gordo" into "Leite meio gordo".
func NameFromSlug(slug string) string {
	words := strings.TrimSpace(strings.ReplaceAll(slug, "-", " "))
	if words == "" {
		return ""
	}
	r := []rune(words)
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

// ScrapeTarget is a product page to fetch.
type ScrapeTarget struct {
	ProductID int64
	URL       string
}
