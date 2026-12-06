from __future__ import annotations

import os
from collections.abc import Iterable

import psycopg

from .models import CatalogueEntry, ProductSnapshot


def connect(url: str | None = None) -> psycopg.Connection:
    return psycopg.connect(url or os.environ["DATABASE_URL"], autocommit=False)


def upsert_catalogue(conn: psycopg.Connection, entries: Iterable[CatalogueEntry]) -> int:
    """Insert newly discovered products and refresh last_seen; keeps real names from earlier scrapes."""
    rows = [(e.store, e.sku, e.url, e.name) for e in entries]
    if not rows:
        return 0
    with conn.cursor() as cur:
        cur.executemany(
            """
            INSERT INTO products (store_id, store_sku, url, name)
            VALUES (%s, %s, %s, %s)
            ON CONFLICT (store_id, store_sku) DO UPDATE
               SET url = EXCLUDED.url, last_seen = now(), active = true
            """,
            rows,
        )
    return len(rows)


def deactivate_missing(conn: psycopg.Connection, store: str, seen_skus: set[str]) -> int:
    with conn.cursor() as cur:
        cur.execute(
            "UPDATE products SET active = false WHERE store_id = %s AND active AND NOT manual AND NOT (store_sku = ANY(%s))",
            (store, list(seen_skus)),
        )
        return cur.rowcount


def save_snapshot(conn: psycopg.Connection, s: ProductSnapshot) -> int:
    with conn.cursor() as cur:
        cur.execute(
            """
            INSERT INTO products (store_id, store_sku, url, name, brand, ean, category, image_url,
                                  quantity, unit, last_scraped)
            VALUES (%(store)s, %(sku)s, %(url)s, %(name)s, %(brand)s, %(ean)s, %(category)s, %(image_url)s,
                    %(quantity)s, %(unit)s, now())
            ON CONFLICT (store_id, store_sku) DO UPDATE SET
                url = EXCLUDED.url, name = EXCLUDED.name,
                brand = COALESCE(EXCLUDED.brand, products.brand),
                ean = COALESCE(EXCLUDED.ean, products.ean),
                category = COALESCE(EXCLUDED.category, products.category),
                image_url = COALESCE(EXCLUDED.image_url, products.image_url),
                quantity = COALESCE(EXCLUDED.quantity, products.quantity),
                unit = COALESCE(EXCLUDED.unit, products.unit),
                last_scraped = now(), last_seen = now(), active = true
            RETURNING id
            """,
            {
                "store": s.store, "sku": s.sku, "url": s.url, "name": s.name, "brand": s.brand,
                "ean": s.ean, "category": s.category, "image_url": s.image_url,
                "quantity": s.quantity, "unit": s.unit,
            },
        )
        (product_id,) = cur.fetchone()
        cur.execute(
            """
            INSERT INTO prices (product_id, price, regular_price, unit_price, unit,
                                on_promo, promo_label, promo_ends, available)
            VALUES (%s, %s, %s, %s, %s, %s, %s, %s, %s)
            """,
            (product_id, s.price, s.regular_price, s.unit_price, s.unit,
             s.on_promo, s.promo_label, s.promo_ends, s.available),
        )
    return product_id


def tracked_products(conn: psycopg.Connection, store: str) -> list[tuple[int, str]]:
    """Products to refresh daily: every product matched to a shopping-list item, plus barcode twins."""
    with conn.cursor() as cur:
        cur.execute(
            """
            WITH linked AS (
                SELECT p.* FROM products p JOIN item_matches m ON m.product_id = p.id
                UNION
                SELECT p.* FROM products p JOIN item_products ip ON ip.product_id = p.id
            )
            SELECT DISTINCT p.id, p.url FROM products p
            WHERE p.store_id = %s AND p.active AND NOT p.manual AND (
                p.id IN (SELECT id FROM linked)
                OR (p.ean IS NOT NULL AND p.ean IN (SELECT ean FROM linked WHERE ean IS NOT NULL))
            )
            ORDER BY p.id
            """,
            (store,),
        )
        return cur.fetchall()


