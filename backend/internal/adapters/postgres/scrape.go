package postgres

import (
	"context"
	"time"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
	"github.com/jackc/pgx/v5"
)

var _ app.ScrapeStore = (*DB)(nil)

// numeric passes a decimal as text, so Postgres stores it exactly.
func numeric(d *domain.Decimal) *string {
	if d == nil {
		return nil
	}
	s := d.String()
	return &s
}

// decimal reads a numeric column selected as text. Postgres numeric text is always plain digits.
func decimal(s *string) *domain.Decimal {
	if s == nil {
		return nil
	}
	d, ok := domain.ParseDecimal(*s)
	if !ok {
		panic("postgres: unexpected numeric text " + *s)
	}
	return &d
}

// UpsertCatalogue adds products found in sitemaps and marks known ones as seen; names from earlier
// scrapes are kept.
func (db *DB) UpsertCatalogue(ctx context.Context, entries []domain.CatalogueEntry) (int, error) {
	if len(entries) == 0 {
		return 0, nil
	}
	batch := &pgx.Batch{}
	for _, e := range entries {
		batch.Queue(`INSERT INTO products (store_id, store_sku, url, name) VALUES ($1, $2, $3, $4)
			ON CONFLICT (store_id, store_sku) DO UPDATE SET url = EXCLUDED.url, last_seen = now(), active = true`,
			e.Store, e.SKU, e.URL, e.Name)
	}
	err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		return tx.SendBatch(ctx, batch).Close()
	})
	if err != nil {
		return 0, err
	}
	return len(entries), nil
}

// DeactivateMissing implements app.ScrapeStore. Manual products are never touched.
func (db *DB) DeactivateMissing(ctx context.Context, storeID string, seenSKUs []string) (int, error) {
	tag, err := db.Pool.Exec(ctx, `UPDATE products SET active = false
		WHERE store_id = $1 AND active AND NOT manual AND NOT (store_sku = ANY($2))`, storeID, seenSKUs)
	return int(tag.RowsAffected()), err
}

