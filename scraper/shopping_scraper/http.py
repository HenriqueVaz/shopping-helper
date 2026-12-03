"""A polite HTTP client: honest user agent, one request at a time per store, retries with backoff."""

from __future__ import annotations

import gzip
import logging
import os
import random
import time

import httpx

log = logging.getLogger(__name__)

USER_AGENT = os.environ.get(
    "SCRAPER_USER_AGENT",
    "Mozilla/5.0 (compatible; shopping-helper/0.1; personal price comparison)",
)


class Fetcher:
    def __init__(self, delay: float = 1.5, timeout: float = 30.0, retries: int = 3):
        self.delay = delay
        self.retries = retries
        self._last: float = 0.0
        self.client = httpx.Client(
            headers={
                "User-Agent": USER_AGENT,
                "Accept-Language": "pt-PT,pt;q=0.9",
                "Accept": "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
            },
            timeout=timeout,
            follow_redirects=True,
            http2=False,
        )

    def get(self, url: str) -> httpx.Response:
        last_exc: Exception | None = None
        for attempt in range(self.retries):
            wait = self.delay - (time.monotonic() - self._last)
            if wait > 0:
                time.sleep(wait + random.uniform(0, self.delay / 2))
            self._last = time.monotonic()
            try:
                r = self.client.get(url)
            except httpx.HTTPError as exc:
                last_exc = exc
                log.warning("GET %s failed (%s), attempt %d", url, exc, attempt + 1)
            else:
                if r.status_code in (429, 500, 502, 503, 504):
                    log.warning("GET %s -> %d, attempt %d", url, r.status_code, attempt + 1)
                    last_exc = httpx.HTTPStatusError(f"{r.status_code}", request=r.request, response=r)
                else:
                    return r
            time.sleep(2 ** attempt * 5)
        assert last_exc is not None
        raise last_exc

    def get_text(self, url: str) -> str:
        r = self.get(url)
        r.raise_for_status()
        if url.endswith(".gz") and r.content[:2] == b"\x1f\x8b":
            return gzip.decompress(r.content).decode("utf-8")
        return r.text

    def close(self) -> None:
        self.client.close()
