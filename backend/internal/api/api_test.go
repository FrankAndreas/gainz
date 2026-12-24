package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/frankandreas/family-hub/go/hub"

	"github.com/frankandreas/gainz/backend/internal/api"
	"github.com/frankandreas/gainz/backend/internal/store"
)

// newApp is the API on a data folder of its own, as after a first start.
func newApp(t *testing.T) http.Handler {
	t.Helper()
	s := store.New(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	return api.New(api.Deps{Store: s, Hub: &hub.Client{DefaultAppKey: "fitness"}})
}

func request(t *testing.T, app http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

// answers checks the status and, by value, the JSON body.
func answers(t *testing.T, w *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	var got, want any
	if err := json.Unmarshal([]byte(body), &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("body %q: %v", w.Body, err)
	}
	if w.Code != status || !reflect.DeepEqual(got, want) {
		t.Errorf("%d %s, want %d %s", w.Code, w.Body, status, body)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type %q", ct)
	}
}

func TestRoot(t *testing.T) {
	answers(t, request(t, newApp(t), "GET", "/"), 200, `{"message": "Fitness Tracker API", "version": "0.1.0"}`)
}

func TestHealth(t *testing.T) {
	answers(t, request(t, newApp(t), "GET", "/health"), 200, `{"status": "ok"}`)
}

func TestAnUnknownPathIsNotFound(t *testing.T) {
	app := newApp(t)
	// Also an extra slash and unclean paths, which the mux would redirect
	for _, path := range []string{"/nope", "/health/", "//health", "/a/../health", "/health/."} {
		for _, method := range []string{"GET", "POST"} {
			answers(t, request(t, app, method, path), 404, `{"detail": "Not Found"}`)
		}
	}
}

func TestAWrongMethodIsNotAllowed(t *testing.T) {
	app := newApp(t)
	for _, c := range []struct{ method, path string }{
		{"POST", "/health"}, {"DELETE", "/health"}, {"OPTIONS", "/health"}, {"POST", "/"}, {"PUT", "/"},
	} {
		w := request(t, app, c.method, c.path)
		answers(t, w, 405, `{"detail": "Method Not Allowed"}`)
		if allow := w.Header().Get("Allow"); allow != "GET" {
			t.Errorf("%s %s: Allow %q", c.method, c.path, allow)
		}
	}
}

func TestHeadWorksWhereGetDoes(t *testing.T) {
	app := newApp(t)
	for _, path := range []string{"/", "/health"} {
		if w := request(t, app, "HEAD", path); w.Code != 200 {
			t.Errorf("HEAD %s: %d", path, w.Code)
		}
	}
}

// As Starlette: the Allow of a path with two methods names the first one of the former Python backend.
func TestAllowNamesTheFirstMethodOfThePath(t *testing.T) {
	app := newApp(t)
	for path, want := range map[string]string{
		"/workouts": "POST", "/exercises": "GET", "/records": "GET", "/workouts/2026-01-05": "GET",
	} {
		w := request(t, app, "DELETE", path)
		answers(t, w, 405, `{"detail": "Method Not Allowed"}`)
		if allow := w.Header().Get("Allow"); allow != want {
			t.Errorf("%s: Allow %q, want %q", path, allow, want)
		}
	}
}
