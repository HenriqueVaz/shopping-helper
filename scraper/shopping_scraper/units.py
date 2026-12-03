"""Parse pack sizes and unit prices from Portuguese supermarket text.

Everything is normalised to one of three units:
  kg  (weights: kg, g, gr, mg)
  l   (volumes: l, lt, cl, ml, dl)
  un  (pieces: un, unid, rolos, ...)
"""

from __future__ import annotations

import re
from dataclasses import dataclass
from decimal import ROUND_HALF_UP, Decimal, InvalidOperation

_FACTORS: dict[str, tuple[str, Decimal]] = {
    "kg": ("kg", Decimal(1)),
    "kgs": ("kg", Decimal(1)),
    "g": ("kg", Decimal("0.001")),
    "gr": ("kg", Decimal("0.001")),
    "grs": ("kg", Decimal("0.001")),
    "mg": ("kg", Decimal("0.000001")),
    "l": ("l", Decimal(1)),
    "lt": ("l", Decimal(1)),
    "lts": ("l", Decimal(1)),
    "litro": ("l", Decimal(1)),
    "litros": ("l", Decimal(1)),
    "dl": ("l", Decimal("0.1")),
    "cl": ("l", Decimal("0.01")),
    "ml": ("l", Decimal("0.001")),
    "un": ("un", Decimal(1)),
    "und": ("un", Decimal(1)),
    "unid": ("un", Decimal(1)),
    "unids": ("un", Decimal(1)),
    "uni": ("un", Decimal(1)),
    "unidades": ("un", Decimal(1)),
    "rolos": ("un", Decimal(1)),
    "doses": ("un", Decimal(1)),
    "saquetas": ("un", Decimal(1)),
}

_UNIT_ALT = "|".join(sorted(_FACTORS, key=len, reverse=True))
_NUM = r"\d+(?:[.,]\d+)?"

# "8x25cl", "8 x 25 cl", "4 x 125 g"
_MULTI_RE = re.compile(rf"(\d+)\s*[x×]\s*({_NUM})\s*({_UNIT_ALT})\b", re.I)
# "1 lt", "125 gr", "0.1 Kg", "750ml"
_SIMPLE_RE = re.compile(rf"({_NUM})\s*({_UNIT_ALT})\b", re.I)
# "23,92€/kg", "14.24 €/Lt", "29,9 €/Kg", "2,17 €/L"
_UNIT_PRICE_RE = re.compile(rf"({_NUM})\s*€\s*/\s*({_UNIT_ALT})\b", re.I)
# "1 L = 5,05", "1 kg = 12,40"
_LIDL_UNIT_PRICE_RE = re.compile(rf"({_NUM})?\s*({_UNIT_ALT})\s*=\s*({_NUM})", re.I)


@dataclass(frozen=True)
class Quantity:
    amount: Decimal
    unit: str  # 'kg' | 'l' | 'un'


def to_decimal(text: str | float | int | None) -> Decimal | None:
    """Parse '2,99', '2.99', '1.234,56', 2.99 into a Decimal."""
    if text is None:
        return None
    if isinstance(text, (int, float)):
        return Decimal(str(text))
    s = text.strip().replace("€", "").replace("\xa0", "").replace(" ", "")
    if not s:
        return None
    if "," in s and "." in s:
        # assume '.' thousands, ',' decimal
        s = s.replace(".", "").replace(",", ".")
    else:
        s = s.replace(",", ".")
    try:
        return Decimal(s)
    except InvalidOperation:
        return None


def parse_quantity(text: str | None) -> Quantity | None:
    """Find the pack size in a free-text string. Multipacks are multiplied out."""
    if not text:
        return None
    m = _MULTI_RE.search(text)
    if m:
        count, amount, unit = m.groups()
        base, factor = _FACTORS[unit.lower()]
        value = to_decimal(amount)
        if value is not None:
            return Quantity(_norm(Decimal(count) * value * factor), base)
    for m in _SIMPLE_RE.finditer(text):
        amount, unit = m.groups()
        # skip the denominator of a unit price like "€/kg"
        prefix = text[: m.start()].rstrip()
        if prefix.endswith("€/") or prefix.endswith("/"):
            continue
        base, factor = _FACTORS[unit.lower()]
        value = to_decimal(amount)
        if value is None or value == 0:
            continue
        return Quantity(_norm(value * factor), base)
    return None


def parse_unit_price(text: str | None) -> tuple[Decimal, str] | None:
    """Parse a store-provided unit price into (price per base unit, base unit)."""
    if not text:
        return None
    m = _UNIT_PRICE_RE.search(text)
    if m:
        price, unit = m.groups()
        base, factor = _FACTORS[unit.lower()]
        value = to_decimal(price)
        if value is not None:
            return _money4(value / factor), base
    m = _LIDL_UNIT_PRICE_RE.search(text)
    if m:
        amount, unit, price = m.groups()
        base, factor = _FACTORS[unit.lower()]
        qty = (to_decimal(amount) or Decimal(1)) * factor
        value = to_decimal(price)
        if value is not None and qty:
            return _money4(value / qty), base
    return None


def compute_unit_price(price: Decimal | None, qty: Quantity | None) -> Decimal | None:
    if price is None or qty is None or qty.amount == 0:
        return None
    return _money4(price / qty.amount)


def _norm(d: Decimal) -> Decimal:
    return d.normalize() if d == d.to_integral() else d.quantize(Decimal("0.0001")).normalize()


def _money4(d: Decimal) -> Decimal:
    return d.quantize(Decimal("0.0001"), rounding=ROUND_HALF_UP)
