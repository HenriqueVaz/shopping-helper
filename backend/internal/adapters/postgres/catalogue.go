// Package postgres implements the application ports on PostgreSQL. It is the only package that
// writes SQL.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	_ app.Catalogue = (*DB)(nil)
	_ app.Items     = (*DB)(nil)
)

// DB is a connection pool that implements app.Catalogue and app.Items.
type DB struct {
	Pool *pgxpool.Pool
}

// Open connects and pings the database.
func Open(ctx context.Context, url string) (*DB, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &DB{Pool: pool}, nil
}

// Close releases the pool.
func (db *DB) Close() { db.Pool.Close() }

// Migrate applies every *.sql file in dir that has not been applied yet, in name order.
func (db *DB) Migrate(ctx context.Context, dir string) error {
	if _, err := db.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no migrations found in %s", dir)
	}
	sort.Strings(files)
	for _, f := range files {
		name := filepath.Base(f)
		var exists bool
		if err := db.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE name = $1)`, name).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		sql, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		err = pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			_, err := tx.Exec(ctx, `INSERT INTO schema_migrations (name) VALUES ($1)`, name)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

const productCols = `p.id, p.store_id, p.store_sku, p.url, p.name, p.brand, p.ean, p.category, p.image_url,
	p.quantity::text, p.unit, p.manual,
	lp.scraped_at, lp.price::text, lp.regular_price::text, lp.unit_price::text, lp.unit,
	lp.on_promo, lp.promo_label, lp.promo_ends::timestamptz, lp.available`

func scanProduct(row pgx.Row, extra ...any) (domain.Product, error) {
	var p domain.Product
	var (
		at                             *time.Time
		qty, price, regular, unitPrice *string
		unit, label                    *string
		onPromo, available             *bool
		ends                           *time.Time
	)
	dest := []any{&p.ID, &p.StoreID, &p.SKU, &p.URL, &p.Name, &p.Brand, &p.EAN, &p.Category, &p.ImageURL,
		&qty, &p.Unit, &p.Manual, &at, &price, &regular, &unitPrice, &unit, &onPromo, &label, &ends, &available}
	dest = append(dest, extra...)
	if err := row.Scan(dest...); err != nil {
		return p, err
	}
	p.Quantity = decimal(qty)
	if at != nil {
		p.Latest = &domain.Price{ScrapedAt: *at, Price: decimal(price), RegularPrice: decimal(regular), UnitPrice: decimal(unitPrice), Unit: unit,
			OnPromo: deref(onPromo), PromoLabel: label, PromoEnds: ends, Available: deref(available)}
	}
	return p, nil
}

func deref(b *bool) bool { return b != nil && *b }

// Stores lists the supermarkets by name.
func (db *DB) Stores(ctx context.Context) ([]domain.Store, error) {
	rows, err := db.Pool.Query(ctx, `SELECT id, name, base_url, full_catalogue FROM stores ORDER BY name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.Store, error) {
		var s domain.Store
		err := r.Scan(&s.ID, &s.Name, &s.BaseURL, &s.FullCatalogue)
		return s, err
	})
}

// LatestRuns returns the most recent scraper run of each kind for each store.
func (db *DB) LatestRuns(ctx context.Context) ([]domain.RunStatus, error) {
	rows, err := db.Pool.Query(ctx, `
		SELECT DISTINCT ON (store_id, kind) store_id, kind, started_at, finished_at, ok_count, error_count, last_error
		FROM scrape_runs ORDER BY store_id, kind, started_at DESC`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.RunStatus, error) {
		var s domain.RunStatus
		err := r.Scan(&s.StoreID, &s.Kind, &s.StartedAt, &s.FinishedAt, &s.OK, &s.Errors, &s.LastError)
		return s, err
	})
}

// SearchProducts finds active products whose name or brand contains every word of the query
// (accent-insensitive), ranked by trigram similarity.
func (db *DB) SearchProducts(ctx context.Context, sp app.ProductQuery) ([]domain.Product, error) {
	q := sp.Text
	rows, err := db.Pool.Query(ctx, `
		WITH words AS (SELECT unnest(string_to_array(norm_text($1), ' ')) AS w)
		SELECT `+productCols+`, similarity(norm_text(p.name), norm_text($1))::float8 AS score
		FROM products p
		LEFT JOIN latest_prices lp ON lp.product_id = p.id
		WHERE p.active
		  AND ($2 = '' OR p.store_id = $2)
		  AND NOT EXISTS (SELECT 1 FROM words WHERE w <> '' AND norm_text(p.name || ' ' || coalesce(p.brand, '')) NOT LIKE '%' || w || '%')
		ORDER BY score DESC, lp.price IS NULL, p.name
		LIMIT $3`, q, sp.StoreID, sp.Limit)
	if err != nil {
		return nil, err
	}
	return collectProducts(rows, true)
}

func collectProducts(rows pgx.Rows, withScore bool) ([]domain.Product, error) {
	defer rows.Close()
	out := []domain.Product{}
	for rows.Next() {
		var p domain.Product
		var err error
		if withScore {
			var score float64
			p, err = scanProduct(rows, &score)
			p.Score = score
		} else {
			p, err = scanProduct(rows)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Product returns one product with its latest price.
func (db *DB) Product(ctx context.Context, id int64) (domain.Product, error) {
	row := db.Pool.QueryRow(ctx, `SELECT `+productCols+` FROM products p
		LEFT JOIN latest_prices lp ON lp.product_id = p.id WHERE p.id = $1`, id)
	p, err := scanProduct(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, domain.ErrNotFound
	}
	return p, err
}

// PriceHistory returns a product's prices over the last days, oldest first.
func (db *DB) PriceHistory(ctx context.Context, productID int64, days int) ([]domain.Price, error) {
	rows, err := db.Pool.Query(ctx, `
		SELECT scraped_at, price::text, regular_price::text, unit_price::text, unit, on_promo, promo_label,
		       promo_ends::timestamptz, available
		FROM prices WHERE product_id = $1 AND scraped_at > now() - make_interval(days => $2)
		ORDER BY scraped_at`, productID, days)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.Price, error) {
		var p domain.Price
		var price, regular, unitPrice *string
		err := r.Scan(&p.ScrapedAt, &price, &regular, &unitPrice, &p.Unit, &p.OnPromo, &p.PromoLabel, &p.PromoEnds, &p.Available)
		p.Price, p.RegularPrice, p.UnitPrice = decimal(price), decimal(regular), decimal(unitPrice)
		return p, err
	})
}