// SaveSnapshot implements app.ScrapeStore: it upserts the product (keeping known details the page
// lacks) and appends a price observation, in one transaction.
func (db *DB) SaveSnapshot(ctx context.Context, s domain.ProductSnapshot) (int64, error) {
	var id int64
	err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			INSERT INTO products (store_id, store_sku, url, name, brand, ean, category, image_url, quantity, unit, last_scraped)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::numeric, $10, now())
			ON CONFLICT (store_id, store_sku) DO UPDATE SET
				url = EXCLUDED.url, name = EXCLUDED.name,
				brand = COALESCE(EXCLUDED.brand, products.brand),
				ean = COALESCE(EXCLUDED.ean, products.ean),
				category = COALESCE(EXCLUDED.category, products.category),
				image_url = COALESCE(EXCLUDED.image_url, products.image_url),
				quantity = COALESCE(EXCLUDED.quantity, products.quantity),
				unit = COALESCE(EXCLUDED.unit, products.unit),
				last_scraped = now(), last_seen = now(), active = true
			RETURNING id`,
			s.Store, s.SKU, s.URL, s.Name, s.Brand, s.EAN, s.Category, s.ImageURL, numeric(s.Quantity), s.Unit).Scan(&id)
		if err != nil {
			return err
		}
		var ends *time.Time
		if s.PromoEnds != nil {
			d := s.PromoEnds.UTC()
			ends = &d
		}
		_, err = tx.Exec(ctx, `INSERT INTO prices (product_id, price, regular_price, unit_price, unit, on_promo, promo_label, promo_ends, available)
			VALUES ($1, $2::numeric, $3::numeric, $4::numeric, $5, $6, $7, $8::date, $9)`,
			id, numeric(s.Price), numeric(s.RegularPrice), numeric(s.UnitPrice), s.Unit, s.OnPromo, s.PromoLabel, ends, s.Available)
		return err
	})
	return id, err
}

// Deactivate implements app.ScrapeStore. The next index re-activates the product if it returns.
func (db *DB) Deactivate(ctx context.Context, productID int64) error {
	_, err := db.Pool.Exec(ctx, `UPDATE products SET active = false, last_scraped = now() WHERE id = $1`, productID)
	return err
}

func (db *DB) targets(ctx context.Context, sql string, args ...any) ([]domain.ScrapeTarget, error) {
	rows, err := db.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.ScrapeTarget, error) {
		var t domain.ScrapeTarget
		err := r.Scan(&t.ProductID, &t.URL)
		return t, err
	})
}

// TrackedProducts implements app.ScrapeStore: products matched or pinned to any item, plus their
// barcode twins.
func (db *DB) TrackedProducts(ctx context.Context, storeID string) ([]domain.ScrapeTarget, error) {
	return db.targets(ctx, `
		WITH linked AS (
			SELECT p.* FROM products p JOIN item_matches m ON m.product_id = p.id
			UNION
			SELECT p.* FROM products p JOIN item_products ip ON ip.product_id = p.id
		)
		SELECT DISTINCT p.id, p.url FROM products p
		WHERE p.store_id = $1 AND p.active AND NOT p.manual AND (
			p.id IN (SELECT id FROM linked)
			OR (p.ean IS NOT NULL AND p.ean IN (SELECT ean FROM linked WHERE ean IS NOT NULL))
		)
		ORDER BY p.id`, storeID)
}

// TrackedUnscraped implements app.ScrapeStore.
func (db *DB) TrackedUnscraped(ctx context.Context, storeID string) ([]domain.ScrapeTarget, error) {
	return db.targets(ctx, `
		SELECT DISTINCT p.id, p.url FROM products p
		WHERE p.store_id = $1 AND p.active AND NOT p.manual AND p.last_scraped IS NULL
		  AND (p.id IN (SELECT product_id FROM item_matches) OR p.id IN (SELECT product_id FROM item_products))
		ORDER BY p.id`, storeID)
}

// AllActive implements app.ScrapeStore.
func (db *DB) AllActive(ctx context.Context, storeID string) ([]domain.ScrapeTarget, error) {
	return db.targets(ctx, `SELECT id, url FROM products WHERE store_id = $1 AND active AND NOT manual ORDER BY id`, storeID)
}

// Unscraped implements app.ScrapeStore.
func (db *DB) Unscraped(ctx context.Context, storeID string, limit int) ([]domain.ScrapeTarget, error) {
	return db.targets(ctx, `SELECT id, url FROM products
		WHERE store_id = $1 AND active AND NOT manual AND last_scraped IS NULL ORDER BY id LIMIT $2`, storeID, limit)
}

// StartRun implements app.ScrapeStore.
func (db *DB) StartRun(ctx context.Context, storeID, kind string) (int64, error) {
	var id int64
	err := db.Pool.QueryRow(ctx, `INSERT INTO scrape_runs (store_id, kind) VALUES ($1, $2) RETURNING id`, storeID, kind).Scan(&id)
	return id, err
}

// FinishRun implements app.ScrapeStore.
func (db *DB) FinishRun(ctx context.Context, runID int64, ok, errors int, lastError *string) error {
	_, err := db.Pool.Exec(ctx, `UPDATE scrape_runs SET finished_at = now(), ok_count = $2, error_count = $3, last_error = $4
		WHERE id = $1`, runID, ok, errors, lastError)
	return err
}

// RecentlyBlocked implements app.ScrapeStore.
func (db *DB) RecentlyBlocked(ctx context.Context, storeID string, within time.Duration) (bool, error) {
	var blocked bool
	err := db.Pool.QueryRow(ctx, `
		SELECT COALESCE((
			SELECT COALESCE(last_error LIKE $3 || '%', false) AND started_at > now() - make_interval(secs => $2)
			FROM scrape_runs WHERE store_id = $1 AND kind IN ('prices', 'new_prices') AND finished_at IS NOT NULL
			ORDER BY started_at DESC LIMIT 1), false)`, storeID, within.Seconds(), app.StoppedPrefix).Scan(&blocked)
	return blocked, err
}

// LastRun implements app.ScrapeStore.
func (db *DB) LastRun(ctx context.Context, kind string) (*time.Time, error) {
	var t *time.Time
	err := db.Pool.QueryRow(ctx, `SELECT max(started_at) FROM scrape_runs WHERE kind = $1 AND finished_at IS NOT NULL`, kind).Scan(&t)
	return t, err
}

// RefreshAllMatches implements app.ScrapeStore.
func (db *DB) RefreshAllMatches(ctx context.Context) (int, error) {
	var n int
	err := db.Pool.QueryRow(ctx, `SELECT refresh_all_item_matches()`).Scan(&n)
	return n, err
}