def unscraped_products(conn: psycopg.Connection, store: str, limit: int) -> list[tuple[int, str]]:
    with conn.cursor() as cur:
        cur.execute(
            "SELECT id, url FROM products WHERE store_id = %s AND active AND NOT manual AND last_scraped IS NULL ORDER BY id LIMIT %s",
            (store, limit),
        )
        return cur.fetchall()


def all_active(conn: psycopg.Connection, store: str) -> list[tuple[int, str]]:
    with conn.cursor() as cur:
        cur.execute("SELECT id, url FROM products WHERE store_id = %s AND active AND NOT manual ORDER BY id", (store,))
        return cur.fetchall()


def deactivate(conn: psycopg.Connection, product_id: int) -> None:
    """The store no longer sells it: hide it from matching (the next index re-activates it if it returns)."""
    with conn.cursor() as cur:
        cur.execute("UPDATE products SET active = false, last_scraped = now() WHERE id = %s", (product_id,))


def start_run(conn: psycopg.Connection, store: str, kind: str) -> int:
    with conn.cursor() as cur:
        cur.execute("INSERT INTO scrape_runs (store_id, kind) VALUES (%s, %s) RETURNING id", (store, kind))
        (run_id,) = cur.fetchone()
    conn.commit()
    return run_id


def finish_run(conn: psycopg.Connection, run_id: int, ok: int, errors: int, last_error: str | None) -> None:
    with conn.cursor() as cur:
        cur.execute(
            "UPDATE scrape_runs SET finished_at = now(), ok_count = %s, error_count = %s, last_error = %s WHERE id = %s",
            (ok, errors, last_error, run_id),
        )
    conn.commit()


def tracked_unscraped(conn: psycopg.Connection, store: str) -> list[tuple[int, str]]:
    """Products matched to a shopping-list item that have never been scraped (e.g. an item added today)."""
    with conn.cursor() as cur:
        cur.execute(
            """
            SELECT DISTINCT p.id, p.url FROM products p
            WHERE p.store_id = %s AND p.active AND NOT p.manual AND p.last_scraped IS NULL
              AND (p.id IN (SELECT product_id FROM item_matches) OR p.id IN (SELECT product_id FROM item_products))
            ORDER BY p.id
            """,
            (store,),
        )
        return cur.fetchall()


def last_run(conn: psycopg.Connection, kind: str):
    """Start time of the most recent finished run of this kind, across stores (None if never)."""
    with conn.cursor() as cur:
        cur.execute("SELECT max(started_at) FROM scrape_runs WHERE kind = %s AND finished_at IS NOT NULL", (kind,))
        (ts,) = cur.fetchone()
    conn.commit()
    return ts


def recently_blocked(conn: psycopg.Connection, store: str, within) -> bool:
    """Did this store's latest price run stop on a bot check less than `within` ago?"""
    with conn.cursor() as cur:
        cur.execute(
            """
            SELECT last_error LIKE 'stopped after%%' AND started_at > now() - %s
            FROM scrape_runs WHERE store_id = %s AND kind IN ('prices', 'new_prices') AND finished_at IS NOT NULL
            ORDER BY started_at DESC LIMIT 1
            """,
            (within, store),
        )
        row = cur.fetchone()
    conn.commit()
    return bool(row and row[0])


def catalogue_size(conn: psycopg.Connection) -> int:
    with conn.cursor() as cur:
        cur.execute("SELECT count(*) FROM products")
        (n,) = cur.fetchone()
    conn.commit()
    return n


def refresh_item_matches(conn: psycopg.Connection) -> int:
    """Re-match every shopping-list item against the (possibly changed) catalogue."""
    with conn.cursor() as cur:
        cur.execute("SELECT refresh_all_item_matches()")
        (n,) = cur.fetchone()
    conn.commit()
    return n
