package cli

import "github.com/HenriqueVaz/shopping-helper/backend/internal/domain"

// snapshotJSON is what `shopping scrape` prints; the live smoke test reads it.
type snapshotJSON struct {
	Store        string  `json:"store"`
	SKU          string  `json:"sku"`
	URL          string  `json:"url"`
	Name         string  `json:"name"`
	Brand        *string `json:"brand"`
	EAN          *string `json:"ean"`
	Category     *string `json:"category"`
	ImageURL     *string `json:"image_url"`
	Quantity     *string `json:"quantity"`
	Unit         *string `json:"unit"`
	Price        *string `json:"price"`
	RegularPrice *string `json:"regular_price"`
	UnitPrice    *string `json:"unit_price"`
	OnPromo      bool    `json:"on_promo"`
	PromoLabel   *string `json:"promo_label"`
	PromoEnds    *string `json:"promo_ends"`
	Available    bool    `json:"available"`
}

func decimalText(d *domain.Decimal) *string {
	if d == nil {
		return nil
	}
	s := d.String()
	return &s
}

func toJSON(s domain.ProductSnapshot) snapshotJSON {
	out := snapshotJSON{Store: s.Store, SKU: s.SKU, URL: s.URL, Name: s.Name, Brand: s.Brand, EAN: s.EAN,
		Category: s.Category, ImageURL: s.ImageURL, Quantity: decimalText(s.Quantity), Unit: s.Unit,
		Price: decimalText(s.Price), RegularPrice: decimalText(s.RegularPrice), UnitPrice: decimalText(s.UnitPrice),
		OnPromo: s.OnPromo, PromoLabel: s.PromoLabel, Available: s.Available}
	if s.PromoEnds != nil {
		d := s.PromoEnds.Format("2006-01-02")
		out.PromoEnds = &d
	}
	return out
}
