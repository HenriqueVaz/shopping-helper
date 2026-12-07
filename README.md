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
 store sitemaps ──► shopping daemon ──► Postgres ◄── shopping serve ◄── web UI (HTML/JS)
 product pages  ──►  (scheduler)                            /api/*           /
```

1. **Catalogue index** (weekly): reads each store's public product sitemaps into `products`. Search pages are disallowed by the stores' robots.txt, so we never use them.
2. **Daily prices**: fetches only the product pages you track (products linked to your favourites, plus products with the same barcode in other stores), and Lidl's offers. One request every ~1.5 s per store.
3. **Favourites ("items")**: an item like *Leite meio-gordo 1L* links equivalent products across stores. The app suggests equivalents (same barcode first, then similar name and pack size) and you confirm them.
4. **Cheapest equivalent**: when all linked products have a price per kg / L / unit, they are compared by unit price, otherwise by shelf price. The basket view totals your favourites per store and the best mix.

## Layout

```
backend/   Go: one binary, `shopping`, for the JSON API (serve) and the scraper (daemon, index, prices, scrape)
web/       Static UI (no build step)
db/        SQL migrations and demo seed data
```

The Go code follows four layers (domain, application, adapters, delivery); see
[backend/CLAUDE.md](backend/CLAUDE.md) for the package map.

## Run it (everything local)

Needs [Docker Desktop](https://www.docker.com/products/docker-desktop/).

```sh
docker compose up -d --build        # Postgres + API + scheduler
open http://localhost:8080
```

The `scheduler` container does the scraping on its own:

- on first start it indexes each store's catalogue (a few minutes), then weekly;
- once a day after 06:00 Lisbon it fetches prices for your favourites (and Lidl's offers);
- a product you link to a favourite gets its first price within ~10 minutes.

It checks every 10 minutes, so if the laptop was asleep at 06:00 it catches up when it wakes. Data lives in the `pgdata` Docker volume. Ports are bound to localhost only.

Useful commands:

```sh
docker compose logs -f scheduler                         # what the scraper is doing
docker compose run --rm scraper prices --store lidl      # run a scrape by hand
docker compose run --rm scraper scrape https://www.lidl.pt/p/gallo-azeite-subtil/p11511675   # parse one page
docker compose exec db psql -U shopping                  # look at the data
psql postgres://shopping:shopping@localhost:5432/shopping -f db/seed_demo.sql   # demo data (wipes everything)
```

Without Docker: Postgres 16 with `pg_trgm` and `unaccent`, then

```sh
export DATABASE_URL=postgres://localhost/shopping
make build                                # bin/shopping
bin/shopping serve                        # applies migrations, serves http://localhost:8080
bin/shopping daemon                       # scheduler: weekly catalogue, daily prices
bin/shopping scrape https://www.continente.pt/produto/...html   # parse one page (add --save to store it)
```

## Tests

```sh
make test     # parsers run on saved pages; set DATABASE_URL to also run the Postgres integration tests
make lint     # golangci-lint, including the layer rules
make cover    # coverage gates: domain 100%, total 90%, never below .coverage-baseline.json
```

When a store changes its layout, save a fresh page into `backend/internal/adapters/stores/testdata/`, fix the parser, and keep the test.

## Scheduling and hosting

Today everything runs on one machine with docker compose (see above). `.github/workflows/live-smoke.yml` checks weekly, from GitHub's servers, that each store still parses. `.github/workflows/scrape.yml` is manual-only and is there for a later move to a hosted Postgres: add a `DATABASE_URL` secret and restore its schedule.

## Good to know

- Prices are taken from the online shops without choosing a delivery area, i.e. the default online price. We assume it is national; this has not been verified against a specific postcode yet. In-store prices can differ.
- `GET /api/health` reports the last scraper run per store; the UI shows a warning when a store fails.
- Everything is scoped by user in the database; authentication is not implemented yet (single user).
