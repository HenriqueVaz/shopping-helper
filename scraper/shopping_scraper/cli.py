"""Command line entry point.

  python -m shopping_scraper index   [--store continente]      # refresh catalogue from sitemaps
  python -m shopping_scraper prices  [--store auchan] [--backfill 200]
  python -m shopping_scraper scrape  URL [--save]              # parse one page (debugging / adding a product)
  python -m shopping_scraper daemon                            # local scheduler (used by docker compose)
"""

from __future__ import annotations

import argparse
import json
import logging
import sys
from dataclasses import asdict
from datetime import timedelta

from . import db
from .http import Fetcher
from .sitemap import iter_catalogue
from .stores import STORES, Blocked, ParseError, ProductGone, store_for_url

log = logging.getLogger("shopping_scraper")


def cmd_index(args) -> int:
    conn = db.connect()
    fetcher = Fetcher(delay=args.delay)
    failed = cmd_index_conn(conn, fetcher, _stores(args.store))
    fetcher.close()
    return 1 if failed else 0


def cmd_index_conn(conn, fetcher: Fetcher, stores) -> int:
    """Refresh the catalogue of each store from its sitemaps. Returns how many stores failed."""
    failed = 0
    for store in stores:
        run = db.start_run(conn, store.id, "index")
        try:
            entries = list(iter_catalogue(store, fetcher))
            n = db.upsert_catalogue(conn, entries)
            gone = db.deactivate_missing(conn, store.id, {e.sku for e in entries}) if entries else 0
            conn.commit()
            db.finish_run(conn, run, n, 0, None)
            log.info("%s: %d products in catalogue, %d deactivated", store.id, n, gone)
        except Exception as exc:  # keep going with the other stores
            conn.rollback()
            failed += 1
            db.finish_run(conn, run, 0, 1, repr(exc)[:500])
            log.exception("%s: index failed", store.id)
    n = db.refresh_item_matches(conn)
    log.info("re-matched shopping-list items: %d matches", n)
    return failed


def cmd_prices(args) -> int:
    conn = db.connect()
    fetcher = Fetcher(delay=args.delay)
    unhealthy = run_prices(conn, fetcher, _stores(args.store), backfill=args.backfill)
    fetcher.close()
    return 1 if unhealthy else 0


MAX_BLOCKED = 5
BLOCKED_PAUSE = timedelta(hours=20)  # after a bot-check refusal, wait about a day (next daily run)


def _is_challenge(resp) -> bool:
    body = resp.text[:5000].lower()
    return "just a moment" in body or "cf-chl" in body or resp.headers.get("cf-mitigated") == "challenge"


