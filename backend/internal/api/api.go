// Package api exposes the JSON HTTP API and serves the web UI.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/match"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/store"
)

type Server struct {
	DB     *store.DB
	WebDir string
	Log    *slog.Logger
}

type ctxKey int

const userKey ctxKey = 0

// DefaultUserID is used until authentication is added; every query is already scoped by user.
const DefaultUserID int64 = 1

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/stores", s.stores)
	mux.HandleFunc("GET /api/products", s.searchProducts)
	mux.HandleFunc("GET /api/products/{id}", s.product)
	mux.HandleFunc("GET /api/items", s.listItems)
	mux.HandleFunc("POST /api/items", s.createItem)
	mux.HandleFunc("PATCH /api/items/{id}", s.updateItem)
	mux.HandleFunc("DELETE /api/items/{id}", s.deleteItem)
	mux.HandleFunc("POST /api/items/{id}/products", s.linkProduct)
	mux.HandleFunc("DELETE /api/items/{id}/products/{pid}", s.unlinkProduct)
	mux.HandleFunc("GET /api/items/{id}/suggestions", s.suggestions)
	mux.HandleFunc("POST /api/items/{id}/exclusions", s.excludeProduct)
	mux.HandleFunc("DELETE /api/items/{id}/exclusions", s.clearExclusions)
	mux.HandleFunc("POST /api/items/bulk", s.bulkCreate)
	mux.HandleFunc("POST /api/items/{id}/manual-prices", s.manualPrice)
	mux.HandleFunc("GET /api/basket", s.basket)
	mux.HandleFunc("GET /api/promotions", s.promotions)
	if s.WebDir != "" {
		mux.Handle("GET /", http.FileServer(http.Dir(s.WebDir)))
	}
	return s.withUser(s.logRequests(mux))
}

func (s *Server) withUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Placeholder for auth: single user for now.
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey, DefaultUserID)))
	})
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		if s.Log != nil {
			s.Log.Debug("request", "method", r.Method, "path", r.URL.Path, "dur", time.Since(start))
		}
	})
}

func userID(r *http.Request) int64 { return r.Context().Value(userKey).(int64) }

// ---------- handlers ----------

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	runs, err := s.DB.LatestRuns(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	healthy := true
	for _, run := range runs {
		if run.Kind == "prices" && !run.Healthy {
			healthy = false
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "scrapers_healthy": healthy, "runs": runs})
}

func (s *Server) stores(w http.ResponseWriter, r *http.Request) {
	st, err := s.DB.Stores(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) searchProducts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	ps, err := s.DB.SearchProducts(r.Context(), store.SearchParams{Query: q.Get("q"), StoreID: q.Get("store"), Limit: limit})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ps)
}

func (s *Server) product(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p, err := s.DB.Product(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days <= 0 || days > 730 {
		days = 90
	}
	hist, err := s.DB.PriceHistory(r.Context(), id, days)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"product": p, "history": hist})
}

func (s *Server) comparisons(ctx context.Context, uid int64) ([]match.Comparison, error) {
	items, err := s.DB.Items(ctx, uid)
	if err != nil {
		return nil, err
	}
	out := make([]match.Comparison, len(items))
	for i, it := range items {
		out[i] = match.Compare(it)
	}
	return out, nil
}

func (s *Server) listItems(w http.ResponseWriter, r *http.Request) {
	cs, err := s.comparisons(r.Context(), userID(r))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cs)
}

func (s *Server) basket(w http.ResponseWriter, r *http.Request) {
	cs, err := s.comparisons(r.Context(), userID(r))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, match.BuildBasket(cs))
}

func (s *Server) createItem(w http.ResponseWriter, r *http.Request) {
	var in store.ItemInput
	if !readJSON(w, r, &in) || !validItem(w, in) {
		return
	}
	id, err := s.DB.CreateItem(r.Context(), userID(r), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	it, err := s.DB.Item(r.Context(), userID(r), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, match.Compare(it))
}

func (s *Server) updateItem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in store.ItemInput
	if !readJSON(w, r, &in) || !validItem(w, in) {
		return
	}
	if err := s.DB.UpdateItem(r.Context(), userID(r), id, in); err != nil {
		s.fail(w, err)
		return
	}
	it, err := s.DB.Item(r.Context(), userID(r), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, match.Compare(it))
}

