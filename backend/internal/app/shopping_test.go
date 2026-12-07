package app_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/app/apptest"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
)

var (
	ctx     = context.Background()
	errBoom = errors.New("boom")
	now     = time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
)

const user int64 = 1

func ptr[T any](v T) *T { return &v }

func newApp() (*app.Shopping, *apptest.Store) {
	f := apptest.New()
	a := app.NewShopping(f, f)
	a.Now = func() time.Time { return now }
	return a, f
}

func money(s string) domain.Decimal {
	d, ok := domain.ParseDecimal(s)
	if !ok {
		panic(s)
	}
	return d
}

func priced(id int64, store string, price string) domain.Product {
	p := money(price)
	return domain.Product{ID: id, StoreID: store, Latest: &domain.Price{Price: &p, Available: true}}
}

func wantErr(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}
}

func TestHealth(t *testing.T) {
	a, f := newApp()
	done := now.Add(-time.Hour)
	f.Runs = []domain.RunStatus{{StoreID: "lidl", Kind: "prices", StartedAt: done, FinishedAt: &done}}
	h, err := a.Health(ctx)
	if err != nil || !h.ScrapersHealthy || !h.Runs[0].Healthy {
		t.Fatalf("got %+v, %v", h, err)
	}
	f.Runs[0].FinishedAt = nil
	if h, _ := a.Health(ctx); h.ScrapersHealthy {
		t.Fatal("unfinished run should be unhealthy")
	}
	f.Fail["LatestRuns"] = errBoom
	if _, err := a.Health(ctx); !errors.Is(err, errBoom) {
		t.Fatalf("got %v", err)
	}
}

func TestStores(t *testing.T) {
	a, _ := newApp()
	st, err := a.Stores(ctx)
	if err != nil || len(st) != 4 {
		t.Fatalf("got %v, %v", st, err)
	}
}

func TestSearchProducts(t *testing.T) {
	a, f := newApp()
	f.Products[1] = priced(1, "lidl", "1")
	got, err := a.SearchProducts(ctx, app.ProductQuery{Text: "  ", Limit: 5})
	if err != nil || len(got) != 0 || len(f.Calls) != 0 {
		t.Fatalf("blank query should not search: %v %v %v", got, err, f.Calls)
	}
	for _, c := range []struct{ in, want int }{{0, 30}, {101, 30}, {-1, 30}, {100, 100}, {7, 7}} {
		if _, err := a.SearchProducts(ctx, app.ProductQuery{Text: " leite ", Limit: c.in}); err != nil {
			t.Fatal(err)
		}
		if f.LastSearch.Limit != c.want || f.LastSearch.Text != "leite" {
			t.Errorf("limit %d: searched %+v", c.in, f.LastSearch)
		}
	}
}

func TestProductDetail(t *testing.T) {
	a, f := newApp()
	f.Products[1] = priced(1, "lidl", "1")
	f.History[1] = []domain.Price{{}, {}}
	d, err := a.ProductDetail(ctx, 1, 0)
	if err != nil || d.Product.ID != 1 || len(d.History) != 2 || f.LastDays != 90 {
		t.Fatalf("got %+v, %v, days %d", d, err, f.LastDays)
	}
	if _, err := a.ProductDetail(ctx, 1, 731); err != nil || f.LastDays != 90 {
		t.Fatalf("days %d", f.LastDays)
	}
	if _, err := a.ProductDetail(ctx, 1, 30); err != nil || f.LastDays != 30 {
		t.Fatalf("days %d", f.LastDays)
	}
	if _, err := a.ProductDetail(ctx, 2, 30); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	f.Fail["PriceHistory"] = errBoom
	if _, err := a.ProductDetail(ctx, 1, 30); !errors.Is(err, errBoom) {
		t.Fatalf("got %v", err)
	}
}

