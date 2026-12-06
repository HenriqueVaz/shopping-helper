package stores

import (
	"regexp"
	"strings"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
)

// Lidl Portugal has no online grocery shop; its site lists only current offers (~300 products).
type Lidl struct{}

var lidl = site{
	id:      "lidl",
	sitemap: "https://www.lidl.pt/static/sitemap.xml",
	urlRe:   regexp.MustCompile(`lidl\.pt/p/(?P<slug>[^/]+)/p(?P<sku>\d+)`),
}

// ID implements app.Source.
func (Lidl) ID() string { return lidl.id }

// FullCatalogue implements app.Source: only offers are published.
func (Lidl) FullCatalogue() bool { return false }

// SitemapIndex implements app.Source.
func (Lidl) SitemapIndex() string { return lidl.sitemap }

// ProductSitemaps implements app.Source.
func (Lidl) ProductSitemaps(urls []string) []string { return productSitemaps(urls, "product_sitemap") }

// CatalogueEntry implements app.Source.
func (Lidl) CatalogueEntry(url string) (domain.CatalogueEntry, bool) { return lidl.catalogueEntry(url) }

// ParseProduct implements app.Source.
func (Lidl) ParseProduct(page, url string) (domain.ProductSnapshot, error) {
	doc := parse(page)
	ld := jsonLDProduct(doc)
	if ld == nil {
		return domain.ProductSnapshot{}, parseErr("no product JSON-LD on Lidl page")
	}
	offer := firstOffer(ld)
	sku := str(ld["sku"])
	if sku == "" {
		return domain.ProductSnapshot{}, parseErr("no sku")
	}

	box := doc.Find(".ods-price").First()
	badge := text(box, ".ods-price__box-content-text-el")
	regular := price(nodeText(box.Find(".ods-price__stroke-price s").First()))
	footer := nodeText(box.Find(".ods-price__footer").First())

	name := first(str(ld["name"]), text(doc.Selection, "h1"))
	brand := brandName(ld)
	fullName := name
	if brand != "" && !strings.Contains(strings.ToLower(name), strings.ToLower(brand)) {
		fullName = brand + " " + name
	}
	snap := domain.ProductSnapshot{
		Store:        lidl.id,
		SKU:          sku,
		URL:          first(str(ld["url"]), url),
		Name:         fullName,
		Brand:        opt(brand),
		EAN:          cleanEAN(first(str(ld["gtin13"]), str(ld["gtin"]))),
		ImageURL:     opt(str(ld["image"])),
		Price:        orPrice(price(text(box, ".ods-price__value")), price(offer["price"])),
		RegularPrice: regular,
		OnPromo:      badge != "" || regular != nil,
		PromoLabel:   opt(badge),
		Available:    true,
	}
	setUnitPrice(&snap, footer)
	return snap.Finish(footer, name), nil
}
