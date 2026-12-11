package stores_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/adapters/stores"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func source(id string) app.Source {
	for _, s := range stores.All() {
		if s.ID() == id {
			return s
		}
	}
	panic(id)
}

func parse(t *testing.T, store, name string) domain.ProductSnapshot {
	t.Helper()
	s, err := source(store).ParseProduct(fixture(t, name), "https://example/")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// want is a snapshot written as strings ("" = nil), easy to compare and read.
type want struct {
	SKU, URL, Name, Brand, EAN, Category, Image                 string
	Quantity, Unit, Price, Regular, UnitPrice, PromoLabel, Ends string
	OnPromo, Available                                          bool
}

func flatten(s domain.ProductSnapshot) want {
	d := func(v *domain.Decimal) string {
		if v == nil {
			return ""
		}
		return v.String()
	}
	p := func(v *string) string {
		if v == nil {
			return ""
		}
		return *v
	}
	ends := ""
	if s.PromoEnds != nil {
		ends = s.PromoEnds.Format("2006-01-02")
	}
	return want{SKU: s.SKU, URL: s.URL, Name: s.Name, Brand: p(s.Brand), EAN: p(s.EAN), Category: p(s.Category),
		Image: p(s.ImageURL), Quantity: d(s.Quantity), Unit: p(s.Unit), Price: d(s.Price), Regular: d(s.RegularPrice),
		UnitPrice: d(s.UnitPrice), PromoLabel: p(s.PromoLabel), Ends: ends, OnPromo: s.OnPromo, Available: s.Available}
}

// The expected values are what the Python scraper produced for the same pages before the port.
func TestParsersMatchThePythonScraper(t *testing.T) {
	cases := []struct {
		store, fixture string
		want           want
	}{
		{"continente", "continente_regular.html", want{SKU: "8912985",
			URL:  "https://www.continente.pt/produto/leite-meio-gordo-acores-com-tampa-rosca-continente-8912985.html",
			Name: "Leite Meio Gordo Açores com Tampa Rosca Continente", Brand: "Continente", EAN: "5601312519119",
			Category: "Laticínios e Ovos > Leites > Meio Gordo",
			Image:    "https://www.continente.pt/dw/image/v2/BDVS_PRD/on/demandware.static/-/Sites-col-master-catalog/default/dwefa8691e/images/col/891/8912985-frente.jpg?sw=2000&sh=2000",
			Quantity: "1", Unit: "l", Price: "0.87", UnitPrice: "0.87", Available: true}},
		{"continente", "continente_promo.html", want{SKU: "8984047",
			URL:  "https://www.continente.pt/produto/petalas-de-chocolate-de-leite-e-avela-bem-me-quer-8984047.html",
			Name: "Pétalas de Chocolate de Leite e Avelã Bem Me Quer", Brand: "Bem Me Quer", EAN: "5601312162179",
			Category: "Mercearia > Chocolate, Gomas e Rebuçados > Snacks de Chocolate",
			Image:    "https://www.continente.pt/dw/image/v2/BDVS_PRD/on/demandware.static/-/Sites-col-master-catalog/default/dwbc4e797f/images/col/898/8984047-frente.png?sw=2000&sh=2000",
			Quantity: "0.125", Unit: "kg", Price: "2.99", Regular: "3.29", UnitPrice: "23.92", PromoLabel: "-9%",
			OnPromo: true, Available: true}},
		{"auchan", "auchan_regular.html", want{SKU: "2137", URL: "https://example/",
			Name: "Leite Corporal Body Milk Nutritivo NIVEA 250 ml", Brand: "NIVEA", EAN: "5601131781131",
			Image:    "https://www.auchan.pt/on/demandware.static/-/Sites-auchan-pt-master-catalog/default/dwa03fc34a/images/hi-res/000002137.jpg",
			Quantity: "0.25", Unit: "l", Price: "3.56", UnitPrice: "14.24", Available: true}},
		{"auchan", "auchan_promo.html", want{SKU: "2479", URL: "https://example/",
			Name: "BOLACHA CUÉTARA WAFFER FRESH CÔCO 150G", Brand: "CUÉTARA", EAN: "8434165442863",
			Image:    "https://www.auchan.pt/on/demandware.static/-/Sites-auchan-pt-master-catalog/default/dw03a48f87/images/hi-res/000002479.jpg",
			Quantity: "0.15", Unit: "kg", Price: "0.99", Regular: "1.69", UnitPrice: "6.6", PromoLabel: "-41%",
			Ends: "2026-12-02", OnPromo: true, Available: true}},
		{"pingodoce", "pingodoce_regular.html", want{SKU: "5787",
			URL:  "https://www.pingodoce.pt/home/produtos/bolachas-cereais-e-guloseimas/chocolates-e-guloseimas/tabletes-de-chocolate/tablete-de-chocolate-de-leite-crunch-5787.html",
			Name: "Tablete de Chocolate de Leite", Brand: "Crunch", Category: "Bolachas, Cereais e Guloseimas > Tabletes de Chocolate",
			Image:    "https://static.pingodoce.pt/dw/image/v2/BLJJ_PRD/on/demandware.static/-/Sites-pingo-doce-master/default/dw8cff88d2/images/large/5787_a6fc3ef70ddfcc4c29ba55c9479cc959.png",
			Quantity: "0.1", Unit: "kg", Price: "2.99", UnitPrice: "29.9", Available: true}},
		{"pingodoce", "pingodoce_promo.html", want{SKU: "975852",
			URL:  "https://www.pingodoce.pt/home/produtos/aguas-sumos-e-refrigerantes/aguas/aguas-com-gas/agua-com-gas-limao-pack-8-frize-975852.html",
			Name: "Água com Gás Limão Pack 8", Brand: "Frize", Category: "Águas, Sumos e Refrigerantes > Águas com Gás",
			Image:    "https://static.pingodoce.pt/dw/image/v2/BLJJ_PRD/on/demandware.static/-/Sites-pingo-doce-master/default/dw8cff88d2/images/large/975852_c5f4dce71e297b17198b5beb5736b8ce.png",
			Quantity: "2", Unit: "l", Price: "4.35", Regular: "5.98", UnitPrice: "2.17", PromoLabel: "-27%",
			OnPromo: true, Available: true}},
		{"pingodoce", "pingodoce_unavailable.html", want{SKU: "976421",
			URL:  "https://www.pingodoce.pt/home/produtos/vinhos/vinho-rose/vinho-rose-frances-la-vieille-ferme-la-vieille-ferme-976421.html",
			Name: "Vinho Rosé Francês La Vieille Ferme", Brand: "La Vieille Ferme", Category: "Vinho Rosé",
			Image:    "https://static.pingodoce.pt/dw/image/v2/BLJJ_PRD/on/demandware.static/-/Sites-pingo-doce-master/default/dw8cff88d2/images/large/976421_8a548b5090ad5df3c4b5c4743111594e.png",
			Quantity: "1.5", Unit: "l"}},
		{"lidl", "lidl_promo.html", want{SKU: "11511675", URL: "https://www.lidl.pt/p/gallo-azeite-subtil/p11511675",
			Name: "GALLO Azeite Subtil", Brand: "GALLO", EAN: "5601252106615",
			Image:    "https://www.lidl.pt/assets/gcpb4fede53b66e47d5bd704a9c8ae84e8d.png",
			Quantity: "0.75", Unit: "l", Price: "3.79", Regular: "7.99", UnitPrice: "5.05", PromoLabel: "-52%",
			OnPromo: true, Available: true}},
	}
	for _, c := range cases {
		t.Run(c.fixture, func(t *testing.T) {
			got := parse(t, c.store, c.fixture)
			if got.Store != c.store {
				t.Errorf("store = %s", got.Store)
			}
			if g := flatten(got); !reflect.DeepEqual(g, c.want) {
				t.Errorf("\n got %+v\nwant %+v", g, c.want)
			}
		})
	}
}

func TestBlockPagesAreParseErrors(t *testing.T) {
	var pe *stores.ParseError
	for _, s := range stores.All() {
		_, err := s.ParseProduct("<html><body>Access denied</body></html>", "x")
		if !errors.As(err, &pe) || pe.Error() == "" {
			t.Errorf("%s: got %v", s.ID(), err)
		}
	}
}

func TestPagesWithoutSKU(t *testing.T) {
	pages := map[string]string{
		"continente": `<script type="application/ld+json">{"@type":"Product","name":"x"}</script>`,
		"auchan":     `<script type="application/ld+json">{"@type":"Product","name":"x"}</script>`,
		"pingodoce":  `<script type="application/ld+json">{"@type":"Product","name":"x"}</script>`,
		"lidl":       `<script type="application/ld+json">{"@type":"Product","name":"x"}</script>`,
	}
	for store, page := range pages {
		if _, err := source(store).ParseProduct(page, "x"); err == nil || err.Error() != "no sku" {
			t.Errorf("%s: got %v", store, err)
		}
	}
}

func TestAuchanDelistedPageIsGone(t *testing.T) {
	_, err := source("auchan").ParseProduct(fixture(t, "auchan_not_found.html"), "x")
	if !errors.Is(err, app.ErrProductGone) {
		t.Fatalf("got %v", err)
	}
}

func TestAuchanSoldByKgIsPricedPerKg(t *testing.T) {
	page := strings.ReplaceAll(fixture(t, "auchan_regular.html"), "Leite Corporal Body Milk Nutritivo NIVEA 250 ml", "PEITO DE FRANGO KG")
	s, err := source("auchan").ParseProduct(page, "https://example/")
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "PEITO DE FRANGO KG" || s.Quantity.String() != "1" || *s.Unit != "kg" || s.UnitPrice != s.Price {
		t.Fatalf("got %+v", flatten(s))
	}
}

func TestAuchanUnitPriceEqualToPackPriceIsRecomputed(t *testing.T) {
	// Auchan sometimes shows a small pack's shelf price as its price per kg / l, or as a price per
	// unit; either way the price per litre comes from the pack size in the name.
	page := strings.ReplaceAll(fixture(t, "auchan_regular.html"), "Leite Corporal Body Milk Nutritivo NIVEA 250 ml", "Queijo Mozzarella sem lactose 100 ml")
	cases := []struct{ shown, unit, unitPrice string }{
		{"14.24 €/Lt", "l", "14.24"}, // a plausible per-litre figure is kept as shown
		{"3.56 €/Lt", "l", "35.6"},   // 3.56 for 100 ml
		{"3.56 €/un", "l", "35.6"},   // per unit, not per litre
	}
	for _, c := range cases {
		s, err := source("auchan").ParseProduct(strings.ReplaceAll(page, "14.24 €/Lt", c.shown), "https://example/")
		if err != nil {
			t.Fatal(err)
		}
		if *s.Unit != c.unit || s.UnitPrice.String() != c.unitPrice {
			t.Errorf("%s: got %s per %s", c.shown, s.UnitPrice, *s.Unit)
		}
	}
}

func TestContinenteWeighedProductsArePricedPerKg(t *testing.T) {
	// meat and fish sold by weight: the main price is per kg ("6,45€/kg") and the second figure is
	// the estimated pack price ("14,19€/un"), whatever the size wording
	base := strings.Replace(fixture(t, "continente_regular.html"), ",87€</span>", ",87€</span>/kg", 1)
	base = strings.Replace(base, `<div class="pwc-tile--price-secondary d-none">`, `<div class="pwc-tile--price-secondary d-none">1,91€/un`, 1)
	for _, size := range []string{"emb. 2,2 kg (aprox.)", "Quant. M&iacute;nima = 2,2 kg"} {
		s, err := source("continente").ParseProduct(strings.ReplaceAll(base, "emb. 1 lt", size), "https://example/")
		if err != nil {
			t.Fatal(err)
		}
		if *s.Unit != "kg" || s.Quantity.String() != "2.2" || s.Price.String() != "0.87" || s.UnitPrice.String() != "0.87" {
			t.Errorf("%q: got %+v", size, flatten(s))
		}
	}
	// a pack priced per pack keeps its €/kg from the size
	s, err := source("continente").ParseProduct(strings.ReplaceAll(fixture(t, "continente_regular.html"), "emb. 1 lt", "emb. 2,2 kg"), "https://example/")
	if err != nil {
		t.Fatal(err)
	}
	if s.UnitPrice.String() != "0.3955" {
		t.Errorf("pack: got %s", s.UnitPrice)
	}
}

func TestFallbacksFromAnalyticsData(t *testing.T) {
	// no JSON-LD: everything comes from the analytics attributes and the page
	cont := `<h1> Leite </h1><div data-pid="77" data-product-detail-impression='{"items":[{"item_name":"","price":1.5,"item_brand":"Mimosa"}]}'></div>`
	s, err := source("continente").ParseProduct(cont, "https://c/77")
	if err != nil || s.SKU != "77" || s.Name != "Leite" || *s.Brand != "Mimosa" || s.Price.String() != "1.5" || s.URL != "https://c/77" {
		t.Fatalf("continente: %+v %v", flatten(s), err)
	}
	pd := `<h1 class="product-name">Arroz</h1><div class="product-detail" data-pid="88" data-gtm-info='{"items":[{"price":"0.99"}]}'></div>`
	s, err = source("pingodoce").ParseProduct(pd, "https://p/88")
	if err != nil || s.SKU != "88" || s.Name != "Arroz" || s.Price.String() != "0.99" || s.Category != nil {
		t.Fatalf("pingodoce: %+v %v", flatten(s), err)
	}
	au := `<h1 class="product-name">Massa 500 g</h1><div class="product-detail" data-pid="99" data-ean="12345678"></div>
		<div class="prices"><span class="sales"><span class="value" content="1.10"></span></span></div>
		<span class="auc-promo--comarch__label--text">-35% NO CARRINHO</span>`
	s, err = source("auchan").ParseProduct(au, "https://a/99")
	if err != nil || s.SKU != "99" || *s.EAN != "12345678" || s.Price.String() != "1.1" || !s.OnPromo ||
		*s.PromoLabel != "-35% NO CARRINHO" || s.Quantity.String() != "0.5" {
		t.Fatalf("auchan: %+v %v", flatten(s), err)
	}
	// Lidl without a price box: offer price, list-valued offers, brand already in the name
	li := `<script type="application/ld+json">[{"@type":"BreadcrumbList"},{"@type":"Product","sku":5,"name":"Gallo Azeite 1 L",
		"brand":"GALLO","gtin":"123","offers":[{"price":4.5,"availability":"InStock"}]}]</script>`
	s, err = source("lidl").ParseProduct(li, "https://www.lidl.pt/p/x/p5")
	if err != nil || s.SKU != "5" || s.Name != "Gallo Azeite 1 L" || s.EAN != nil || s.Price.String() != "4.5" || s.OnPromo ||
		s.UnitPrice.String() != "4.5" || s.URL != "https://www.lidl.pt/p/x/p5" {
		t.Fatalf("lidl: %+v %v", flatten(s), err)
	}
}

func TestOddJSON(t *testing.T) {
	// broken JSON-LD is skipped; offers may be an empty list; brand a plain string; numbers as SKUs
	page := `<script type="application/ld+json">{broken</script>
		<script type="application/ld+json">{"@type":"Product","sku":123,"name":["Leite 1 L"],"brand":"Mimosa","offers":[]}</script>
		<div data-product-detail-impression='{"items":[]}'></div>`
	s, err := source("continente").ParseProduct(page, "u")
	if err != nil || s.SKU != "123" || s.Name != "Leite 1 L" || *s.Brand != "Mimosa" || s.Price != nil || s.Available {
		t.Fatalf("got %+v %v", flatten(s), err)
	}
	page = `<script type="application/ld+json">{"@type":"Product","sku":"1","name":"x","offers":["bad"],"image":[],"brand":{"name":true}}</script>`
	s, err = source("continente").ParseProduct(page, "u")
	if err != nil || s.ImageURL != nil || *s.Brand != "true" {
		t.Fatalf("got %+v %v", flatten(s), err)
	}
	if _, err := source("continente").ParseProduct(`<div data-product-detail-impression='{bad'></div>`, "u"); err == nil {
		t.Fatal("bad analytics JSON and no JSON-LD should fail")
	}
}

func TestEndDates(t *testing.T) {
	page := func(dates string) string {
		return `<div class="product-detail" data-pid="1"></div><span class="auc-price__promotion--pdp__date">` + dates + `</span>`
	}
	for dates, want := range map[string]string{"de 26/11/2026 a 2/12/2026": "2026-12-02", "até 31/02/2026": "", "brevemente": ""} {
		s, err := source("auchan").ParseProduct(page(dates), "u")
		if err != nil || flatten(s).Ends != want {
			t.Errorf("%q: got %q %v", dates, flatten(s).Ends, err)
		}
	}
}

func TestCatalogueEntries(t *testing.T) {
	cases := []struct{ url, store, sku, name string }{
		{"https://www.continente.pt/produto/leite-meio-gordo-acores-com-tampa-rosca-continente-8912985.html", "continente", "8912985", "Leite meio gordo acores com tampa rosca continente"},
		{"https://www.auchan.pt/pt/alimentacao/mercearia/bolachas-e-bolos/bolos-recheados/bolacha-cuetara-waffer-fresh-coco-150g/2479.html", "auchan", "2479", "Bolacha cuetara waffer fresh coco 150g"},
		{"https://www.pingodoce.pt/home/produtos/aguas-sumos-e-refrigerantes/aguas/aguas-com-gas/agua-com-gas-limao-pack-8-frize-975852.html", "pingodoce", "975852", "Agua com gas limao pack 8 frize"},
		{"https://www.lidl.pt/p/gallo-azeite-subtil/p11511675", "lidl", "11511675", "Gallo azeite subtil"},
	}
	for _, c := range cases {
		var matched []string
		for _, s := range stores.All() {
			if e, ok := s.CatalogueEntry(c.url); ok {
				matched = append(matched, s.ID())
				if e.Store != c.store || e.SKU != c.sku || e.Name != c.name || e.URL != c.url {
					t.Errorf("%s: got %+v", c.url, e)
				}
			}
		}
		if len(matched) != 1 || matched[0] != c.store {
			t.Errorf("%s matched %v", c.url, matched)
		}
	}
}

func TestSourcesDescribeTheirSites(t *testing.T) {
	sitemaps := []string{"https://x/sitemap_0-product.xml", "https://x/product_sitemap_1.xml.gz", "https://x/sitemap_0-category.xml"}
	for _, s := range stores.All() {
		if !strings.HasPrefix(s.SitemapIndex(), "https://www."+s.ID()) && s.ID() != "pingodoce" {
			t.Errorf("%s sitemap %s", s.ID(), s.SitemapIndex())
		}
		got := s.ProductSitemaps(sitemaps)
		if s.ID() == "lidl" {
			if s.FullCatalogue() || len(got) != 1 || got[0] != sitemaps[1] {
				t.Errorf("lidl: %v", got)
			}
		} else if !s.FullCatalogue() || len(got) != 2 {
			t.Errorf("%s: %v", s.ID(), got)
		}
	}
}