func TestPromotions(t *testing.T) {
	a, f := newApp()
	p := priced(1, "lidl", "1")
	p.Latest.OnPromo = true
	f.Products[1], f.Products[2] = p, priced(2, "lidl", "2")
	got, err := a.Promotions(ctx, app.PromoFilter{UserID: user, Limit: 600})
	if err != nil || len(got) != 1 || f.LastPromo.Limit != 200 {
		t.Fatalf("got %v, %v, %+v", got, err, f.LastPromo)
	}
	if _, _ = a.Promotions(ctx, app.PromoFilter{Limit: 500}); f.LastPromo.Limit != 500 {
		t.Fatalf("limit %d", f.LastPromo.Limit)
	}
}

func TestShoppingListAndBasket(t *testing.T) {
	a, f := newApp()
	f.AddItem(user, domain.Item{Name: "Leite", Quantity: 2, Products: []domain.Product{priced(1, "lidl", "1"), priced(2, "auchan", "1.5")}})
	f.AddItem(2, domain.Item{Name: "someone else's"})
	cs, err := a.ShoppingList(ctx, user)
	if err != nil || len(cs) != 1 || cs[0].Cheapest.Product.StoreID != "lidl" {
		t.Fatalf("got %+v, %v", cs, err)
	}
	b, err := a.Basket(ctx, user)
	if err != nil || b.BestMix.String() != "2" || len(b.Stores) != 2 {
		t.Fatalf("got %+v, %v", b, err)
	}
	f.Fail["Items"] = errBoom
	if _, err := a.Basket(ctx, user); !errors.Is(err, errBoom) {
		t.Fatalf("got %v", err)
	}
	if _, err := a.Item(ctx, user, 1); !errors.Is(err, errBoom) {
		t.Fatalf("got %v", err)
	}
}

func TestCreateItem(t *testing.T) {
	a, f := newApp()
	f.Products[7] = priced(7, "lidl", "3")
	c, err := a.CreateItem(ctx, user, domain.ItemInput{Name: ptr("Azeite"), ProductIDs: []int64{7}})
	if err != nil || c.Item.Name != "Azeite" || c.Item.Preference != "usual" || c.Item.Quantity != 1 || c.Cheapest.Product.ID != 7 {
		t.Fatalf("got %+v, %v", c, err)
	}
	_, err = a.CreateItem(ctx, user, domain.ItemInput{})
	wantErr(t, err, "name is required")
	f.Fail["CreateItem"] = errBoom
	if _, err := a.CreateItem(ctx, user, domain.ItemInput{Name: ptr("x")}); !errors.Is(err, errBoom) {
		t.Fatalf("got %v", err)
	}
}

func TestUpdateAndDeleteItem(t *testing.T) {
	a, f := newApp()
	id := f.AddItem(user, domain.Item{Name: "Leite", Quantity: 1})
	c, err := a.UpdateItem(ctx, user, id, domain.ItemInput{Quantity: ptr(6)})
	if err != nil || c.Item.Quantity != 6 {
		t.Fatalf("got %+v, %v", c, err)
	}
	_, err = a.UpdateItem(ctx, user, id, domain.ItemInput{Unit: ptr("g")})
	wantErr(t, err, "unit must be kg, l, un or empty")
	if _, err := a.UpdateItem(ctx, 2, id, domain.ItemInput{}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("other user's item: %v", err)
	}
	if err := a.DeleteItem(ctx, user, id); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Item(ctx, user, id); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("deleted item: %v", err)
	}
}

