"""Local scheduler for running everything on one machine (docker compose `scheduler` service).

Every `poll` seconds it checks what is due, so it catches up after the laptop was asleep:
  - catalogue index: if never done, or older than 7 days
  - daily prices:    once per Lisbon calendar day, after `hour`
  - new favourites:  products linked since the last run get a price within one poll
"""

from __future__ import annotations

import logging
import time
from datetime import datetime, timedelta
from zoneinfo import ZoneInfo

import psycopg

from . import db
from .http import Fetcher
from .stores import STORES

log = logging.getLogger(__name__)
TZ = ZoneInfo("Europe/Lisbon")
INDEX_EVERY = timedelta(days=7)


def what_is_due(now: datetime, last_index: datetime | None, last_prices: datetime | None, hour: int) -> list[str]:
    due: list[str] = []
    if last_index is None or now - last_index >= INDEX_EVERY:
        due.append("index")
    local = now.astimezone(TZ)
    if local.hour >= hour and (last_prices is None or last_prices.astimezone(TZ).date() < local.date()):
        due.append("prices")
    return due


def tick(conn: psycopg.Connection, fetcher: Fetcher, hour: int, now: datetime | None = None) -> list[str]:
    from .cli import cmd_index_conn, run_prices  # local import: cli imports this module lazily

    now = now or datetime.now(tz=TZ)
    due = what_is_due(now, db.last_run(conn, "index"), db.last_run(conn, "prices"), hour)
    stores = list(STORES.values())
    if "index" in due:
        log.info("catalogue index is due")
        cmd_index_conn(conn, fetcher, stores)
    if "prices" in due:
        log.info("daily prices are due")
        run_prices(conn, fetcher, stores)
    else:
        run_prices(conn, fetcher, stores, only_new=True)
    return due


def run_forever(args) -> None:
    fetcher = Fetcher(delay=args.delay)
    while True:
        wait = args.poll
        try:
            with db.connect() as conn:
                tick(conn, fetcher, args.hour)
        except Exception:
            # e.g. the database is still starting or the API has not applied migrations yet
            log.exception("scheduler tick failed; retrying in a minute")
            wait = min(args.poll, 60)
        time.sleep(wait)
