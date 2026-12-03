"""Discover product URLs from each store's public sitemaps (search pages are disallowed by robots.txt)."""

from __future__ import annotations

import logging
import re
from collections.abc import Iterator

from .http import Fetcher
from .models import CatalogueEntry
from .stores.base import Store

log = logging.getLogger(__name__)
_LOC_RE = re.compile(r"<loc>\s*([^<\s]+)\s*</loc>")


def locs(xml: str) -> list[str]:
    return [u.replace("&amp;", "&") for u in _LOC_RE.findall(xml)]


def iter_catalogue(store: Store, fetcher: Fetcher) -> Iterator[CatalogueEntry]:
    index = locs(fetcher.get_text(store.sitemap_index))
    sitemaps = store.product_sitemaps(index)
    log.info("%s: %d product sitemaps", store.id, len(sitemaps))
    seen: set[str] = set()
    for sm in sitemaps:
        for url in locs(fetcher.get_text(sm)):
            entry = store.catalogue_entry(url)
            if entry and entry.sku not in seen:
                seen.add(entry.sku)
                yield entry