func TestLinkUnlinkExclude(t *testing.T) {
	a, f := newApp()
	f.Products[1], f.Products[2] = priced(1, "lidl", "1"), priced(2, "auchan", "2")
	id := f.AddItem(user, domain.Item{Name: "Leite", Quantity: 1})

	_, err := a.LinkProduct(ctx, user, id, 0)
	wantErr(t, err, "product_id is required")
	_, err = a.ExcludeProduct(ctx, user, id, -1)
	wantErr(t, err, "product_id is required")

	c, err := a.LinkProduct(ctx, user, id, 1)
	if err != nil || len(c.Item.Products) != 1 {
		t.Fatalf("link: %+v, %v", c, err)
	}
	if _, err := a.LinkProduct(ctx, user, id, 2); err != nil {
		t.Fatal(err)
	}
	if err := a.UnlinkProduct(ctx, user, id, 2); err != nil {
		t.Fatal(err)
	}
	c, err = a.ExcludeProduct(ctx, user, id, 1)
	if err != nil || len(c.Item.Products) != 0 || c.Item.Excluded != 1 {
		t.Fatalf("exclude: %+v, %v", c, err)
	}
	c, err = a.ClearExclusions(ctx, user, id)
	if err != nil || c.Item.Excluded != 0 {
		t.Fatalf("clear: %+v, %v", c, err)
	}
	for _, m := range []string{"LinkProduct", "ExcludeProduct", "ClearExclusions"} {
		f.Fail[m] = errBoom
	}
	if _, err := a.LinkProduct(ctx, user, id, 1); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
	if _, err := a.ExcludeProduct(ctx, user, id, 1); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
	if _, err := a.ClearExclusions(ctx, user, id); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
}

func TestSetManualPrice(t *testing.T) {
	a, f := newApp()
	id := f.AddItem(user, domain.Item{Name: "Tomate", Quantity: 1})

	if _, err := a.SetManualPrice(ctx, user, id, domain.ManualPrice{StoreID: "lidl", Price: money("1.99"), Name: "  "}); err != nil {
		t.Fatal(err)
	}
	if got := f.Manual[id][0].Name; got != "Tomate" {
		t.Fatalf("blank name should default to the item's: %q", got)
	}
	if _, err := a.SetManualPrice(ctx, user, id, domain.ManualPrice{StoreID: "lidl", Price: money("1.5"), Name: " Tomate rama "}); err != nil {
		t.Fatal(err)
	}
	if got := f.Manual[id][1].Name; got != "Tomate rama" {
		t.Fatalf("name = %q", got)
	}
	_, err := a.SetManualPrice(ctx, user, id, domain.ManualPrice{StoreID: "nope", Price: money("1")})
	wantErr(t, err, "unknown store_id")
	if _, err := a.SetManualPrice(ctx, user, 99, domain.ManualPrice{StoreID: "lidl", Price: money("1")}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown item: %v", err)
	}
	f.Fail["SetManualPrice"] = errBoom
	if _, err := a.SetManualPrice(ctx, user, id, domain.ManualPrice{StoreID: "lidl", Price: money("1"), Name: "x"}); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
	f.Fail["Stores"] = errBoom
	if _, err := a.SetManualPrice(ctx, user, id, domain.ManualPrice{StoreID: "lidl", Price: money("1")}); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
}

func TestAddShoppingList(t *testing.T) {
	a, f := newApp()
	f.AddItem(user, domain.Item{Name: "Leite"})
	ids, err := a.AddShoppingList(ctx, user, "- leite\n* Arroz\n\nMassa", []string{"Café"})
	if err != nil || len(ids) != 3 {
		t.Fatalf("got %v, %v", ids, err)
	}
	items, _ := f.Items(ctx, user)
	var names []string
	for _, it := range items {
		names = append(names, it.Name)
	}
	if !reflect.DeepEqual(names, []string{"Leite", "Café", "Arroz", "Massa"}) {
		t.Fatalf("names = %q", names)
	}
	f.Fail["CreateItem"] = errBoom
	if _, err := a.AddShoppingList(ctx, user, "Pão", nil); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
	f.Fail["Items"] = errBoom
	if _, err := a.AddShoppingList(ctx, user, "Pão", nil); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
}

func TestSuggestions(t *testing.T) {
	a, f := newApp()
	id := f.AddItem(user, domain.Item{Name: "Leite"})
	f.Cands[id] = []domain.Product{{ID: 5, Score: 0.4}, {ID: 6, MatchedBy: "barcode"}}
	got, err := a.Suggestions(ctx, user, id)
	if err != nil || len(got) != 2 || got[0].ID != 6 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := a.Suggestions(ctx, user, 99); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal(err)
	}
	f.Fail["Candidates"] = errBoom
	if _, err := a.Suggestions(ctx, user, id); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
}
