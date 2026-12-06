// Package httpapi is the HTTP delivery layer: it decodes requests, calls one use case in package
// app, and encodes the result as JSON. It also serves the static web UI.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
)

// Server routes /api/* to the shopping use cases.
type Server struct {
	App    *app.Shopping
	WebDir string // static UI; empty to serve the API only
	Log    *slog.Logger
}

type ctxKey int

const userKey ctxKey = 0

// DefaultUserID is used until authentication is added; every query is already scoped by user.
const DefaultUserID int64 = 1

// Routes returns the HTTP handler.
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
	return withUser(s.logRequests(mux))
}

func withUser(next http.Handler) http.Handler {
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

// respond writes v mapped by f, or the error.
func respond[T, U any](s *Server, w http.ResponseWriter, status int, v T, err error, f func(T) U) {
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, status, f(v))
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	var invalid *domain.ValidationError
	switch {
	case errors.Is(err, domain.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.As(err, &invalid):
		writeError(w, http.StatusBadRequest, invalid.Msg)
	default:
		if s.Log != nil {
			s.Log.Error("request failed", "err", err)
		}
		writeError(w, http.StatusInternalServerError, "internal error")
	}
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

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
