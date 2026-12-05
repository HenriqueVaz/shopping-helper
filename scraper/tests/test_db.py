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
MIGRATIONS = sorted((Path(__file__).parents[2] / "db" / "migrations").glob("*.sql"))


@pytest.fixture
def conn():
    c = db.connect()
    with c.cursor() as cur:
        for m in MIGRATIONS:
            cur.execute(m.read_text())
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


class FakeResponse:
    status_code = 200

    def __init__(self, text):
        self.text = text

    def raise_for_status(self):
        pass


class FakeFetcher:
    def __init__(self, pages):
        self.pages = pages
        self.urls = []

    def get(self, url):
        self.urls.append(url)
        return FakeResponse(self.pages[url])


def test_scheduler_prices_new_favourite_right_away(conn):
    from datetime import datetime, timezone

    from shopping_scraper.schedule import tick

    url = "https://www.lidl.pt/p/gallo-azeite-subtil/p11511675"
    db.upsert_catalogue(conn, [CatalogueEntry("lidl", "11511675", url, "Gallo azeite subtil")])
    with conn.cursor() as cur:
        # pretend the catalogue and today's prices already ran
        cur.execute("INSERT INTO scrape_runs (store_id, kind, finished_at) VALUES ('lidl', 'index', now()), ('lidl', 'prices', now())")
        cur.execute("INSERT INTO items (user_id, name) VALUES (1, 'Azeite') RETURNING id")
        (item,) = cur.fetchone()
        cur.execute("INSERT INTO item_products (item_id, product_id) SELECT %s, id FROM products", (item,))
    conn.commit()

    fetcher = FakeFetcher({url: (FIX / "lidl_promo.html").read_text()})
    due = tick(conn, fetcher, hour=6, now=datetime.now(timezone.utc))
    assert due == []
    assert fetcher.urls == [url]  # only the new favourite was fetched
    with conn.cursor() as cur:
        cur.execute("SELECT price FROM latest_prices")
        assert cur.fetchone() == (Decimal("3.79"),)


def test_shopping_list_item_matches_drive_tracking(conn):
    from shopping_scraper.models import CatalogueEntry as CE

    db.upsert_catalogue(conn, [
        CE("continente", "1", "https://www.continente.pt/produto/tomate-chucha-continente-1.html", "Tomate chucha continente"),
        CE("continente", "2", "https://www.continente.pt/produto/tomate-frito-guloso-2.html", "Tomate frito guloso"),
        CE("continente", "3", "https://www.continente.pt/produto/leite-mimosa-3.html", "Leite mimosa"),
        CE("auchan", "4", "https://www.auchan.pt/pt/beleza-e-higiene/rosto/mascara-tomate/4.html", "Mascara tomate"),
    ])
    with conn.cursor() as cur:
        cur.execute("INSERT INTO items (user_id, name, query) VALUES (1, 'Tomate', 'tomate -frito')")
    conn.commit()
    assert db.refresh_item_matches(conn) == 1
    assert [url for _, url in db.tracked_products(conn, "continente")] == [
        "https://www.continente.pt/produto/tomate-chucha-continente-1.html"
    ]
    assert db.tracked_products(conn, "auchan") == []  # non-food URL is never matched
    assert len(db.tracked_unscraped(conn, "continente")) == 1
