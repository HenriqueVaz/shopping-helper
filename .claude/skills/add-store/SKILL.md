---
name: add-store
description: Add a new supermarket to shopping-helper's scraper (sitemap, product-URL pattern, page parser, fixture tests, live smoke entry). Use when asked to support or scrape a new store.
---

# Add a store

Work test first, from a saved page. Never write a parser against a live site in a test.

1. **Check we may scrape it.** Read the store's `robots.txt`. We only use sitemaps and product
   pages; if product pages or sitemaps are disallowed, stop and say so (Intermarché is out for this
   reason). If the store has no online catalogue, it can only get manual prices.
2. **Register the store** in a new migration `db/migrations/NNN_<store>.sql`:
   `INSERT INTO stores (id, name, base_url, full_catalogue) VALUES (...) ON CONFLICT (id) DO NOTHING;`
   `full_catalogue = false` when the site lists only offers (like Lidl).
3. **Save fixtures** in `backend/internal/adapters/stores/testdata/<store>_regular.html` and
   `<store>_promo.html` (and `_unavailable` / `_not_found` if the store has them). Reduce each page to
   the JSON-LD, the price box and the size text, and keep the `<!-- reduced from URL on DATE -->`
   comment at the top.
4. **Write the failing tests** in `stores_test.go`: add cases to `TestParsersMatchThePythonScraper`
   (rename is fine) with every field you expect, plus a URL in `TestCatalogueEntries`.
5. **Implement** `backend/internal/adapters/stores/<store>.go` following `continente.go`: a `site`
   (id, sitemap index, URL regex with `slug` and `sku` groups) and the `app.Source` methods. Use the
   helpers in `page.go` (`jsonLDProduct`, `price`, `text`, `cleanEAN`, `setUnitPrice`) and end with
   `snap.Finish(sizeTexts...)`. Return `app.ErrProductGone` for a "not found" page served with 200.
   Add the store to `All()`.
6. **Live smoke entry**: add the store and one stable product URL to the matrix in
   `.github/workflows/live-smoke.yml`.
7. **Check by hand** once: `make build && bin/shopping scrape <url>` and
   `bin/shopping sitemaps --store <id>`.
8. Run `make lint cover`; the domain must stay at 100% and the total above the baseline.
