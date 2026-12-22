package api

import "net/http"

// NewWithStandIns is New with a route behind the login for GET /exercises and POST /workouts, which the login's tests
// ask and which aren't there yet. Once New has them, the mux panics on the second one: then this goes.
func NewWithStandIns(deps Deps) http.Handler {
	s := &server{Deps: deps}
	ok := s.withPerson(func(w http.ResponseWriter, _ *http.Request, p Person) {
		writeJSON(w, http.StatusOK, map[string]string{"id": p.ID})
	})
	refused := s.withPerson(func(w http.ResponseWriter, _ *http.Request, _ Person) {
		writeError(w, http.StatusNotFound, "Exercise not found")
	})
	return handler(append(s.routes(),
		route{http.MethodGet, "/exercises", ok},
		route{http.MethodPost, "/workouts", ok},
		route{http.MethodGet, "/refused", refused},
	))
}
