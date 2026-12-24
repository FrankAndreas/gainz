// Package api is the HTTP API, with the routes, status codes and bodies of the former Python backend.
package api

import (
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/frankandreas/family-hub/go/hub"

	"github.com/frankandreas/gainz/backend/internal/people"
	"github.com/frankandreas/gainz/backend/internal/store"
)

// Deps is what the API works with.
type Deps struct {
	Store *store.Store
	Hub   *hub.Client
	// People are the tracker's people, from the hub.
	People *people.People
	// Now is the clock (nil: time.Now).
	Now func() time.Time
}

type server struct{ Deps }

type route struct {
	method, path string
	handler      http.HandlerFunc
}

// New is the API's handler. A GET route answers HEAD too.
func New(deps Deps) http.Handler {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	s := &server{Deps: deps}
	return handler(s.routes())
}

// routes are the API's, in the former Python backend's order: a 405's Allow names the first method of its path, as
// FastAPI's does.
func (s *server) routes() []route {
	return []route{
		{http.MethodGet, "/{$}", s.root},
		{http.MethodGet, "/health", s.health},
		{http.MethodGet, "/hub", s.hubLinks},
		{http.MethodGet, "/me", s.withPerson(s.me)},
		{http.MethodGet, "/exercises", s.withPerson(s.exercises)},
		{http.MethodPost, "/workouts", s.withPerson(s.logWorkout)},
		{http.MethodGet, "/workouts", s.withPerson(s.workoutDates)},
		{http.MethodGet, "/records", s.withPerson(s.records)},
		{http.MethodGet, "/workouts/{date}", oneSegment(s.withPerson(s.workout))},
	}
}

// handler serves the routes, with FastAPI's answers for an unknown path (404) and a wrong method (405).
func handler(routes []route) http.Handler {
	mux := http.NewServeMux()
	seen := map[string]bool{}
	for _, r := range routes {
		mux.HandleFunc(r.method+" "+r.path, r.handler)
		if !seen[r.path] {
			seen[r.path] = true
			mux.HandleFunc(r.path, notAllowed(r.method))
		}
	}
	mux.HandleFunc("/", notFound)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The mux would redirect an unclean path (and it serves none with a slash at the end): no such address here
		if p := r.URL.EscapedPath(); p != path.Clean(p) {
			notFound(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func notFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, "Not Found")
}

func notAllowed(allow string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Allow", allow)
		writeError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
	}
}

func (s *server) root(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"message": "Fitness Tracker API", "version": "0.1.0"})
}

func (s *server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// oneSegment answers 404 for a {date} with an encoded slash: Starlette decodes the address before it matches it.
func oneSegment(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.PathValue("date"), "/") {
			notFound(w, r)
			return
		}
		next(w, r)
	}
}
