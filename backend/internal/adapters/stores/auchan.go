package stores

import (
	"regexp"
	"strings"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
)

// Auchan has the full catalogue online, with barcodes and promotion end dates.
type Auchan struct{}

var auchan = site{
	id:      "auchan",
	sitemap: "https://www.auchan.pt/sitemap_index.xml",
	urlRe:   regexp.MustCompile(`auchan\.pt/pt/(?:[^/]+/)*(?P<slug>[^/]+)/(?P<sku>\d+)\.html`),
}

// soldByKg matches names ending in "KG" without a pack size before it: loose produce and butcher
// cuts ("TOMATE RAMA KG"). "... 500G KG" or "1KG" are packs, not per-kg prices.
var soldByKg = regexp.MustCompile(`(?i)(?:^|[^\d,.])\s+kg\s*$`)

// ID implements app.Source.
func (Auchan) ID() string { return auchan.id }

// FullCatalogue implements app.Source.
func (Auchan) FullCatalogue() bool { return true }

// SitemapIndex implements app.Source.
func (Auchan) SitemapIndex() string { return auchan.sitemap }

// ProductSitemaps implements app.Source.
func (Auchan) ProductSitemaps(urls []string) []string { return productSitemaps(urls, "product") }

// CatalogueEntry implements app.Source.
func (Auchan) CatalogueEntry(url string) (domain.CatalogueEntry, bool) {
	return auchan.catalogueEntry(url)
}

// ParseProduct implements app.Source. Auchan serves delisted products as a "not found" page with
// HTTP 200, which is reported as app.ErrProductGone.
func (Auchan) ParseProduct(page, url string) (domain.ProductSnapshot, error) {
	doc := parse(page)
	ld := jsonLDProduct(doc)
	detail := doc.Find(".product-detail[data-pid]").First()
	if ld == nil && detail.Length() == 0 {
		if strings.Contains(page, "temos o que procura") { // "Não temos o que procura"
			return domain.ProductSnapshot{}, app.ErrProductGone
		}
		return domain.ProductSnapshot{}, parseErr("no product data on Auchan page")
	}
	offer := firstOffer(ld)
	pid, _ := detail.Attr("data-pid")
	sku := first(str(ld["sku"]), pid)
	if sku == "" {
		return domain.ProductSnapshot{}, parseErr("no sku")
	}

	box := doc.Find(".prices.auc-pdp-price").First()
	if box.Length() == 0 {
		box = doc.Find(".prices").First()
	}
	sales, _ := box.Find(".sales .value").First().Attr("content")
	listed, _ := box.Find(".strike-through.value, .list .value").First().Attr("content")
	cartPromo := text(doc.Selection, ".auc-promo--comarch__label--text") // e.g. "-35% NO CARRINHO"
	ean, _ := detail.Attr("data-ean")

	snap := domain.ProductSnapshot{
		Store:        auchan.id,
		SKU:          sku,
		URL:          url,
		Name:         first(str(ld["name"]), text(doc.Selection, "h1.product-name")),
		Brand:        opt(brandName(ld)),
		EAN:          cleanEAN(first(str(ld["gtin"]), str(ld["gtin13"]), ean)),
		ImageURL:     opt(str(ld["image"])),
		Price:        orPrice(price(sales), price(offer["price"])),
		RegularPrice: price(listed),
		OnPromo:      doc.Find(".auc-price__promotion--show").Length() > 0 || cartPromo != "",
		PromoLabel:   opt(cartPromo),
		PromoEnds:    endDate(text(doc.Selection, ".auc-price__promotion--pdp__date")),
		Available:    available(offer),
	}
	setUnitPrice(&snap, text(doc.Selection, ".auc-measures--price-per-unit"))
	if size, ok := domain.ParseQuantity(snap.Name); ok && snap.UnitPrice != nil && snap.Price != nil &&
		snap.Unit != nil && size.Unit == *snap.Unit && snap.UnitPrice.Cmp(*snap.Price) == 0 &&
		!size.Amount.IsZero() && size.Amount.Cmp(domain.Dec(1, 1)) != 0 {
		// some pages show the pack's shelf price as its €/kg ("MOZZARELLA ... 100G": 1.69 "€/kg");
		// recompute it from the pack size in the name
		up := snap.Price.Div(size.Amount)
		snap.UnitPrice = &up
	}
	if soldByKg.MatchString(snap.Name) && snap.Price != nil {
		// priced per kg; the page's per-unit figure, when present, is per "un" and would hide the
		// product from €/kg comparisons
		one, kg := domain.Dec(1, 1), domain.UnitKg
		snap.Quantity, snap.Unit, snap.UnitPrice = &one, &kg, snap.Price
	}
	snap = snap.Finish(snap.Name, str(ld["description"]))
	if snap.OnPromo && snap.PromoLabel == nil {
		snap.PromoLabel = opt(snap.DiscountLabel())
	}
	return snap, nil
}
