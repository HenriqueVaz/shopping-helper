package stores

import (
	"regexp"
	"strings"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
)

// Continente has the full catalogue online, with barcodes.
type Continente struct{}

var continente = site{
	id:      "continente",
	sitemap: "https://www.continente.pt/sitemap_index.xml",
	urlRe:   regexp.MustCompile(`continente\.pt/produto/(?P<slug>[^/]+?)-(?P<sku>\d+)\.html`),
}

// ID implements app.Source.
func (Continente) ID() string { return continente.id }

// FullCatalogue implements app.Source.
func (Continente) FullCatalogue() bool { return true }

// SitemapIndex implements app.Source.
func (Continente) SitemapIndex() string { return continente.sitemap }

// ProductSitemaps implements app.Source.
func (Continente) ProductSitemaps(urls []string) []string { return productSitemaps(urls, "product") }

// CatalogueEntry implements app.Source.
func (Continente) CatalogueEntry(url string) (domain.CatalogueEntry, bool) {
	return continente.catalogueEntry(url)
}

// ParseProduct implements app.Source.
func (Continente) ParseProduct(page, url string) (domain.ProductSnapshot, error) {
	doc := parse(page)
	ld := jsonLDProduct(doc)
	detail := doc.Find("[data-product-detail-impression]").First()
	item := firstItem(jsonAttr(detail, "data-product-detail-impression"))
	if ld == nil && item == nil {
		return domain.ProductSnapshot{}, parseErr("no product data on Continente page")
	}
	offer := firstOffer(ld)
	pid, _ := detail.Attr("data-pid")
	sku := first(str(ld["sku"]), str(item["item_id"]), pid)
	if sku == "" {
		return domain.ProductSnapshot{}, parseErr("no sku")
	}

	var categories []string
	for _, k := range []string{"item_category2", "item_category3", "item_category4"} {
		if c := str(item[k]); c != "" {
			categories = append(categories, c)
		}
	}
	snap := domain.ProductSnapshot{
		Store:        continente.id,
		SKU:          sku,
		URL:          first(str(offer["url"]), url),
		Name:         first(str(ld["name"]), str(item["item_name"]), text(doc.Selection, "h1")),
		Brand:        opt(first(brandName(ld), str(item["item_brand"]))),
		EAN:          cleanEAN(first(str(ld["gtin13"]), str(ld["gtin"]))),
		Category:     opt(strings.Join(categories, " > ")),
		ImageURL:     opt(str(ld["image"])),
		Price:        orPrice(price(offer["price"]), price(item["price"])),
		RegularPrice: price(item["pre_discount_price"]),
		Available:    available(offer),
	}
	setUnitPrice(&snap, text(doc.Selection, ".pwc-tile--price-secondary"))
	weighedPerKg(&snap, text(doc.Selection, ".pwc-tile--price-primary"))
	if snap.RegularPrice != nil && snap.Price != nil && snap.RegularPrice.Cmp(*snap.Price) > 0 {
		snap.PromoLabel = opt(snap.DiscountLabel())
	}
	return snap.Finish(text(doc.Selection, ".ct-pdp--unit"), snap.Name), nil
}

// weighedPerKg handles meat and fish sold by weight ("emb. 2,2 kg (aprox.)", "Quant. Mínima = 1,55 kg").
// Their main price is shown per kg ("6,45€/kg"), and the second figure is the estimated pack price
// ("14,19€/un"), so the price itself is the unit price and must not be divided by the pack weight.
func weighedPerKg(s *domain.ProductSnapshot, primaryText string) {
	m := perUnitPriceRe.FindStringSubmatch(primaryText)
	if s.Price == nil || m == nil {
		return
	}
	up, unit := *s.Price, strings.ToLower(m[1])
	s.UnitPrice, s.Unit = &up, &unit
}

var perUnitPriceRe = regexp.MustCompile(`(?i)/\s*(kg|l)\s*$`)
