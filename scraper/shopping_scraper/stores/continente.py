from __future__ import annotations

import re

from selectolax.lexbor import LexborHTMLParser as HTMLParser

from ..models import ProductSnapshot
from ..units import parse_unit_price
from .base import (
    ParseError,
    Store,
    brand_name,
    clean_ean,
    dec,
    finish,
    first_offer,
    first_str,
    json_attr,
    json_ld_products,
    text_of,
)


class Continente(Store):
    id = "continente"
    name = "Continente"
    base_url = "https://www.continente.pt"
    sitemap_index = "https://www.continente.pt/sitemap_index.xml"
    product_url_re = re.compile(r"continente\.pt/produto/(?P<slug>[^/]+?)-(?P<sku>\d+)\.html")

    def parse_product(self, html: str, url: str) -> ProductSnapshot:
        tree = HTMLParser(html)
        ld = next(iter(json_ld_products(tree)), None)
        detail = tree.css_first("[data-product-detail-impression]")
        impression = json_attr(detail, "data-product-detail-impression") or {}
        item = (impression.get("items") or [{}])[0]
        if ld is None and not item:
            raise ParseError("no product data on Continente page")
        ld = ld or {}
        offer = first_offer(ld)

        sku = first_str(ld.get("sku")) or first_str(item.get("item_id")) or (
            detail.attributes.get("data-pid") if detail else None
        )
        if not sku:
            raise ParseError("no sku")

        price = dec(offer.get("price")) or dec(item.get("price"))
        regular = dec(item.get("pre_discount_price"))
        unit_text = text_of(tree, ".ct-pdp--unit")
        secondary = text_of(tree, ".pwc-tile--price-secondary")
        snap = ProductSnapshot(
            store=self.id,
            sku=sku,
            url=first_str(offer.get("url")) or url,
            name=first_str(ld.get("name")) or first_str(item.get("item_name")) or text_of(tree, "h1") or "",
            brand=brand_name(ld) or first_str(item.get("item_brand")),
            ean=clean_ean(ld.get("gtin13") or ld.get("gtin")),
            category=" > ".join(
                c for c in (item.get(k) for k in ("item_category2", "item_category3", "item_category4")) if c
            )
            or None,
            image_url=first_str(ld.get("image")),
            price=price,
            regular_price=regular,
            available="OutOfStock" not in str(offer.get("availability", "")),
        )
        up = parse_unit_price(secondary)
        if up:
            snap.unit_price, snap.unit = up
        if snap.regular_price and snap.price and snap.regular_price > snap.price:
            snap.promo_label = f"-{snap.discount_pct}%"
        return finish(snap, [unit_text, snap.name])
