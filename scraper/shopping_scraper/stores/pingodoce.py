from __future__ import annotations

import re

from selectolax.lexbor import LexborHTMLParser as HTMLParser

from ..models import ProductSnapshot
from ..units import parse_unit_price
from .base import (
    ParseError,
    Store,
    brand_name,
    dec,
    finish,
    first_str,
    json_attr,
    json_ld_products,
    text_of,
)


class PingoDoce(Store):
    """Pingo Doce product pages carry no barcode, so matching relies on name and size."""

    id = "pingodoce"
    name = "Pingo Doce"
    base_url = "https://www.pingodoce.pt"
    sitemap_index = "https://www.pingodoce.pt/home/sitemap_index.xml"
    product_url_re = re.compile(r"pingodoce\.pt/home/produtos/(?:[^/]+/)*(?P<slug>[^/]+?)-(?P<sku>\d+)\.html")

    def parse_product(self, html: str, url: str) -> ProductSnapshot:
        tree = HTMLParser(html)
        ld = next(iter(json_ld_products(tree)), None)
        detail = tree.css_first(".product-detail.product-wrapper[data-gtm-info]") or tree.css_first(
            ".product-detail[data-pid]"
        )
        gtm = json_attr(detail, "data-gtm-info") or {}
        item = (gtm.get("items") or [{}])[0]
        if ld is None and not item:
            raise ParseError("no product data on Pingo Doce page")
        ld = ld or {}
        sku = first_str(ld.get("sku")) or first_str(item.get("item_id")) or (
            detail.attributes.get("data-pid") if detail else None
        )
        if not sku:
            raise ParseError("no sku")

        price_box = tree.css_first(".product-detail .prices") or tree.css_first(".prices")
        sales = price_box.css_first(".sales .value") if price_box else None
        listed = price_box.css_first(".strike-through .value, .list .value") if price_box else None
        price = dec(sales.attributes.get("content")) if sales else dec(item.get("price"))
        regular = dec(listed.attributes.get("content")) if listed else None

        measure = text_of(tree, ".product-unit-measure")  # "2 L | 2,17 €/L"
        snap = ProductSnapshot(
            store=self.id,
            sku=sku,
            url=first_str(ld.get("@id")) or url,
            name=first_str(ld.get("name")) or first_str(item.get("item_name")) or text_of(tree, "h1.product-name") or "",
            brand=brand_name(ld) or first_str(item.get("item_brand")),
            ean=None,
            category=" > ".join(c for c in (item.get("item_category2"), item.get("item_category")) if c) or None,
            image_url=first_str(ld.get("image")),
            price=price,
            regular_price=regular,
        )
        up = parse_unit_price(measure)
        if up:
            snap.unit_price, snap.unit = up
        size_part = measure.split("|")[0] if measure else None
        snap = finish(snap, [size_part, first_str(ld.get("description")), snap.name])
        if snap.on_promo and snap.discount_pct:
            snap.promo_label = f"-{snap.discount_pct}%"
        return snap
