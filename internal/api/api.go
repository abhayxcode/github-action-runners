package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/blaze-ci/blaze/internal/storage"
)

type API struct {
	store *storage.Store
}

func New(store *storage.Store) *API {
	return &API{store: store}
}

func (a *API) Mount(r chi.Router) {
	r.Get("/api/runners", a.listRunners)
	r.Get("/api/jobs", a.listJobs)
}

func (a *API) listRunners(w http.ResponseWriter, r *http.Request) {
	limit := parseLimit(r, 100)
	runners, err := a.store.ListRunners(r.Context(), limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, runners)
}

func (a *API) listJobs(w http.ResponseWriter, r *http.Request) {
	limit := parseLimit(r, 100)
	events, err := a.store.ListJobEvents(r.Context(), limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, events)
}

func parseLimit(r *http.Request, def int) int {
	if s := r.URL.Query().Get("limit"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 && n <= 1000 {
			return n
		}
	}
	return def
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
