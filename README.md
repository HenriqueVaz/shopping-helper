# Shopping Helper

Compares daily supermarket prices in Portugal for the products you usually buy, and shows where each one is cheapest, including promotions.

| Store | What we get |
|---|---|
| Continente | Full online catalogue, price, promo, barcode (EAN) |
| Auchan | Full online catalogue, price, promo + end date, barcode |
| Pingo Doce | Full online catalogue, price, promo (no barcode on the site) |
| Lidl | Only the products on the website (current offers, ~300), with price and barcode |

Not included: Intermarché (its robots.txt disallows all crawlers), Mercadona and E.Leclerc (no online catalogue in Portugal), Minipreço (now Auchan).

## How it works

```
 store sitemaps ──► scraper (Python) ──► Postgres ◄── API (Go) ◄── web UI (HTML/JS)
 product pages  ──►   daily cron                          /api/*        /
```

1. **Catalogue index** (weekly): reads each store's public product sitemaps into `products`. Search pages are disallowed by the stores' robots.txt, so we never use them.
2. **Daily prices**: fetches only the product pages you track (products linked to your favourites, plus products with the same barcode in other stores), and Lidl's offers. One request every ~1.5 s per store.
3. **Favourites ("items")**: an item like *Leite meio-gordo 1L* links equivalent products across stores. The app suggests equivalents (same barcode first, then similar name and pack size) and you confirm them.
4. **Cheapest equivalent**: when all linked products have a price per kg / L / unit, they are compared by unit price, otherwise by shelf price. The basket view totals your favourites per store and the best mix.

## Layout

```
scraper/   Python: store parsers, sitemap indexer, CLI (python -m shopping_scraper)
backend/   Go: JSON API + serves web/
web/       Static UI (no build step)
db/        SQL migrations and demo seed data
```

## Run locally

With Docker:

```sh
docker compose up --build -d                      # Postgres + API on http://localhost:8080
docker compose run --rm scraper index --store lidl
docker compose run --rm scraper prices --store lidl
```

Or try the UI with demo data, without scraping:

```sh
psql postgres://shopping:shopping@localhost:5432/shopping -f db/seed_demo.sql
```

Without Docker: Postgres 16 with `pg_trgm` and `unaccent`, then

```sh
export DATABASE_URL=postgres://localhost/shopping
cd backend && go run ./cmd/api            # applies migrations, serves http://localhost:8080
cd scraper && pip install -e ".[dev]" && python -m shopping_scraper index
python -m shopping_scraper scrape https://www.continente.pt/produto/...html   # parse one page
```

## Tests

```sh
cd scraper && pytest                     # parsers run on saved pages in tests/fixtures
cd backend && go test ./...              # set DATABASE_URL to also run the API integration test
```

When a store changes its layout, save a fresh page into `scraper/tests/fixtures/`, fix the parser, and keep the test.

## Scheduling and hosting

`.github/workflows/scrape.yml` runs the scraper daily (05:15 UTC) and re-indexes catalogues on Mondays. It needs a `DATABASE_URL` repository secret pointing at a hosted Postgres (e.g. Neon or Supabase free tier). The API is a single container (`backend/Dockerfile`) that can run on Fly.io, Render or a small VPS. If a store blocks GitHub's IP ranges, run the same command from a home machine with cron instead.

## Good to know

- Prices are taken from the online shops without choosing a delivery area, i.e. the default online price. We assume it is national; this has not been verified against a specific postcode yet. In-store prices can differ.
- `GET /api/health` reports the last scraper run per store; the UI shows a warning when a store fails.
- Everything is scoped by user in the database; authentication is not implemented yet (single user).
