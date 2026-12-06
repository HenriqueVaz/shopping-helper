// Package apptest has in-memory fakes of the application ports, for fast tests of use cases and
// handlers. They keep the ports' contracts (user scoping, ErrNotFound) but not the SQL matching
// rules, which only the Postgres integration tests cover.
package apptest

import (
	"context"
	"sort"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
)

// Store is a fake of app.Catalogue and app.Items. Set Fail[method] to make a method fail.
type Store struct {
	StoreList  []domain.Store
	Products   map[int64]domain.Product
	History    map[int64][]domain.Price
	Runs       []domain.RunStatus
	ItemsByID  map[int64]*domain.Item
	Owner      map[int64]int64 // item id -> user id
	Manual     map[int64][]domain.ManualPrice
	Excluded   map[int64][]int64
	Cands      map[int64][]domain.Product
	Fail       map[string]error
	Calls      []string
	LastSearch app.ProductQuery
	LastPromo  app.PromoFilter
	LastDays   int
	nextID     int64
}

var (
	_ app.Catalogue = (*Store)(nil)
	_ app.Items     = (*Store)(nil)
)

// New returns an empty fake with the four scraped stores.
func New() *Store {
	return &Store{
		StoreList: []domain.Store{{ID: "auchan"}, {ID: "continente"}, {ID: "lidl"}, {ID: "pingodoce"}},
		Products:  map[int64]domain.Product{},
		History:   map[int64][]domain.Price{},
		ItemsByID: map[int64]*domain.Item{},
		Owner:     map[int64]int64{},
		Manual:    map[int64][]domain.ManualPrice{},
		Excluded:  map[int64][]int64{},
		Cands:     map[int64][]domain.Product{},
		Fail:      map[string]error{},
	}
}

// AddItem puts an item on a user's list and returns its id.
func (s *Store) AddItem(userID int64, it domain.Item) int64 {
	s.nextID++
	it.ID = s.nextID
	if it.Products == nil {
		it.Products = []domain.Product{}
	}
	s.ItemsByID[it.ID] = &it
	s.Owner[it.ID] = userID
	return it.ID
}

func (s *Store) call(name string) error {
	s.Calls = append(s.Calls, name)
	return s.Fail[name]
}

func (s *Store) own(userID, itemID int64) (*domain.Item, error) {
	it, ok := s.ItemsByID[itemID]
	if !ok || s.Owner[itemID] != userID {
		return nil, domain.ErrNotFound
	}
	return it, nil
}

// Stores implements app.Catalogue.
func (s *Store) Stores(context.Context) ([]domain.Store, error) {
	return s.StoreList, s.call("Stores")
}

// SearchProducts implements app.Catalogue: every product, in id order.
func (s *Store) SearchProducts(_ context.Context, q app.ProductQuery) ([]domain.Product, error) {
	s.LastSearch = q
	out := []domain.Product{}
	for _, id := range s.productIDs() {
		out = append(out, s.Products[id])
	}
	return out, s.call("SearchProducts")
}

