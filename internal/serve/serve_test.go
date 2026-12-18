package serve

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"

	"unwrapped/internal/store"
)

func newServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	mem := store.NewMem()
	err := store.Write(context.Background(), mem, 42, 3, map[store.Story][]byte{
		store.Summary:    []byte(`{"minutes":15930}`),
		store.TopArtists: []byte(`[{"artist":"Rina Sawayama"}]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	s := New(mem)
	return s, s.Handler()
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec
}

func TestAPublishedReportIsServedWhole(t *testing.T) {
	_, h := newServer(t)
	rec := get(h, "/wrapped/42")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status %d, type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	var got struct {
		User    uint32                    `json:"user"`
		Version int                       `json:"version"`
		Stories map[string]jsontext.Value `json:"stories"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("%v in %s", err, rec.Body)
	}
	if got.User != 42 || got.Version != 3 || len(got.Stories) != 2 {
		t.Errorf("got %+v", got)
	}
	if string(got.Stories["summary"]) != `{"minutes":15930}` {
		t.Errorf("summary = %s", got.Stories["summary"])
	}
}

func TestErrorsAreTheRightStatus(t *testing.T) {
	_, h := newServer(t)
	for path, want := range map[string]int{
		"/wrapped/43":         http.StatusNotFound,
		"/wrapped/abc":        http.StatusBadRequest,
		"/wrapped/-1":         http.StatusBadRequest,
		"/wrapped/4294967296": http.StatusBadRequest, // past the largest user ID
		"/healthz":            http.StatusNoContent,
	} {
		if got := get(h, path).Code; got != want {
			t.Errorf("%s: status %d, want %d", path, got, want)
		}
	}
}

func opened(t *testing.T, h http.Handler) int64 {
	t.Helper()
	rec := get(h, "/opened")
	var v struct {
		Opened int64 `json:"opened"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v.Opened
}

// Opens are counted as they happen but shown from the snapshot, so the number a
// screen sees only moves when the snapshot is refreshed.
func TestTheCounterCountsOpensAndShowsASnapshot(t *testing.T) {
	s, h := newServer(t)
	if got := opened(t, h); got != 0 {
		t.Fatalf("before anything: %d", got)
	}
	for range 5 {
		get(h, "/wrapped/42")
	}
	get(h, "/wrapped/43") // a miss is not an open
	if got := opened(t, h); got != 0 {
		t.Errorf("shown %d before a refresh, want the old snapshot (0)", got)
	}
	s.Shown.Refresh()
	if got := opened(t, h); got != 5 {
		t.Errorf("shown %d after a refresh, want 5", got)
	}
	if cc := get(h, "/opened").Header().Get("Cache-Control"); cc == "" {
		t.Error("the counter response should be cacheable for a moment")
	}
}
