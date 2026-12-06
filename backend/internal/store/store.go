// Package store holds all database access for the API.
package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNotFound = errors.New("not found")

type DB struct {
	Pool *pgxpool.Pool
}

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

// ---------- types ----------

type Store struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	BaseURL       string `json:"base_url"`
	FullCatalogue bool   `json:"full_catalogue"`
}

type Price struct {
	ScrapedAt    time.Time  `json:"scraped_at"`
	Price        *float64   `json:"price"`
	RegularPrice *float64   `json:"regular_price,omitempty"`
	UnitPrice    *float64   `json:"unit_price,omitempty"`
	Unit         *string    `json:"unit,omitempty"`
	OnPromo      bool       `json:"on_promo"`
	PromoLabel   *string    `json:"promo_label,omitempty"`
	PromoEnds    *time.Time `json:"promo_ends,omitempty"`
	Available    bool       `json:"available"`
}

type Product struct {
	ID        int64    `json:"id"`
	StoreID   string   `json:"store_id"`
	SKU       string   `json:"sku"`
	URL       string   `json:"url"`
	Name      string   `json:"name"`
	Brand     *string  `json:"brand,omitempty"`
	EAN       *string  `json:"ean,omitempty"`
	Category  *string  `json:"category,omitempty"`
	ImageURL  *string  `json:"image_url,omitempty"`
	Quantity  *float64 `json:"quantity,omitempty"`
	Unit      *string  `json:"unit,omitempty"`
	Latest    *Price   `json:"latest,omitempty"`
	Score     float64  `json:"score,omitempty"` // search / suggestion relevance
	Rank      int      `json:"rank,omitempty"`  // position among an item's matches in its store
	Pinned    bool     `json:"pinned,omitempty"`
	MatchedBy string   `json:"matched_by,omitempty"`
	Manual    bool     `json:"manual,omitempty"` // price typed in by the user, not scraped
}

const productCols = `p.id, p.store_id, p.store_sku, p.url, p.name, p.brand, p.ean, p.category, p.image_url,
	p.quantity::float8, p.unit, p.manual,
	lp.scraped_at, lp.price::float8, lp.regular_price::float8, lp.unit_price::float8, lp.unit,
	lp.on_promo, lp.promo_label, lp.promo_ends::timestamptz, lp.available`

func scanProduct(row pgx.Row, extra ...any) (Product, error) {
	var p Product
	var (
		at                        *time.Time
		price, regular, unitPrice *float64
		unit, label               *string
		onPromo, available        *bool
		ends                      *time.Time
	)
	dest := []any{&p.ID, &p.StoreID, &p.SKU, &p.URL, &p.Name, &p.Brand, &p.EAN, &p.Category, &p.ImageURL,
		&p.Quantity, &p.Unit, &p.Manual, &at, &price, &regular, &unitPrice, &unit, &onPromo, &label, &ends, &available}
	dest = append(dest, extra...)
	if err := row.Scan(dest...); err != nil {
		return p, err
	}
	if at != nil {
		p.Latest = &Price{ScrapedAt: *at, Price: price, RegularPrice: regular, UnitPrice: unitPrice, Unit: unit,
			OnPromo: deref(onPromo), PromoLabel: label, PromoEnds: ends, Available: deref(available)}
	}
	return p, nil
}

func deref(b *bool) bool { return b != nil && *b }

// ---------- stores & health ----------

func (db *DB) Stores(ctx context.Context) ([]Store, error) {
	rows, err := db.Pool.Query(ctx, `SELECT id, name, base_url, full_catalogue FROM stores ORDER BY name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Store, error) {
		var s Store
		err := r.Scan(&s.ID, &s.Name, &s.BaseURL, &s.FullCatalogue)
		return s, err
	})
}

type RunStatus struct {
	StoreID    string     `json:"store_id"`
	Kind       string     `json:"kind"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	OK         int        `json:"ok"`
	Errors     int        `json:"errors"`
	LastError  *string    `json:"last_error,omitempty"`
	Healthy    bool       `json:"healthy"`
}

// LatestRuns returns the most recent scraper run of each kind for each store.
func (db *DB) LatestRuns(ctx context.Context) ([]RunStatus, error) {
	rows, err := db.Pool.Query(ctx, `
		SELECT DISTINCT ON (store_id, kind) store_id, kind, started_at, finished_at, ok_count, error_count, last_error
		FROM scrape_runs ORDER BY store_id, kind, started_at DESC`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (RunStatus, error) {
		var s RunStatus
		err := r.Scan(&s.StoreID, &s.Kind, &s.StartedAt, &s.FinishedAt, &s.OK, &s.Errors, &s.LastError)
		total := s.OK + s.Errors
		s.Healthy = s.FinishedAt != nil && (total == 0 || s.Errors*2 <= total) &&
			time.Since(s.StartedAt) < 36*time.Hour
		return s, err
	})
}

// ---------- products ----------

type SearchParams struct {
	Query   string
	StoreID string
	Limit   int
}

func (db *DB) SearchProducts(ctx context.Context, sp SearchParams) ([]Product, error) {
	if sp.Limit <= 0 || sp.Limit > 100 {
		sp.Limit = 30
	}
	q := strings.TrimSpace(sp.Query)
	if q == "" {
		return []Product{}, nil
	}
	// Every word must appear (accent-insensitive); rank by trigram similarity.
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

func collectProducts(rows pgx.Rows, withScore bool) ([]Product, error) {
	defer rows.Close()
	out := []Product{}
	for rows.Next() {
		var p Product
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

func (db *DB) Product(ctx context.Context, id int64) (Product, error) {
	row := db.Pool.QueryRow(ctx, `SELECT `+productCols+` FROM products p
		LEFT JOIN latest_prices lp ON lp.product_id = p.id WHERE p.id = $1`, id)
	p, err := scanProduct(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

func (db *DB) PriceHistory(ctx context.Context, productID int64, days int) ([]Price, error) {
	rows, err := db.Pool.Query(ctx, `
		SELECT scraped_at, price::float8, regular_price::float8, unit_price::float8, unit, on_promo, promo_label,
		       promo_ends::timestamptz, available
		FROM prices WHERE product_id = $1 AND scraped_at > now() - make_interval(days => $2)
		ORDER BY scraped_at`, productID, days)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Price, error) {
		var p Price
		err := r.Scan(&p.ScrapedAt, &p.Price, &p.RegularPrice, &p.UnitPrice, &p.Unit, &p.OnPromo, &p.PromoLabel, &p.PromoEnds, &p.Available)
		return p, err
	})
}
