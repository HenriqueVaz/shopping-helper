package postgres

import (
	"context"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
	"github.com/jackc/pgx/v5"
)

// Items returns the user's items by name, each with its matched products (best match first
// within each store).
func (db *DB) Items(ctx context.Context, userID int64) ([]domain.Item, error) {
	rows, err := db.Pool.Query(ctx, `SELECT i.id, i.name, i.query, i.unit, i.preference, i.quantity, i.created_at,
		(SELECT count(*) FROM item_exclusions x WHERE x.item_id = i.id)::int
		FROM items i WHERE i.user_id = $1 ORDER BY lower(i.name)`, userID)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.Item, error) {
		var it domain.Item
		err := r.Scan(&it.ID, &it.Name, &it.Query, &it.Unit, &it.Preference, &it.Quantity, &it.CreatedAt, &it.Excluded)
		it.Products = []domain.Product{}
		return it, err
	})
	if err != nil {
		return nil, err
	}
	idx := map[int64]int{}
	ids := make([]int64, len(items))
	for i, it := range items {
		idx[it.ID] = i
		ids[i] = it.ID
	}
	prow, err := db.Pool.Query(ctx, `SELECT `+productCols+`, m.item_id, m.rank, m.pinned
		FROM item_matches m JOIN products p ON p.id = m.product_id
		LEFT JOIN latest_prices lp ON lp.product_id = p.id
		WHERE m.item_id = ANY($1) ORDER BY p.store_id, m.rank`, ids)
	if err != nil {
		return nil, err
	}
	defer prow.Close()
	for prow.Next() {
		var itemID int64
		var rank int
		var pinned bool
		p, err := scanProduct(prow, &itemID, &rank, &pinned)
		if err != nil {
			return nil, err
		}
		p.Rank, p.Pinned = rank, pinned
		i := idx[itemID]
		items[i].Products = append(items[i].Products, p)
	}
	return items, prow.Err()
}

// refreshMatches recomputes which catalogue products match an item.
func (db *DB) refreshMatches(ctx context.Context, itemID int64) error {
	_, err := db.Pool.Exec(ctx, `SELECT refresh_item_matches($1)`, itemID)
	return err
}

// CreateItem inserts an item with its pinned products and matches it.
func (db *DB) CreateItem(ctx context.Context, userID int64, in domain.ItemInput) (int64, error) {
	var id int64
	err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO items (user_id, name, query, unit, preference, quantity)
			VALUES ($1, $2, NULLIF($3, ''), $4, $5, $6) RETURNING id`,
			userID, *in.Name, in.Query, in.Unit, *in.Preference, *in.Quantity).Scan(&id); err != nil {
			return err
		}
		for _, pid := range in.ProductIDs {
			if _, err := tx.Exec(ctx, `INSERT INTO item_products (item_id, product_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, id, pid); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `SELECT refresh_item_matches($1)`, id)
		return err
	})
	return id, err
}

// UpdateItem changes the fields that are set and re-matches the item.
func (db *DB) UpdateItem(ctx context.Context, userID, itemID int64, in domain.ItemInput) error {
	// An empty string clears query/unit (back to "use the name" / "any unit").
	tag, err := db.Pool.Exec(ctx, `UPDATE items SET
		name = COALESCE($3, name),
		query = CASE WHEN $4::text IS NULL THEN query ELSE NULLIF($4, '') END,
		unit = CASE WHEN $5::text IS NULL THEN unit ELSE NULLIF($5, '') END,
		preference = COALESCE($6, preference), quantity = COALESCE($7, quantity)
		WHERE id = $1 AND user_id = $2`, itemID, userID, in.Name, in.Query, in.Unit, in.Preference, in.Quantity)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return db.refreshMatches(ctx, itemID)
}

