"""Integration test against a real Postgres. Skipped unless DATABASE_URL is set."""

import os
from decimal import Decimal
from pathlib import Path

import pytest

from shopping_scraper import db
from shopping_scraper.models import CatalogueEntry
from shopping_scraper.stores import STORES

pytestmark = pytest.mark.skipif(not os.environ.get("DATABASE_URL"), reason="DATABASE_URL not set")
FIX = Path(__file__).parent / "fixtures"
MIGRATION = Path(__file__).parents[2] / "db" / "migrations" / "001_init.sql"


@pytest.fixture
def conn():
    c = db.connect()
    with c.cursor() as cur:
        cur.execute(MIGRATION.read_text())
        cur.execute("TRUNCATE products, prices, items, item_products, scrape_runs RESTART IDENTITY CASCADE")
    c.commit()
    yield c
    c.rollback()
    c.close()


def test_catalogue_then_snapshot(conn):
    url = "https://www.auchan.pt/pt/alimentacao/mercearia/bolachas-e-bolos/bolos-recheados/bolacha-cuetara-waffer-fresh-coco-150g/2479.html"
    db.upsert_catalogue(conn, [CatalogueEntry("auchan", "2479", url, "Bolacha cuetara")])
    snap = STORES["auchan"].parse_product((FIX / "auchan_promo.html").read_text(), url)
    pid = db.save_snapshot(conn, snap)
    conn.commit()
    with conn.cursor() as cur:
        cur.execute("SELECT name, ean, unit, quantity FROM products WHERE id = %s", (pid,))
        assert cur.fetchone() == ("BOLACHA CUÉTARA WAFFER FRESH CÔCO 150G", "8434165442863", "kg", Decimal("0.15"))
        cur.execute("SELECT price, regular_price, on_promo FROM latest_prices WHERE product_id = %s", (pid,))
        assert cur.fetchone() == (Decimal("0.99"), Decimal("1.69"), True)
        cur.execute("SELECT count(*) FROM products")
        assert cur.fetchone() == (1,)


def test_tracked_includes_barcode_twins(conn):
    cont = STORES["continente"].parse_product((FIX / "continente_regular.html").read_text(), "u1")
    a = db.save_snapshot(conn, cont)
    twin = STORES["auchan"].parse_product((FIX / "auchan_regular.html").read_text(), "u2")
    twin.ean = cont.ean  # pretend Auchan sells the same barcode
    b = db.save_snapshot(conn, twin)
    with conn.cursor() as cur:
        cur.execute("INSERT INTO items (user_id, name) VALUES (1, 'Leite') RETURNING id")
        (item,) = cur.fetchone()
        cur.execute("INSERT INTO item_products (item_id, product_id) VALUES (%s, %s)", (item, a))
    conn.commit()
    assert [pid for pid, _ in db.tracked_products(conn, "auchan")] == [b]
    assert [pid for pid, _ in db.tracked_products(conn, "continente")] == [a]
