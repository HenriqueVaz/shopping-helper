package stores

import (
	"regexp"
	"strings"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
)

// PingoDoce has the full catalogue online but no barcodes, so matching relies on name and size.
type PingoDoce struct{}

var pingoDoce = site{
	id:      "pingodoce",
	sitemap: "https://www.pingodoce.pt/home/sitemap_index.xml",
	urlRe:   regexp.MustCompile(`pingodoce\.pt/home/produtos/(?:[^/]+/)*(?P<slug>[^/]+?)-(?P<sku>\d+)\.html`),
}

// ID implements app.Source.
func (PingoDoce) ID() string { return pingoDoce.id }

// FullCatalogue implements app.Source.
func (PingoDoce) FullCatalogue() bool { return true }

// SitemapIndex implements app.Source.
func (PingoDoce) SitemapIndex() string { return pingoDoce.sitemap }

// ProductSitemaps implements app.Source.
func (PingoDoce) ProductSitemaps(urls []string) []string { return productSitemaps(urls, "product") }

// CatalogueEntry implements app.Source.
func (PingoDoce) CatalogueEntry(url string) (domain.CatalogueEntry, bool) {
	return pingoDoce.catalogueEntry(url)
}

// ParseProduct implements app.Source.
func (PingoDoce) ParseProduct(page, url string) (domain.ProductSnapshot, error) {
	doc := parse(page)
	ld := jsonLDProduct(doc)
	detail := doc.Find(".product-detail.product-wrapper[data-gtm-info]").First()
	if detail.Length() == 0 {
		detail = doc.Find(".product-detail[data-pid]").First()
	}
	item := firstItem(jsonAttr(detail, "data-gtm-info"))
	if ld == nil && item == nil {
		return domain.ProductSnapshot{}, parseErr("no product data on Pingo Doce page")
	}
	pid, _ := detail.Attr("data-pid")
	sku := first(str(ld["sku"]), str(item["item_id"]), pid)
	if sku == "" {
		return domain.ProductSnapshot{}, parseErr("no sku")
	}

	box := doc.Find(".product-detail .prices").First()
	if box.Length() == 0 {
		box = doc.Find(".prices").First()
	}
	sales := box.Find(".sales .value").First()
	current := price(item["price"])
	if sales.Length() > 0 {
		content, _ := sales.Attr("content")
		current = price(content)
	}
	listed, _ := box.Find(".strike-through .value, .list .value").First().Attr("content")

	var categories []string
	for _, k := range []string{"item_category2", "item_category"} {
		if c := str(item[k]); c != "" {
			categories = append(categories, c)
		}
	}
	measure := text(doc.Selection, ".product-unit-measure") // "2 L | 2,17 €/L"
	snap := domain.ProductSnapshot{
		Store:        pingoDoce.id,
		SKU:          sku,
		URL:          first(str(ld["@id"]), url),
		Name:         first(str(ld["name"]), str(item["item_name"]), text(doc.Selection, "h1.product-name")),
		Brand:        opt(first(brandName(ld), str(item["item_brand"]))),
		Category:     opt(strings.Join(categories, " > ")),
		ImageURL:     opt(str(ld["image"])),
		Price:        current,
		RegularPrice: price(listed),
		Available:    true,
	}
	setUnitPrice(&snap, measure)
	size, _, _ := strings.Cut(measure, "|")
	snap = snap.Finish(size, str(ld["description"]), snap.Name)
	if snap.OnPromo {
		snap.PromoLabel = opt(snap.DiscountLabel())
	}
	return snap, nil
}
