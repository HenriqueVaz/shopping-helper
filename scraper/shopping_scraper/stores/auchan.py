from __future__ import annotations

import re
from decimal import Decimal

from selectolax.lexbor import LexborHTMLParser as HTMLParser

from ..models import ProductSnapshot
from ..units import parse_quantity, parse_unit_price
from .base import (
    ParseError,
    ProductGone,
    Store,
    brand_name,
    clean_ean,
    dec,
    end_date,
    finish,
    first_offer,
    first_str,
    json_ld_products,
    text_of,
)


# Name ends in "KG" without a pack size before it ("... 500G KG" or "1KG" are packs, not per-kg prices).
SOLD_BY_KG = re.compile(r"(?<![\d,.])\s+kg\s*$", re.IGNORECASE)


class Auchan(Store):
    id = "auchan"
    name = "Auchan"
    base_url = "https://www.auchan.pt"
    sitemap_index = "https://www.auchan.pt/sitemap_index.xml"
    product_url_re = re.compile(r"auchan\.pt/pt/(?:[^/]+/)*(?P<slug>[^/]+)/(?P<sku>\d+)\.html")

    def parse_product(self, html: str, url: str) -> ProductSnapshot:
        tree = HTMLParser(html)
        ld = next(iter(json_ld_products(tree)), None)
        detail = tree.css_first(".product-detail[data-pid]")
        if ld is None and detail is None:
            if "temos o que procura" in html:  # "Não temos o que procura": delisted, served with HTTP 200
                raise ProductGone("Auchan shows its not-found page")
            raise ParseError("no product data on Auchan page")
        ld = ld or {}
        offer = first_offer(ld)
        sku = first_str(ld.get("sku")) or (detail.attributes.get("data-pid") if detail else None)
        if not sku:
            raise ParseError("no sku")

        price_box = tree.css_first(".prices.auc-pdp-price") or tree.css_first(".prices")
        sales = price_box.css_first(".sales .value") if price_box else None
        listed = price_box.css_first(".strike-through.value, .list .value") if price_box else None
        price = dec(sales.attributes.get("content")) if sales else None
        price = price or dec(offer.get("price"))
        regular = dec(listed.attributes.get("content")) if listed else None

        promo_shown = bool(tree.css_first(".auc-price__promotion--show"))
        promo_dates = text_of(tree, ".auc-price__promotion--pdp__date")
        cart_promo = text_of(tree, ".auc-promo--comarch__label--text")  # e.g. "-35% NO CARRINHO"

        snap = ProductSnapshot(
            store=self.id,
            sku=sku,
            url=url,
            name=first_str(ld.get("name")) or text_of(tree, "h1.product-name") or "",
            brand=brand_name(ld),
            ean=clean_ean(ld.get("gtin") or ld.get("gtin13") or (detail.attributes.get("data-ean") if detail else None)),
            image_url=first_str(ld.get("image")),
            price=price,
            regular_price=regular,
            on_promo=promo_shown or bool(cart_promo),
            promo_label=cart_promo,
            promo_ends=end_date(promo_dates),
            available="OutOfStock" not in str(offer.get("availability", "")),
        )
        up = parse_unit_price(text_of(tree, ".auc-measures--price-per-unit"))
        if up:
            snap.unit_price, snap.unit = up
        size = parse_quantity(snap.name)
        if (
            snap.unit_price is not None and snap.price is not None and size and size.unit == snap.unit
            and snap.unit_price == snap.price and size.amount not in (0, 1)
        ):
            # some pages show the pack's shelf price as its €/kg ("MOZZARELLA ... 100G": 1.69 "€/kg");
            # recompute it from the pack size in the name
            snap.unit_price = (snap.price / size.amount).quantize(Decimal("0.0001"))
        if SOLD_BY_KG.search(snap.name) and snap.price is not None:
            # loose produce and butcher cuts ("TOMATE RAMA KG", "PEITO DE FRANGO KG") are priced per kg;
            # the page's per-unit figure, when present, is per "un" and would hide them from €/kg comparisons
            snap.quantity, snap.unit, snap.unit_price = Decimal(1), "kg", snap.price
        snap = finish(snap, [snap.name, first_str(ld.get("description"))])
        if snap.on_promo and not snap.promo_label and snap.discount_pct:
            snap.promo_label = f"-{snap.discount_pct}%"
        return snap
