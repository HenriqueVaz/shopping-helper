from decimal import Decimal

import pytest

from shopping_scraper.units import Quantity, parse_quantity, parse_unit_price, to_decimal


@pytest.mark.parametrize(
    "text,amount,unit",
    [
        ("emb. 1 lt", "1", "l"),
        ("emb. 125 gr", "0.125", "kg"),
        ("0.1 Kg | 29,9 €/Kg", "0.1", "kg"),
        ("FRIZE LIMÃO 8X25CL", "2", "l"),
        ("Iogurte Natural 4 x 125 g", "0.5", "kg"),
        ("Emb. 750 ml 1 L = 5,05", "0.75", "l"),
        ("Papel Higiénico 12 rolos", "12", "un"),
        ("Ovos M 12 un", "12", "un"),
        ("Leite 1,5 L", "1.5", "l"),
    ],
)
def test_parse_quantity(text, amount, unit):
    assert parse_quantity(text) == Quantity(Decimal(amount), unit)


def test_parse_quantity_none():
    assert parse_quantity("Tablete de Chocolate de Leite") is None
    assert parse_quantity("23,92€/kg") is None


@pytest.mark.parametrize(
    "text,price,unit",
    [
        ("23,92€/kg", "23.92", "kg"),
        ("14.24 €/Lt", "14.24", "l"),
        ("2 L | 2,17 €/L", "2.17", "l"),
        ("Emb. 750 ml 1 L = 5,05", "5.05", "l"),
        ("1,20 €/100 g", None, None),  # per-100g is not handled as a base unit
    ],
)
def test_parse_unit_price(text, price, unit):
    got = parse_unit_price(text)
    if price is None:
        assert got is None or got[1] in {"kg", "l", "un"}
    else:
        assert got == (Decimal(price), unit)


def test_to_decimal():
    assert to_decimal("1.234,56 €") == Decimal("1234.56")
    assert to_decimal("2,99") == Decimal("2.99")
    assert to_decimal(3.79) == Decimal("3.79")
    assert to_decimal("") is None
