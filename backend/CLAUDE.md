# backend/

Go module `github.com/HenriqueVaz/shopping-helper/backend`, one binary (`cmd/shopping`), four layers
enforced by depguard in `.golangci.yml`:

| Package | Layer | Holds |
|---|---|---|
| `internal/domain` | domain | Product, Item, Comparison, Basket, ProductSnapshot, `Decimal`; pure rules: cheapest offer, validation, units and unit prices, price sanity (`Finish`), when jobs are due, scraper health. Std lib only, no JSON tags |
| `internal/app` | application | `Shopping` (API use cases) and `Scraper` (index, prices, tick) plus their ports: `Catalogue`, `Items`, `ScrapeStore`, `Fetcher`, `Source` |
| `internal/adapters/postgres` | adapter | The only SQL. Implements `Catalogue`, `Items`, `ScrapeStore`; runs migrations |
| `internal/adapters/stores` | adapter | One `Source` per supermarket: sitemap, product-URL pattern, page parser. Saved pages in `testdata/` |
| `internal/adapters/web` | adapter | The polite HTTP `Fetcher`: delay, retries, 404 → gone, bot check → blocked |
| `internal/httpapi` | delivery | Routes, handlers and JSON DTOs (`dto.go` is the contract with `web/app.js`) |
| `internal/cli` | delivery + composition root | Commands `serve`, `daemon`, `index`, `prices`, `scrape`, `migrate`, `sitemaps` |

Testing:

- Domain and use cases: plain unit tests; `Shopping` runs on the fakes in `internal/app/apptest`,
  `Scraper` on the fakes in `scrape_test.go`.
- Parsers: `stores_test.go` on saved pages. The expected values were produced by the old Python
  scraper, so a change there is a behaviour change.
- Postgres: `internal/adapters/postgres` tests, including the scraper end to end with real parsers.
  `pgtest.DB(t)` / `pgtest.NewURL(t)` give each test its own migrated database.
- CLI: `cli_test.go` runs real commands against Postgres with an in-memory HTTP transport.
- `make cover` fails below 100% domain, 90% total, or the `.coverage-baseline.json` ratchet.