func (s *Server) deleteItem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.DB.DeleteItem(r.Context(), userID(r), id); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) linkProduct(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		ProductID int64 `json:"product_id"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.ProductID <= 0 {
		writeError(w, http.StatusBadRequest, "product_id is required")
		return
	}
	if err := s.DB.LinkProduct(r.Context(), userID(r), id, in.ProductID); err != nil {
		s.fail(w, err)
		return
	}
	it, err := s.DB.Item(r.Context(), userID(r), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, match.Compare(it))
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
	if err := s.DB.UnlinkProduct(r.Context(), userID(r), id, pid); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) manualPrice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in store.ManualPriceInput
	if !readJSON(w, r, &in) {
		return
	}
	stores, err := s.DB.Stores(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	known := false
	for _, st := range stores {
		known = known || st.ID == in.StoreID
	}
	switch {
	case !known:
		writeError(w, http.StatusBadRequest, "unknown store_id")
		return
	case in.Price <= 0 || in.Price >= 10000:
		writeError(w, http.StatusBadRequest, "price must be between 0 and 10000")
		return
	case in.Unit != nil && *in.Unit != "kg" && *in.Unit != "l" && *in.Unit != "un":
		writeError(w, http.StatusBadRequest, "unit must be kg, l or un")
		return
	case (in.PerUnit || in.Quantity != nil) && in.Unit == nil:
		writeError(w, http.StatusBadRequest, "unit is required with quantity or per_unit")
		return
	case in.Quantity != nil && (*in.Quantity <= 0 || *in.Quantity > 1000):
		writeError(w, http.StatusBadRequest, "quantity must be between 0 and 1000")
		return
	case len(in.Name) > 200:
		writeError(w, http.StatusBadRequest, "name is too long")
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		it, err := s.DB.Item(r.Context(), userID(r), id)
		if err != nil {
			s.fail(w, err)
			return
		}
		in.Name = it.Name
	}
	if err := s.DB.SetManualPrice(r.Context(), userID(r), id, in); err != nil {
		s.fail(w, err)
		return
	}
	s.writeItem(w, r, id, http.StatusOK)
}

func (s *Server) excludeProduct(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		ProductID int64 `json:"product_id"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.ProductID <= 0 {
		writeError(w, http.StatusBadRequest, "product_id is required")
		return
	}
	if err := s.DB.ExcludeProduct(r.Context(), userID(r), id, in.ProductID); err != nil {
		s.fail(w, err)
		return
	}
	s.writeItem(w, r, id, http.StatusOK)
}

func (s *Server) clearExclusions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.DB.ClearExclusions(r.Context(), userID(r), id); err != nil {
		s.fail(w, err)
		return
	}
	s.writeItem(w, r, id, http.StatusOK)
}

// bulkCreate adds one item per line (or per entry of "names"), e.g. a pasted shopping list.
// Lines may start with "-", "*" or "•"; blank lines and names already on the list are skipped.
func (s *Server) bulkCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text  string   `json:"text"`
		Names []string `json:"names"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	names := append([]string{}, in.Names...)
	for _, line := range strings.Split(in.Text, "\n") {
		names = append(names, line)
	}
	existing, err := s.DB.Items(r.Context(), userID(r))
	if err != nil {
		s.fail(w, err)
		return
	}
	have := map[string]bool{}
	for _, it := range existing {
		have[strings.ToLower(it.Name)] = true
	}
	created := []int64{}
	for _, n := range names {
		n = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(n), "-*•·"))
		if n == "" || len(n) > 120 || have[strings.ToLower(n)] {
			continue
		}
		have[strings.ToLower(n)] = true
		name := n
		id, err := s.DB.CreateItem(r.Context(), userID(r), store.ItemInput{Name: &name})
		if err != nil {
			s.fail(w, err)
			return
		}
		created = append(created, id)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"created": created})
}

func (s *Server) writeItem(w http.ResponseWriter, r *http.Request, id int64, status int) {
	it, err := s.DB.Item(r.Context(), userID(r), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, status, match.Compare(it))
}

func (s *Server) suggestions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	it, err := s.DB.Item(r.Context(), userID(r), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	cands, err := s.DB.Candidates(r.Context(), id, 60)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, match.RankSuggestions(it, cands, 20))
}

func (s *Server) promotions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	ps, err := s.DB.Promotions(r.Context(), store.PromoFilter{
		UserID:         userID(r),
		FavouritesOnly: q.Get("scope") != "all",
		StoreID:        q.Get("store"),
		Limit:          limit,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ps)
}

// ---------- helpers ----------

func validItem(w http.ResponseWriter, in store.ItemInput) bool {
	if in.Preference != nil {
		switch *in.Preference {
		case "usual", "liked", "preferred":
		default:
			writeError(w, http.StatusBadRequest, "preference must be usual, liked or preferred")
			return false
		}
	}
	if in.Unit != nil {
		switch *in.Unit {
		case "", "kg", "l", "un":
		default:
			writeError(w, http.StatusBadRequest, "unit must be kg, l, un or empty")
			return false
		}
	}
	if in.Query != nil && len(*in.Query) > 2000 {
		writeError(w, http.StatusBadRequest, "query is too long")
		return false
	}
	if in.Quantity != nil && *in.Quantity < 1 {
		writeError(w, http.StatusBadRequest, "quantity must be at least 1")
		return false
	}
	if in.Name != nil && *in.Name == "" {
		writeError(w, http.StatusBadRequest, "name cannot be empty")
		return false
	}
	return true
}

func pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid "+name)
		return 0, false
	}
	return id, true
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err.Error() == "name is required" {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.Log != nil {
		s.Log.Error("request failed", "err", err)
	}
	writeError(w, http.StatusInternalServerError, "internal error")
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
