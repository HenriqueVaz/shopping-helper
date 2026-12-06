from __future__ import annotations

import html as html_lib
import json
import re
from abc import ABC, abstractmethod
from datetime import date
from decimal import Decimal

from selectolax.lexbor import LexborHTMLParser as HTMLParser, LexborNode as Node

from ..models import CatalogueEntry, ProductSnapshot
from ..units import compute_unit_price, parse_quantity, to_decimal


class ParseError(Exception):
    """The page did not contain the data we expected (layout change, block page...)."""


class ProductGone(ParseError):
    """The store no longer sells this product (404, or a "not found" page served with 200)."""


class Blocked(Exception):
    """The store refused the request with a bot check (e.g. a 403 challenge page)."""


class Store(ABC):
    id: str
    name: str
    base_url: str
    sitemap_index: str
    # regex over a product URL; group 'sku' is the store's product id
    product_url_re: re.Pattern[str]
    # True when the store only publishes some products (e.g. Lidl's weekly offers)
    full_catalogue: bool = True

    @abstractmethod
    def parse_product(self, html: str, url: str) -> ProductSnapshot: ...

    def product_sitemaps(self, sitemap_urls: list[str]) -> list[str]:
        return [u for u in sitemap_urls if "product" in u]

    def catalogue_entry(self, url: str) -> CatalogueEntry | None:
        m = self.product_url_re.search(url)
        if not m:
            return None
        return CatalogueEntry(self.id, m.group("sku"), url, name_from_slug(m.group("slug")))


# ---------- helpers shared by the store parsers ----------


def json_ld_products(tree: HTMLParser) -> list[dict]:
    out: list[dict] = []
    for node in tree.css('script[type="application/ld+json"]'):
        try:
            data = json.loads(node.text(strip=False))
        except json.JSONDecodeError:
            continue
        for obj in data if isinstance(data, list) else [data]:
            if isinstance(obj, dict) and obj.get("@type") == "Product":
                out.append(obj)
    return out


def json_attr(node: Node | None, attr: str) -> dict | None:
    """Read a JSON object stored in an HTML attribute (selectolax already unescapes &quot;)."""
    if node is None:
        return None
    raw = node.attributes.get(attr)
    if not raw:
        return None
    try:
        return json.loads(raw)
    except json.JSONDecodeError:
        try:
            return json.loads(html_lib.unescape(raw))
        except json.JSONDecodeError:
            return None


def text_of(tree: HTMLParser, selector: str) -> str | None:
    node = tree.css_first(selector)
    if node is None:
        return None
    t = " ".join(node.text(separator=" ").split())
    return t or None


def first_offer(product: dict) -> dict:
    offers = product.get("offers") or {}
    if isinstance(offers, list):
        offers = offers[0] if offers else {}
    return offers if isinstance(offers, dict) else {}


def first_str(value) -> str | None:
    if isinstance(value, list):
        value = value[0] if value else None
    if value is None:
        return None
    s = str(value).strip()
    return s or None


def brand_name(product: dict) -> str | None:
    b = product.get("brand")
    if isinstance(b, dict):
        return first_str(b.get("name"))
    return first_str(b)


def clean_ean(value) -> str | None:
    s = first_str(value)
    if not s:
        return None
    digits = re.sub(r"\D", "", s)
    return digits if len(digits) in (8, 12, 13, 14) else None


def name_from_slug(slug: str) -> str:
    words = slug.replace("-", " ").strip()
    return words[:1].upper() + words[1:]


_DATE_RANGE_RE = re.compile(r"(\d{1,2})/(\d{1,2})/(\d{4})\s*$")


def end_date(text: str | None) -> date | None:
    """'de 26/11/2026 a 2/12/2026' -> date(2026, 12, 2)."""
    if not text:
        return None
    m = _DATE_RANGE_RE.search(text.strip())
    if not m:
        return None
    d, mth, y = (int(x) for x in m.groups())
    try:
        return date(y, mth, d)
    except ValueError:
        return None


def finish(snap: ProductSnapshot, size_texts: list[str | None]) -> ProductSnapshot:
    """Fill quantity/unit and unit price from whatever text we have, and sanity-check prices."""
    shown_unit = snap.unit if snap.unit_price is not None else None
    if snap.quantity is None:
        for t in size_texts:
            q = parse_quantity(t)
            if q:
                snap.quantity, snap.unit = q.amount, q.unit
                break
    if shown_unit and snap.unit != shown_unit:
        # the page's figure is per another unit (e.g. "1.69 €/un" for a 100 g pack): it can't be a
        # price per kg / l, so work it out from the pack size instead
        snap.unit_price = None
    if snap.unit_price is None and snap.quantity is not None:
        snap.unit_price = compute_unit_price(snap.price, parse_quantity(f"{snap.quantity} {snap.unit}"))
    if snap.price is not None and snap.price <= 0:
        snap.price, snap.available = None, False
    if snap.price is None:
        snap.available = False
        snap.unit_price = None
    if snap.regular_price is not None and snap.price is not None and snap.regular_price > snap.price:
        snap.on_promo = True
    else:
        snap.regular_price = None
    return snap


def dec(value) -> Decimal | None:
    return to_decimal(value)
