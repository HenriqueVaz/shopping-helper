from __future__ import annotations

from dataclasses import dataclass, field
from datetime import date
from decimal import Decimal


@dataclass
class ProductSnapshot:
    """What a store's product page says right now, normalised across stores."""

    store: str
    sku: str
    url: str
    name: str
    brand: str | None = None
    ean: str | None = None
    category: str | None = None
    image_url: str | None = None
    quantity: Decimal | None = None  # pack size in `unit`
    unit: str | None = None  # 'kg' | 'l' | 'un'
    price: Decimal | None = None  # what you pay now; None when unavailable
    regular_price: Decimal | None = None  # price before discount (only when on promo)
    unit_price: Decimal | None = None  # price per kg / l / un
    on_promo: bool = False
    promo_label: str | None = None
    promo_ends: date | None = None
    available: bool = True
    extra: dict = field(default_factory=dict)

    @property
    def discount_pct(self) -> Decimal | None:
        if self.price is None or not self.regular_price or self.regular_price <= self.price:
            return None
        return ((self.regular_price - self.price) / self.regular_price * 100).quantize(Decimal("1"))


@dataclass
class CatalogueEntry:
    """A product URL found in a store sitemap (before we fetch the page)."""

    store: str
    sku: str
    url: str
    name: str  # best guess from the URL slug; replaced by the real name once scraped