// DeleteItem removes an item.
func (db *DB) DeleteItem(ctx context.Context, userID, itemID int64) error {
	tag, err := db.Pool.Exec(ctx, `DELETE FROM items WHERE id = $1 AND user_id = $2`, itemID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (db *DB) ownsItem(ctx context.Context, userID, itemID int64) error {
	var ok bool
	if err := db.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM items WHERE id = $1 AND user_id = $2)`, itemID, userID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return domain.ErrNotFound
	}
	return nil
}

// LinkProduct pins a product to an item and un-rejects it.
func (db *DB) LinkProduct(ctx context.Context, userID, itemID, productID int64) error {
	if err := db.ownsItem(ctx, userID, itemID); err != nil {
		return err
	}
	if _, err := db.Pool.Exec(ctx, `DELETE FROM item_exclusions WHERE item_id = $1 AND product_id = $2`, itemID, productID); err != nil {
		return err
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO item_products (item_id, product_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, itemID, productID); err != nil {
		return err
	}
	return db.refreshMatches(ctx, itemID)
}

// UnlinkProduct removes a pinned product (and retires it when it is a manual one).
func (db *DB) UnlinkProduct(ctx context.Context, userID, itemID, productID int64) error {
	if err := db.ownsItem(ctx, userID, itemID); err != nil {
		return err
	}
	if _, err := db.Pool.Exec(ctx, `DELETE FROM item_products WHERE item_id = $1 AND product_id = $2`, itemID, productID); err != nil {
		return err
	}
	db.retireManual(ctx, itemID, productID)
	return db.refreshMatches(ctx, itemID)
}

// ExcludeProduct rejects a matched product for an item ("this is not what I mean").
func (db *DB) ExcludeProduct(ctx context.Context, userID, itemID, productID int64) error {
	if err := db.ownsItem(ctx, userID, itemID); err != nil {
		return err
	}
	if db.retireManual(ctx, itemID, productID) {
		return db.refreshMatches(ctx, itemID)
	}
	if _, err := db.Pool.Exec(ctx, `DELETE FROM item_products WHERE item_id = $1 AND product_id = $2`, itemID, productID); err != nil {
		return err
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO item_exclusions (item_id, product_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, itemID, productID); err != nil {
		return err
	}
	return db.refreshMatches(ctx, itemID)
}

// ClearExclusions brings back every product the user rejected for an item.
func (db *DB) ClearExclusions(ctx context.Context, userID, itemID int64) error {
	if err := db.ownsItem(ctx, userID, itemID); err != nil {
		return err
	}
	if _, err := db.Pool.Exec(ctx, `DELETE FROM item_exclusions WHERE item_id = $1`, itemID); err != nil {
		return err
	}
	return db.refreshMatches(ctx, itemID)
}

// Candidates returns products in other stores that could be equivalent to the item's products:
// same barcode, or a similar name with the same kind of unit. Final ranking happens in package match.
func (db *DB) Candidates(ctx context.Context, itemID int64, limit int) ([]domain.Product, error) {
	rows, err := db.Pool.Query(ctx, `
		WITH members AS (
			SELECT p.* FROM item_products ip JOIN products p ON p.id = ip.product_id WHERE ip.item_id = $1
		),
		by_ean AS (
			SELECT p.id, 1.0::float8 AS score, 'barcode' AS how FROM products p
			JOIN members m ON m.ean IS NOT NULL AND p.ean = m.ean
			WHERE p.active AND p.id NOT IN (SELECT id FROM members)
		),
		by_name AS (
			SELECT p.id, max(similarity(norm_text(p.name), norm_text(m.name)))::float8 AS score, 'name' AS how
			FROM products p JOIN members m
			  ON norm_text(p.name) % norm_text(m.name)
			 AND (p.unit IS NULL OR m.unit IS NULL OR p.unit = m.unit)
			WHERE p.active AND p.id NOT IN (SELECT id FROM members)
			GROUP BY p.id
		),
		ranked AS (
			SELECT DISTINCT ON (id) id, score, how FROM (SELECT * FROM by_ean UNION ALL SELECT * FROM by_name) u
			ORDER BY id, score DESC
		)
		SELECT `+productCols+`, r.score, r.how
		FROM ranked r JOIN products p ON p.id = r.id
		LEFT JOIN latest_prices lp ON lp.product_id = p.id
		ORDER BY r.score DESC LIMIT $2`, itemID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Product{}
	for rows.Next() {
		var score float64
		var how string
		p, err := scanProduct(rows, &score, &how)
		if err != nil {
			return nil, err
		}
		p.Score, p.MatchedBy = score, how
		out = append(out, p)
	}
	return out, rows.Err()
}

// Promotions lists products whose latest price is a promotion.
// With FavouritesOnly, it is limited to products linked to the user's items (and their barcode twins).
func (db *DB) Promotions(ctx context.Context, f app.PromoFilter) ([]domain.Product, error) {
	rows, err := db.Pool.Query(ctx, `
		WITH fav AS (
			SELECT p.id, p.ean FROM items i JOIN item_products ip ON ip.item_id = i.id
			JOIN products p ON p.id = ip.product_id WHERE i.user_id = $1
		)
		SELECT `+productCols+`,
		       COALESCE((lp.regular_price - lp.price) / NULLIF(lp.regular_price, 0), 0)::float8 AS discount
		FROM latest_prices lp JOIN products p ON p.id = lp.product_id
		WHERE lp.on_promo AND lp.available AND p.active
		  AND lp.scraped_at > now() - interval '3 days'
		  AND ($3 = '' OR p.store_id = $3)
		  AND (NOT $2 OR p.id IN (SELECT id FROM fav) OR (p.ean IS NOT NULL AND p.ean IN (SELECT ean FROM fav)))
		ORDER BY discount DESC, p.name
		LIMIT $4`, f.UserID, f.FavouritesOnly, f.StoreID, f.Limit)
	if err != nil {
		return nil, err
	}
	return collectProducts(rows, true)
}

// SetManualPrice records a hand-typed price for an item at a store. Each item has one manual product
// per store; a new price replaces what the comparison uses (older ones stay as history).
func (db *DB) SetManualPrice(ctx context.Context, userID, itemID int64, in domain.ManualPrice) error {
	if err := db.ownsItem(ctx, userID, itemID); err != nil {
		return err
	}
	qty, unitPrice := in.PackSize(), in.UnitPrice()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var pid int64
	err = tx.QueryRow(ctx, `
		INSERT INTO products (store_id, store_sku, url, name, quantity, unit, manual, last_scraped)
		VALUES ($1, 'manual-item-' || $2::bigint, '', $3, $4, $5, true, now())
		ON CONFLICT (store_id, store_sku) DO UPDATE SET
			name = EXCLUDED.name, quantity = EXCLUDED.quantity, unit = EXCLUDED.unit,
			active = true, last_seen = now(), last_scraped = now()
		RETURNING id`, in.StoreID, itemID, in.Name, numeric(qty), in.Unit).Scan(&pid)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO prices (product_id, price, unit_price, unit, available) VALUES ($1, $2, $3, $4, true)`,
		pid, in.Price.String(), numeric(unitPrice), in.Unit); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO item_products (item_id, product_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, itemID, pid); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT refresh_item_matches($1)`, itemID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// retireManual removes a manual product from its item for good (it exists only for that item).
// Reports whether the product was a manual one.
func (db *DB) retireManual(ctx context.Context, itemID, productID int64) bool {
	tag, err := db.Pool.Exec(ctx, `UPDATE products SET active = false WHERE id = $1 AND manual
		AND store_sku = 'manual-item-' || $2::bigint`, productID, itemID)
	if err != nil || tag.RowsAffected() == 0 {
		return false
	}
	_, _ = db.Pool.Exec(ctx, `DELETE FROM item_products WHERE item_id = $1 AND product_id = $2`, itemID, productID)
	return true
}
