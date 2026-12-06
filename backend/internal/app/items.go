package app

import (
	"context"
	"strings"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
)

// ShoppingList compares every item on the user's list.
func (s *Shopping) ShoppingList(ctx context.Context, userID int64) ([]domain.Comparison, error) {
	items, err := s.Items.Items(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Comparison, len(items))
	for i, it := range items {
		out[i] = domain.Compare(it)
	}
	return out, nil
}

// Basket totals the shopping list per store and for the best mix of stores.
func (s *Shopping) Basket(ctx context.Context, userID int64) (domain.Basket, error) {
	cs, err := s.ShoppingList(ctx, userID)
	if err != nil {
		return domain.Basket{}, err
	}
	return domain.BuildBasket(cs), nil
}

// Item compares one item.
func (s *Shopping) Item(ctx context.Context, userID, itemID int64) (domain.Comparison, error) {
	it, err := s.item(ctx, userID, itemID)
	if err != nil {
		return domain.Comparison{}, err
	}
	return domain.Compare(it), nil
}

func (s *Shopping) item(ctx context.Context, userID, itemID int64) (domain.Item, error) {
	items, err := s.Items.Items(ctx, userID)
	if err != nil {
		return domain.Item{}, err
	}
	for _, it := range items {
		if it.ID == itemID {
			return it, nil
		}
	}
	return domain.Item{}, domain.ErrNotFound
}

// CreateItem adds an item to the list and returns it compared.
func (s *Shopping) CreateItem(ctx context.Context, userID int64, in domain.ItemInput) (domain.Comparison, error) {
	if err := in.ValidateNew(); err != nil {
		return domain.Comparison{}, err
	}
	id, err := s.Items.CreateItem(ctx, userID, in.WithDefaults())
	if err != nil {
		return domain.Comparison{}, err
	}
	return s.Item(ctx, userID, id)
}

// UpdateItem changes an item and returns it compared.
func (s *Shopping) UpdateItem(ctx context.Context, userID, itemID int64, in domain.ItemInput) (domain.Comparison, error) {
	if err := in.Validate(); err != nil {
		return domain.Comparison{}, err
	}
	if err := s.Items.UpdateItem(ctx, userID, itemID, in); err != nil {
		return domain.Comparison{}, err
	}
	return s.Item(ctx, userID, itemID)
}

// DeleteItem removes an item from the list.
func (s *Shopping) DeleteItem(ctx context.Context, userID, itemID int64) error {
	return s.Items.DeleteItem(ctx, userID, itemID)
}

// LinkProduct pins a product to an item (and un-rejects it).
func (s *Shopping) LinkProduct(ctx context.Context, userID, itemID, productID int64) (domain.Comparison, error) {
	if err := requireProduct(productID); err != nil {
		return domain.Comparison{}, err
	}
	if err := s.Items.LinkProduct(ctx, userID, itemID, productID); err != nil {
		return domain.Comparison{}, err
	}
	return s.Item(ctx, userID, itemID)
}

// UnlinkProduct removes a pinned product from an item.
func (s *Shopping) UnlinkProduct(ctx context.Context, userID, itemID, productID int64) error {
	return s.Items.UnlinkProduct(ctx, userID, itemID, productID)
}

// ExcludeProduct rejects a matched product for an item ("this is not what I mean").
func (s *Shopping) ExcludeProduct(ctx context.Context, userID, itemID, productID int64) (domain.Comparison, error) {
	if err := requireProduct(productID); err != nil {
		return domain.Comparison{}, err
	}
	if err := s.Items.ExcludeProduct(ctx, userID, itemID, productID); err != nil {
		return domain.Comparison{}, err
	}
	return s.Item(ctx, userID, itemID)
}

// ClearExclusions brings back every product the user rejected for an item.
func (s *Shopping) ClearExclusions(ctx context.Context, userID, itemID int64) (domain.Comparison, error) {
	if err := s.Items.ClearExclusions(ctx, userID, itemID); err != nil {
		return domain.Comparison{}, err
	}
	return s.Item(ctx, userID, itemID)
}

// SetManualPrice records a price the user saw in a store for an item. Without a name the manual
// product is named after the item.
func (s *Shopping) SetManualPrice(ctx context.Context, userID, itemID int64, m domain.ManualPrice) (domain.Comparison, error) {
	stores, err := s.Catalogue.Stores(ctx)
	if err != nil {
		return domain.Comparison{}, err
	}
	known := false
	for _, st := range stores {
		known = known || st.ID == m.StoreID
	}
	if err := m.Validate(known); err != nil {
		return domain.Comparison{}, err
	}
	m.Name = strings.TrimSpace(m.Name)
	if m.Name == "" {
		it, err := s.item(ctx, userID, itemID)
		if err != nil {
			return domain.Comparison{}, err
		}
		m.Name = it.Name
	}
	if err := s.Items.SetManualPrice(ctx, userID, itemID, m); err != nil {
		return domain.Comparison{}, err
	}
	return s.Item(ctx, userID, itemID)
}

// AddShoppingList adds one item per name in a pasted list, skipping names already on the list.
// It returns the new item ids.
func (s *Shopping) AddShoppingList(ctx context.Context, userID int64, text string, names []string) ([]int64, error) {
	existing, err := s.Items.Items(ctx, userID)
	if err != nil {
		return nil, err
	}
	have := make([]string, len(existing))
	for i, it := range existing {
		have[i] = it.Name
	}
	created := []int64{}
	for _, n := range domain.NewListNames(text, names, have) {
		name := n
		id, err := s.Items.CreateItem(ctx, userID, domain.ItemInput{Name: &name}.WithDefaults())
		if err != nil {
			return nil, err
		}
		created = append(created, id)
	}
	return created, nil
}

// Suggestions ranks products in other stores that may be the same as the item's products.
func (s *Shopping) Suggestions(ctx context.Context, userID, itemID int64) ([]domain.Product, error) {
	it, err := s.item(ctx, userID, itemID)
	if err != nil {
		return nil, err
	}
	cands, err := s.Items.Candidates(ctx, itemID, suggestionCandidates)
	if err != nil {
		return nil, err
	}
	return domain.RankSuggestions(it, cands, maxSuggestions), nil
}

func requireProduct(id int64) error {
	if id <= 0 {
		return domain.Invalid("product_id is required")
	}
	return nil
}