func (s *Store) productIDs() []int64 {
	ids := make([]int64, 0, len(s.Products))
	for id := range s.Products {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// Product implements app.Catalogue.
func (s *Store) Product(_ context.Context, id int64) (domain.Product, error) {
	if err := s.call("Product"); err != nil {
		return domain.Product{}, err
	}
	p, ok := s.Products[id]
	if !ok {
		return p, domain.ErrNotFound
	}
	return p, nil
}

// PriceHistory implements app.Catalogue.
func (s *Store) PriceHistory(_ context.Context, id int64, days int) ([]domain.Price, error) {
	s.LastDays = days
	return s.History[id], s.call("PriceHistory")
}

// Promotions implements app.Catalogue: every product on promotion.
func (s *Store) Promotions(_ context.Context, f app.PromoFilter) ([]domain.Product, error) {
	s.LastPromo = f
	out := []domain.Product{}
	for _, id := range s.productIDs() {
		if p := s.Products[id]; p.Latest != nil && p.Latest.OnPromo {
			out = append(out, p)
		}
	}
	return out, s.call("Promotions")
}

// LatestRuns implements app.Catalogue.
func (s *Store) LatestRuns(context.Context) ([]domain.RunStatus, error) {
	return s.Runs, s.call("LatestRuns")
}

// Items implements app.Items.
func (s *Store) Items(_ context.Context, userID int64) ([]domain.Item, error) {
	if err := s.call("Items"); err != nil {
		return nil, err
	}
	out := []domain.Item{}
	ids := make([]int64, 0, len(s.ItemsByID))
	for id := range s.ItemsByID {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		if s.Owner[id] == userID {
			out = append(out, *s.ItemsByID[id])
		}
	}
	return out, nil
}

// CreateItem implements app.Items: pins the given products.
func (s *Store) CreateItem(_ context.Context, userID int64, in domain.ItemInput) (int64, error) {
	if err := s.call("CreateItem"); err != nil {
		return 0, err
	}
	it := domain.Item{Name: *in.Name, Query: in.Query, Unit: in.Unit, Preference: *in.Preference, Quantity: *in.Quantity}
	for _, pid := range in.ProductIDs {
		it.Products = append(it.Products, s.Products[pid])
	}
	return s.AddItem(userID, it), nil
}

// UpdateItem implements app.Items.
func (s *Store) UpdateItem(_ context.Context, userID, itemID int64, in domain.ItemInput) error {
	if err := s.call("UpdateItem"); err != nil {
		return err
	}
	it, err := s.own(userID, itemID)
	if err != nil {
		return err
	}
	if in.Name != nil {
		it.Name = *in.Name
	}
	if in.Quantity != nil {
		it.Quantity = *in.Quantity
	}
	return nil
}

// DeleteItem implements app.Items.
func (s *Store) DeleteItem(_ context.Context, userID, itemID int64) error {
	if err := s.call("DeleteItem"); err != nil {
		return err
	}
	if _, err := s.own(userID, itemID); err != nil {
		return err
	}
	delete(s.ItemsByID, itemID)
	return nil
}

// LinkProduct implements app.Items.
func (s *Store) LinkProduct(_ context.Context, userID, itemID, productID int64) error {
	if err := s.call("LinkProduct"); err != nil {
		return err
	}
	it, err := s.own(userID, itemID)
	if err != nil {
		return err
	}
	it.Products = append(it.Products, s.Products[productID])
	return nil
}

// UnlinkProduct implements app.Items.
func (s *Store) UnlinkProduct(_ context.Context, userID, itemID, productID int64) error {
	if err := s.call("UnlinkProduct"); err != nil {
		return err
	}
	it, err := s.own(userID, itemID)
	if err != nil {
		return err
	}
	it.Products = without(it.Products, productID)
	return nil
}

// ExcludeProduct implements app.Items.
func (s *Store) ExcludeProduct(_ context.Context, userID, itemID, productID int64) error {
	if err := s.call("ExcludeProduct"); err != nil {
		return err
	}
	it, err := s.own(userID, itemID)
	if err != nil {
		return err
	}
	it.Products = without(it.Products, productID)
	it.Excluded++
	s.Excluded[itemID] = append(s.Excluded[itemID], productID)
	return nil
}

// ClearExclusions implements app.Items.
func (s *Store) ClearExclusions(_ context.Context, userID, itemID int64) error {
	if err := s.call("ClearExclusions"); err != nil {
		return err
	}
	it, err := s.own(userID, itemID)
	if err != nil {
		return err
	}
	it.Excluded = 0
	delete(s.Excluded, itemID)
	return nil
}

// SetManualPrice implements app.Items: records the price.
func (s *Store) SetManualPrice(_ context.Context, userID, itemID int64, m domain.ManualPrice) error {
	if err := s.call("SetManualPrice"); err != nil {
		return err
	}
	if _, err := s.own(userID, itemID); err != nil {
		return err
	}
	s.Manual[itemID] = append(s.Manual[itemID], m)
	return nil
}

// Candidates implements app.Items.
func (s *Store) Candidates(_ context.Context, itemID int64, _ int) ([]domain.Product, error) {
	return s.Cands[itemID], s.call("Candidates")
}

func without(ps []domain.Product, id int64) []domain.Product {
	out := []domain.Product{}
	for _, p := range ps {
		if p.ID != id {
			out = append(out, p)
		}
	}
	return out
}
