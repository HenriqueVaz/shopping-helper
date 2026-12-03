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
    json_ld_products,
    text_of,
)


class Lidl(Store):
    """Lidl Portugal has no online grocery shop; its site lists only current offers (~300 products)."""

    id = "lidl"
    name = "Lidl"
    base_url = "https://www.lidl.pt"
    sitemap_index = "https://www.lidl.pt/static/sitemap.xml"
    product_url_re = re.compile(r"lidl\.pt/p/(?P<slug>[^/]+)/p(?P<sku>\d+)")
    full_catalogue = False

    def product_sitemaps(self, sitemap_urls: list[str]) -> list[str]:
        return [u for u in sitemap_urls if "product_sitemap" in u]

    def parse_product(self, html: str, url: str) -> ProductSnapshot:
        tree = HTMLParser(html)
        ld = next(iter(json_ld_products(tree)), None)
        if ld is None:
            raise ParseError("no product JSON-LD on Lidl page")
        offer = first_offer(ld)
        sku = first_str(ld.get("sku"))
        if not sku:
            raise ParseError("no sku")

        price_box = tree.css_first(".ods-price")
        price = dec(text_of(price_box, ".ods-price__value")) if price_box else None
        price = price or dec(offer.get("price"))
        stroke = price_box.css_first(".ods-price__stroke-price s") if price_box else None
        regular = dec(stroke.text(strip=True)) if stroke else None
        badge = text_of(price_box, ".ods-price__box-content-text-el") if price_box else None
        footer = price_box.css_first(".ods-price__footer") if price_box else None
        footer_text = " ".join(footer.text(separator=" ").split()) if footer else None

        name = first_str(ld.get("name")) or text_of(tree, "h1") or ""
        brand = brand_name(ld)
        snap = ProductSnapshot(
            store=self.id,
            sku=sku,
            url=first_str(ld.get("url")) or url,
            name=f"{brand} {name}" if brand and brand.lower() not in name.lower() else name,
            brand=brand,
            ean=clean_ean(ld.get("gtin13") or ld.get("gtin")),
            image_url=first_str(ld.get("image")),
            price=price,
            regular_price=regular,
            on_promo=bool(badge) or regular is not None,
            promo_label=badge,
        )
        up = parse_unit_price(footer_text)
        if up:
            snap.unit_price, snap.unit = up
        return finish(snap, [footer_text, name])
