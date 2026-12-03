package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Item is something the user buys ("Leite meio-gordo 1L"), linked to equivalent products in several stores.
type Item struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	Preference string    `json:"preference"`
	Quantity   int       `json:"quantity"`
	CreatedAt  time.Time `json:"created_at"`
	Products   []Product `json:"products"`
}

type ItemInput struct {
	Name       *string `json:"name"`
	Preference *string `json:"preference"`
	Quantity   *int    `json:"quantity"`
	ProductIDs []int64 `json:"product_ids"`
}

func (db *DB) Items(ctx context.Context, userID int64) ([]Item, error) {
	rows, err := db.Pool.Query(ctx, `SELECT id, name, preference, quantity, created_at FROM items
		WHERE user_id = $1 ORDER BY lower(name)`, userID)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Item, error) {
		var it Item
		err := r.Scan(&it.ID, &it.Name, &it.Preference, &it.Quantity, &it.CreatedAt)
		it.Products = []Product{}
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
	prow, err := db.Pool.Query(ctx, `SELECT `+productCols+`, ip.item_id
		FROM item_products ip JOIN products p ON p.id = ip.product_id
		LEFT JOIN latest_prices lp ON lp.product_id = p.id
		WHERE ip.item_id = ANY($1) ORDER BY p.store_id, p.name`, ids)
	if err != nil {
		return nil, err
	}
	defer prow.Close()
	for prow.Next() {
		var itemID int64
		p, err := scanProduct(prow, &itemID)
		if err != nil {
			return nil, err
		}
		i := idx[itemID]
		items[i].Products = append(items[i].Products, p)
	}
	return items, prow.Err()
}

func (db *DB) Item(ctx context.Context, userID, itemID int64) (Item, error) {
	items, err := db.Items(ctx, userID)
	if err != nil {
		return Item{}, err
	}
	for _, it := range items {
		if it.ID == itemID {
			return it, nil
		}
	}
	return Item{}, ErrNotFound
}

func (db *DB) CreateItem(ctx context.Context, userID int64, in ItemInput) (int64, error) {
	if in.Name == nil || *in.Name == "" {
		return 0, errors.New("name is required")
	}
	pref, qty := "usual", 1
	if in.Preference != nil {
		pref = *in.Preference
	}
	if in.Quantity != nil {
		qty = *in.Quantity
	}
	var id int64
	err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO items (user_id, name, preference, quantity) VALUES ($1, $2, $3, $4) RETURNING id`,
			userID, *in.Name, pref, qty).Scan(&id); err != nil {
			return err
		}
		for _, pid := range in.ProductIDs {
			if _, err := tx.Exec(ctx, `INSERT INTO item_products (item_id, product_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, id, pid); err != nil {
				return err
			}
		}
		return nil
	})
	return id, err
}

func (db *DB) UpdateItem(ctx context.Context, userID, itemID int64, in ItemInput) error {
	tag, err := db.Pool.Exec(ctx, `UPDATE items SET
		name = COALESCE($3, name), preference = COALESCE($4, preference), quantity = COALESCE($5, quantity)
		WHERE id = $1 AND user_id = $2`, itemID, userID, in.Name, in.Preference, in.Quantity)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (db *DB) DeleteItem(ctx context.Context, userID, itemID int64) error {
	tag, err := db.Pool.Exec(ctx, `DELETE FROM items WHERE id = $1 AND user_id = $2`, itemID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (db *DB) ownsItem(ctx context.Context, userID, itemID int64) error {
	var ok bool
	if err := db.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM items WHERE id = $1 AND user_id = $2)`, itemID, userID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

func (db *DB) LinkProduct(ctx context.Context, userID, itemID, productID int64) error {
	if err := db.ownsItem(ctx, userID, itemID); err != nil {
		return err
	}
	_, err := db.Pool.Exec(ctx, `INSERT INTO item_products (item_id, product_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, itemID, productID)
	return err
}

func (db *DB) UnlinkProduct(ctx context.Context, userID, itemID, productID int64) error {
	if err := db.ownsItem(ctx, userID, itemID); err != nil {
		return err
	}
	_, err := db.Pool.Exec(ctx, `DELETE FROM item_products WHERE item_id = $1 AND product_id = $2`, itemID, productID)
	return err
}

// Candidates returns products in other stores that could be equivalent to the item's products:
// same barcode, or a similar name with the same kind of unit. Final ranking happens in package match.
func (db *DB) Candidates(ctx context.Context, itemID int64, limit int) ([]Product, error) {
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
	out := []Product{}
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

type PromoFilter struct {
	UserID         int64
	FavouritesOnly bool
	StoreID        string
	Limit          int
}

// Promotions lists products whose latest price is a promotion.
// With FavouritesOnly, it is limited to products linked to the user's items (and their barcode twins).
func (db *DB) Promotions(ctx context.Context, f PromoFilter) ([]Product, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 200
	}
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
