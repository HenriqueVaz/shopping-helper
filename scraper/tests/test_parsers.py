from datetime import date
from decimal import Decimal
from pathlib import Path

import pytest

from shopping_scraper.stores import STORES, ParseError, store_for_url

FIX = Path(__file__).parent / "fixtures"


def parse(store: str, fixture: str, url: str = "https://example/"):
    return STORES[store].parse_product((FIX / fixture).read_text(encoding="utf-8"), url)


def test_continente_regular():
    p = parse("continente", "continente_regular.html")
    assert p.sku == "8912985"
    assert p.name == "Leite Meio Gordo Açores com Tampa Rosca Continente"
    assert p.brand == "Continente"
    assert p.ean == "5601312519119"
    assert p.price == Decimal("0.87")
    assert p.on_promo is False and p.regular_price is None
    assert (p.quantity, p.unit) == (Decimal(1), "l")
    assert p.unit_price == Decimal("0.87")
    assert p.category == "Laticínios e Ovos > Leites > Meio Gordo"
    assert p.available


def test_continente_promo():
    p = parse("continente", "continente_promo.html")
    assert p.price == Decimal("2.99")
    assert p.regular_price == Decimal("3.29")
    assert p.on_promo and p.promo_label == "-9%"
    assert (p.quantity, p.unit) == (Decimal("0.125"), "kg")
    assert p.unit_price == Decimal("23.92")  # taken from the store's own unit price


def test_auchan_regular():
    p = parse("auchan", "auchan_regular.html")
    assert p.sku == "2137"
    assert p.ean == "5601131781131"
    assert p.price == Decimal("3.56")
    assert p.on_promo is False  # the "Promoção" label is hidden unless --show
    assert (p.quantity, p.unit) == (Decimal("0.25"), "l")
    assert p.unit_price == Decimal("14.24")


def test_auchan_promo():
    p = parse("auchan", "auchan_promo.html")
    assert p.price == Decimal("0.99")
    assert p.regular_price == Decimal("1.69")
    assert p.on_promo and p.promo_label == "-41%"
    assert p.promo_ends == date(2026, 12, 2)
    assert (p.quantity, p.unit) == (Decimal("0.15"), "kg")
    assert p.unit_price == Decimal("6.6")


def test_pingodoce_regular():
    p = parse("pingodoce", "pingodoce_regular.html")
    assert p.sku == "5787"
    assert p.ean is None
    assert p.brand == "Crunch"
    assert p.price == Decimal("2.99")
    assert not p.on_promo
    assert (p.quantity, p.unit) == (Decimal("0.1"), "kg")
    assert p.unit_price == Decimal("29.9")


def test_pingodoce_promo_multipack():
    p = parse("pingodoce", "pingodoce_promo.html")
    assert p.price == Decimal("4.35")
    assert p.regular_price == Decimal("5.98")
    assert p.on_promo and p.promo_label == "-27%"
    assert (p.quantity, p.unit) == (Decimal(2), "l")
    assert p.unit_price == Decimal("2.17")


def test_pingodoce_unavailable():
    p = parse("pingodoce", "pingodoce_unavailable.html")
    assert p.price is None
    assert p.available is False
    assert (p.quantity, p.unit) == (Decimal("1.5"), "l")


def test_lidl_promo():
    p = parse("lidl", "lidl_promo.html")
    assert p.sku == "11511675"
    assert p.ean == "5601252106615"
    assert p.name == "GALLO Azeite Subtil"
    assert p.price == Decimal("3.79")
    assert p.regular_price == Decimal("7.99")
    assert p.on_promo and p.promo_label == "-52%"
    assert (p.quantity, p.unit) == (Decimal("0.75"), "l")
    assert p.unit_price == Decimal("5.05")


def test_block_page_raises():
    with pytest.raises(ParseError):
        STORES["continente"].parse_product("<html><body>Access denied</body></html>", "x")


@pytest.mark.parametrize(
    "url,store,sku",
    [
        ("https://www.continente.pt/produto/leite-meio-gordo-acores-com-tampa-rosca-continente-8912985.html", "continente", "8912985"),
        ("https://www.auchan.pt/pt/alimentacao/mercearia/bolachas-e-bolos/bolos-recheados/bolacha-cuetara-waffer-fresh-coco-150g/2479.html", "auchan", "2479"),
        ("https://www.pingodoce.pt/home/produtos/aguas-sumos-e-refrigerantes/aguas/aguas-com-gas/agua-com-gas-limao-pack-8-frize-975852.html", "pingodoce", "975852"),
        ("https://www.lidl.pt/p/gallo-azeite-subtil/p11511675", "lidl", "11511675"),
    ],
)
def test_url_routing(url, store, sku):
    s = store_for_url(url)
    assert s is not None and s.id == store
    entry = s.catalogue_entry(url)
    assert entry.sku == sku and entry.name


def test_auchan_delisted_page_is_gone_not_broken():
    from shopping_scraper.stores import ProductGone

    with pytest.raises(ProductGone):
        parse("auchan", "auchan_not_found.html")


def test_auchan_sold_by_kg_is_priced_per_kg():
    html = (FIX / "auchan_regular.html").read_text(encoding="utf-8")
    html = html.replace("Leite Corporal Body Milk Nutritivo NIVEA 250 ml", "PEITO DE FRANGO KG")
    p = STORES["auchan"].parse_product(html, "https://example/")
    assert p.name == "PEITO DE FRANGO KG"
    assert (p.quantity, p.unit, p.unit_price) == (Decimal(1), "kg", p.price)


def test_auchan_unit_price_equal_to_pack_price_is_recomputed():
    # Auchan sometimes shows a small pack's shelf price as its price per kg / L
    html = (FIX / "auchan_regular.html").read_text(encoding="utf-8")
    html = html.replace("Leite Corporal Body Milk Nutritivo NIVEA 250 ml", "Queijo Mozzarella sem lactose 100 ml")
    good = STORES["auchan"].parse_product(html, "https://example/")
    assert good.unit_price == Decimal("14.24")  # a plausible per-litre figure is kept as shown

    bad = STORES["auchan"].parse_product(html.replace("14.24 €/Lt", "3.56 €/Lt"), "https://example/")
    assert bad.unit_price == Decimal("35.6")  # 3.56 for 100 ml

    # or as a price per unit ("1.69 €/un" for a 100 g pack): per litre comes from the size instead
    per_un = STORES["auchan"].parse_product(html.replace("14.24 €/Lt", "3.56 €/un"), "https://example/")
    assert (per_un.unit, per_un.unit_price) == ("l", Decimal("35.6"))
