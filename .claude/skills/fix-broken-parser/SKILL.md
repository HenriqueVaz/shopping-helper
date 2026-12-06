---
name: fix-broken-parser
description: Repair a shopping-helper store parser after the store changed its page layout, the live smoke test failed, or prices stopped updating. Use when a store's scrape returns errors or wrong values.
---

# Fix a broken parser

1. **Confirm what broke.** Look at the failing live smoke run, `GET /api/health` (last error per
   store) or `docker compose logs scheduler`. Reproduce with
   `make build && bin/shopping -v scrape <product url>`.
   - HTTP 403/429 with a bot check ("blocked") is not a parser bug. Do not work around it with other
     user agents, proxies or faster retries; report it.
   - HTTP 404 or a "not found" page means the product is gone; that is handled already.
2. **Save the new page** as a fixture in `backend/internal/adapters/stores/testdata/`
   (for example `continente_promo_2027.html`), reduced to the JSON-LD, price box and size text, with
   the `<!-- reduced from URL on DATE -->` comment. Keep the old fixtures: the parser should usually
   handle both layouts while the store rolls out its change.
3. **Write the failing test first** in `stores_test.go` with the values the page shows (price,
   regular price, unit price, size, promo label).
4. **Fix the parser** in `<store>.go` with the smallest change: a new selector as a fallback, or a
   new JSON field. Shared rules (units, unit price, promo detection) live in `internal/domain`; change
   them there only if every store needs it, with a unit test.
5. Run `make lint cover`, then check the live page once more with `bin/shopping scrape <url>`.
