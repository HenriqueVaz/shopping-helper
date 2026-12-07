package httpapi

import (
	"net/http"
	"strconv"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
)

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	h, err := s.App.Health(r.Context())
	respond(s, w, http.StatusOK, h, err, toHealth)
}

func (s *Server) stores(w http.ResponseWriter, r *http.Request) {
	st, err := s.App.Stores(r.Context())
	respond(s, w, http.StatusOK, st, err, func(v []domain.Store) []storeJSON { return mapSlice(v, toStore) })
}

func (s *Server) searchProducts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	ps, err := s.App.SearchProducts(r.Context(), app.ProductQuery{Text: q.Get("q"), StoreID: q.Get("store"), Limit: limit})
	respond(s, w, http.StatusOK, ps, err, products)
}

func (s *Server) product(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	d, err := s.App.ProductDetail(r.Context(), id, days)
	respond(s, w, http.StatusOK, d, err, toProductDetail)
}

func (s *Server) listItems(w http.ResponseWriter, r *http.Request) {
	cs, err := s.App.ShoppingList(r.Context(), userID(r))
	respond(s, w, http.StatusOK, cs, err, func(v []domain.Comparison) []comparisonJSON { return mapSlice(v, toComparison) })
}

func (s *Server) basket(w http.ResponseWriter, r *http.Request) {
	b, err := s.App.Basket(r.Context(), userID(r))
	respond(s, w, http.StatusOK, b, err, toBasket)
}

func (s *Server) createItem(w http.ResponseWriter, r *http.Request) {
	var in itemRequest
	if !readJSON(w, r, &in) {
		return
	}
	c, err := s.App.CreateItem(r.Context(), userID(r), in.toDomain())
	respond(s, w, http.StatusCreated, c, err, toComparison)
}

func (s *Server) updateItem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in itemRequest
	if !readJSON(w, r, &in) {
		return
	}
	c, err := s.App.UpdateItem(r.Context(), userID(r), id, in.toDomain())
	respond(s, w, http.StatusOK, c, err, toComparison)
}

func (s *Server) deleteItem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	s.noContent(w, s.App.DeleteItem(r.Context(), userID(r), id))
}

func (s *Server) linkProduct(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in productRef
	if !readJSON(w, r, &in) {
		return
	}
	c, err := s.App.LinkProduct(r.Context(), userID(r), id, in.ProductID)
	respond(s, w, http.StatusOK, c, err, toComparison)
}

func (s *Server) unlinkProduct(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	pid, ok := pathID(w, r, "pid")
	if !ok {
		return
	}
	s.noContent(w, s.App.UnlinkProduct(r.Context(), userID(r), id, pid))
}

func (s *Server) manualPrice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in manualPriceRequest
	if !readJSON(w, r, &in) {
		return
	}
	c, err := s.App.SetManualPrice(r.Context(), userID(r), id, in.toDomain())
	respond(s, w, http.StatusOK, c, err, toComparison)
}

func (s *Server) excludeProduct(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in productRef
	if !readJSON(w, r, &in) {
		return
	}
	c, err := s.App.ExcludeProduct(r.Context(), userID(r), id, in.ProductID)
	respond(s, w, http.StatusOK, c, err, toComparison)
}

func (s *Server) clearExclusions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	c, err := s.App.ClearExclusions(r.Context(), userID(r), id)
	respond(s, w, http.StatusOK, c, err, toComparison)
}

// bulkCreate adds one item per line (or per entry of "names"), e.g. a pasted shopping list.
func (s *Server) bulkCreate(w http.ResponseWriter, r *http.Request) {
	var in bulkRequest
	if !readJSON(w, r, &in) {
		return
	}
	ids, err := s.App.AddShoppingList(r.Context(), userID(r), in.Text, in.Names)
	respond(s, w, http.StatusCreated, ids, err, func(v []int64) bulkResponse { return bulkResponse{Created: v} })
}

func (s *Server) suggestions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	ps, err := s.App.Suggestions(r.Context(), userID(r), id)
	respond(s, w, http.StatusOK, ps, err, products)
}

func (s *Server) promotions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	ps, err := s.App.Promotions(r.Context(), app.PromoFilter{
		UserID:         userID(r),
		FavouritesOnly: q.Get("scope") != "all",
		StoreID:        q.Get("store"),
		Limit:          limit,
	})
	respond(s, w, http.StatusOK, ps, err, products)
}

func (s *Server) noContent(w http.ResponseWriter, err error) {
	if err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func products(v []domain.Product) []productJSON { return mapSlice(v, toProduct) }
