// Package serve is the HTTP service that shows a user their Wrapped and the
// global "people have opened their Wrapped" counter.
package serve

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"log"
	"net/http"
	"strconv"

	"unwrapped/internal/counter"
	"unwrapped/internal/store"
)

// Server answers requests from a store and a pair of counters.
type Server struct {
	Store store.Store
	// Opens is bumped on every report served, on a shard chosen by user.
	Opens *counter.Sharded
	// Shown is what the counter endpoint reports: a snapshot of Opens that is
	// refreshed on a timer, so reading it never touches the shards.
	Shown *counter.Cached
}

func New(s store.Store) *Server {
	opens := counter.NewSharded(64)
	return &Server{Store: s, Opens: opens, Shown: counter.NewCached(opens)}
}

// Handler routes the three endpoints.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /wrapped/{user}", s.wrapped)
	mux.HandleFunc("GET /opened", s.opened)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	return mux
}

type wrappedResponse struct {
	User    uint32                         `json:"user"`
	Version int                            `json:"version"`
	Stories map[store.Story]jsontext.Value `json:"stories"`
}

func (s *Server) wrapped(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(r.PathValue("user"), 10, 32)
	if err != nil {
		http.Error(w, "user must be a number", http.StatusBadRequest)
		return
	}
	user := uint32(id)

	report, err := s.Store.Get(r.Context(), user)
	switch {
	case errors.Is(err, store.ErrNotPublished):
		http.Error(w, "no Wrapped for this user", http.StatusNotFound)
		return
	case err != nil:
		// An incomplete report means the write order was broken: worth a log line,
		// but the user sees an error, never half a report.
		log.Printf("user %d: %v", user, err)
		http.Error(w, "something went wrong", http.StatusInternalServerError)
		return
	}

	resp := wrappedResponse{User: user, Version: report.Version, Stories: make(map[store.Story]jsontext.Value, len(report.Stories))}
	for name, body := range report.Stories {
		resp.Stories[name] = body
	}
	s.Opens.Add(1, int(user))

	w.Header().Set("Content-Type", "application/json")
	if err := json.MarshalWrite(w, resp, json.Deterministic(true)); err != nil {
		log.Printf("user %d: write response: %v", user, err)
	}
}

func (s *Server) opened(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	// A counter that is a second behind is fine, and a cache lets everyone reload it.
	w.Header().Set("Cache-Control", "public, max-age=1")
	_ = json.MarshalWrite(w, map[string]int64{"opened": s.Shown.Value()})
}
