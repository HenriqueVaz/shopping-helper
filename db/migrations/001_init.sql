-- Initial schema for shopping-helper.
-- Applied by the Go API on startup (see backend/internal/store/migrate.go)
-- and usable directly with: psql "$DATABASE_URL" -f db/migrations/001_init.sql

CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS unaccent;

-- Immutable wrapper so unaccent can be used in indexes.
CREATE OR REPLACE FUNCTION norm_text(t text) RETURNS text
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS
$$ SELECT lower(public.unaccent('public.unaccent'::regdictionary, coalesce(t, ''))) $$;

CREATE TABLE IF NOT EXISTS stores (
    id          text PRIMARY KEY,            -- 'continente', 'pingodoce', 'auchan', 'lidl'
    name        text NOT NULL,
    base_url    text NOT NULL,
    full_catalogue boolean NOT NULL DEFAULT true  -- false: only offers are published (Lidl)
);

INSERT INTO stores (id, name, base_url, full_catalogue) VALUES
    ('continente', 'Continente', 'https://www.continente.pt', true),
    ('pingodoce',  'Pingo Doce', 'https://www.pingodoce.pt',  true),
    ('auchan',     'Auchan',     'https://www.auchan.pt',     true),
    ('lidl',       'Lidl',       'https://www.lidl.pt',       false)
ON CONFLICT (id) DO NOTHING;

-- One row per product page at a store.
CREATE TABLE IF NOT EXISTS products (
    id           bigserial PRIMARY KEY,
    store_id     text NOT NULL REFERENCES stores(id),
    store_sku    text NOT NULL,
    url          text NOT NULL,
    name         text NOT NULL,
    brand        text,
    ean          text,
    category     text,
    image_url    text,
    quantity     numeric(12,4),             -- pack size expressed in `unit`
    unit         text CHECK (unit IN ('kg', 'l', 'un')),
    first_seen   timestamptz NOT NULL DEFAULT now(),
    last_seen    timestamptz NOT NULL DEFAULT now(),
    last_scraped timestamptz,
    active       boolean NOT NULL DEFAULT true,
    UNIQUE (store_id, store_sku)
);
CREATE INDEX IF NOT EXISTS products_ean_idx ON products (ean) WHERE ean IS NOT NULL;
CREATE INDEX IF NOT EXISTS products_name_trgm_idx ON products USING gin (norm_text(name) gin_trgm_ops);

-- Price observations; one per product per scrape.
CREATE TABLE IF NOT EXISTS prices (
    id            bigserial PRIMARY KEY,
    product_id    bigint NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    scraped_at    timestamptz NOT NULL DEFAULT now(),
    price         numeric(10,2),             -- price paid now (NULL when unavailable)
    regular_price numeric(10,2),             -- price before discount, when on promotion
    unit_price    numeric(12,4),             -- price per kg / l / un
    unit          text CHECK (unit IN ('kg', 'l', 'un')),
    on_promo      boolean NOT NULL DEFAULT false,
    promo_label   text,
    promo_ends    date,
    available     boolean NOT NULL DEFAULT true
);
CREATE INDEX IF NOT EXISTS prices_product_time_idx ON prices (product_id, scraped_at DESC);

CREATE OR REPLACE VIEW latest_prices AS
SELECT DISTINCT ON (product_id) *
FROM prices
ORDER BY product_id, scraped_at DESC;

-- Users: single user for now, but every preference is scoped by user.
CREATE TABLE IF NOT EXISTS users (
    id          bigserial PRIMARY KEY,
    email       text UNIQUE,
    name        text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);
INSERT INTO users (id, name) VALUES (1, 'default') ON CONFLICT (id) DO NOTHING;
SELECT setval('users_id_seq', GREATEST((SELECT max(id) FROM users), 1));

-- A favourite is an "item": something the user buys (e.g. "Leite meio-gordo 1L"),
-- linked to one or more equivalent products across stores.
CREATE TABLE IF NOT EXISTS items (
    id          bigserial PRIMARY KEY,
    user_id     bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name        text NOT NULL,
    preference  text NOT NULL DEFAULT 'usual' CHECK (preference IN ('usual', 'liked', 'preferred')),
    quantity    integer NOT NULL DEFAULT 1 CHECK (quantity > 0),  -- units per shop, for basket totals
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS items_user_idx ON items (user_id);

CREATE TABLE IF NOT EXISTS item_products (
    item_id     bigint NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    product_id  bigint NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    added_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (item_id, product_id)
);
CREATE INDEX IF NOT EXISTS item_products_product_idx ON item_products (product_id);

-- One row per scraper run per store, for the health check.
CREATE TABLE IF NOT EXISTS scrape_runs (
    id          bigserial PRIMARY KEY,
    store_id    text NOT NULL REFERENCES stores(id),
    kind        text NOT NULL CHECK (kind IN ('index', 'prices')),
    started_at  timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    ok_count    integer NOT NULL DEFAULT 0,
    error_count integer NOT NULL DEFAULT 0,
    last_error  text
);
CREATE INDEX IF NOT EXISTS scrape_runs_store_idx ON scrape_runs (store_id, started_at DESC);