def run_prices(conn, fetcher: Fetcher, stores, backfill: int = 0, only_new: bool = False) -> int:
    """Scrape prices for each store's tracked products. Returns how many stores were unhealthy.

    only_new: just the tracked products that were never scraped (e.g. a favourite added today).
    """
    unhealthy = 0
    for store in stores:
        if only_new:
            targets = db.tracked_unscraped(conn, store.id)
        elif store.full_catalogue:
            targets = db.tracked_products(conn, store.id)
        else:
            targets = db.all_active(conn, store.id)  # offers-only stores are small: refresh all
        if backfill:
            known = {pid for pid, _ in targets}
            targets += [t for t in db.unscraped_products(conn, store.id, backfill) if t[0] not in known]
        if only_new and not targets:
            continue
        if db.recently_blocked(conn, store.id, BLOCKED_PAUSE):
            log.info("%s: refused us with a bot check recently; not trying again yet", store.id)
            continue
        run = db.start_run(conn, store.id, "new_prices" if only_new else "prices")
        ok = errors = gone = blocked = 0
        last_error = None
        for pid, url in targets:
            try:
                resp = fetcher.get(url)
                if resp.status_code == 404:
                    raise ProductGone("404")
                if resp.status_code in (403, 429, 503) and _is_challenge(resp):
                    raise Blocked(f"HTTP {resp.status_code} bot check")
                resp.raise_for_status()
                snap = store.parse_product(resp.text, url)
                db.save_snapshot(conn, snap)
                conn.commit()
                ok += 1
                blocked = 0
            except ProductGone as exc:
                conn.rollback()
                db.deactivate(conn, pid)
                conn.commit()
                gone += 1
                log.info("%s: no longer sold (%s), marked inactive", url, exc)
            except Blocked as exc:
                conn.rollback()
                errors += 1
                blocked += 1
                last_error = f"{url}: {exc}"
                log.warning("%s", last_error)
                if blocked >= MAX_BLOCKED:
                    # don't keep knocking on a door that's closed to us
                    last_error = f"stopped after {blocked} refused requests in a row: {last_error}"[:500]
                    log.warning("%s: %s", store.id, last_error)
                    break
            except Exception as exc:
                conn.rollback()
                errors += 1
                last_error = f"{url}: {exc!r}"[:500]
                log.warning("%s", last_error)
        db.finish_run(conn, run, ok, errors, last_error)
        log.info("%s: %d prices saved, %d delisted, %d errors (of %d)", store.id, ok, gone, errors, len(targets))
        if targets and errors > len(targets) / 2:
            unhealthy += 1
        if ok or gone:
            # scraped pages add categories and sizes, which can change what matches an item
            db.refresh_item_matches(conn)
    return unhealthy


def cmd_daemon(args) -> int:
    from .schedule import run_forever

    run_forever(args)
    return 0


def cmd_scrape(args) -> int:
    store = store_for_url(args.url)
    if not store:
        print(f"unsupported URL: {args.url}", file=sys.stderr)
        return 2
    fetcher = Fetcher(delay=0)
    resp = fetcher.get(args.url)
    resp.raise_for_status()
    snap = store.parse_product(resp.text, args.url)
    print(json.dumps(asdict(snap), default=str, ensure_ascii=False, indent=2))
    if args.save:
        conn = db.connect()
        pid = db.save_snapshot(conn, snap)
        conn.commit()
        print(f"saved as product {pid}", file=sys.stderr)
    return 0


def _stores(only: str | None):
    if only:
        if only not in STORES:
            raise SystemExit(f"unknown store {only!r}; choose from {', '.join(STORES)}")
        return [STORES[only]]
    return list(STORES.values())


def main(argv: list[str] | None = None) -> int:
    p = argparse.ArgumentParser(prog="shopping_scraper")
    p.add_argument("-v", "--verbose", action="store_true")
    p.add_argument("--delay", type=float, default=1.5, help="seconds between requests (per process)")
    sub = p.add_subparsers(dest="cmd", required=True)

    s = sub.add_parser("index", help="refresh the product catalogue from store sitemaps")
    s.add_argument("--store")
    s.set_defaults(func=cmd_index)

    s = sub.add_parser("prices", help="fetch today's prices for tracked products")
    s.add_argument("--store")
    s.add_argument("--backfill", type=int, default=0, help="also scrape up to N never-scraped products per store")
    s.set_defaults(func=cmd_prices)

    s = sub.add_parser("daemon", help="stay running: daily prices, weekly catalogue, new favourites within minutes")
    s.add_argument("--hour", type=int, default=6, help="local hour (Europe/Lisbon) after which the daily run starts")
    s.add_argument("--poll", type=int, default=600, help="seconds between checks")
    s.set_defaults(func=cmd_daemon)

    s = sub.add_parser("scrape", help="parse a single product URL")
    s.add_argument("url")
    s.add_argument("--save", action="store_true")
    s.set_defaults(func=cmd_scrape)

    args = p.parse_args(argv)
    logging.basicConfig(level=logging.DEBUG if args.verbose else logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
    return args.func(args)


if __name__ == "__main__":
    sys.exit(main())
