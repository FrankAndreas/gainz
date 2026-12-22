package api

// Who is logged in: the family hub's login (backend/auth.py).
//
// At home the browser sends the hub's cookie hub_session (set for local.<domain>, so every family app gets it); tests
// and scripts may send the same token as "Authorization: Bearer". The tracker is home only: a request that came through
// the Cloudflare tunnel (it carries Cf-Connecting-Ip) is no login, whatever else it carries. Neither the cookie nor the
// token belongs in a log: each is a hub login.

import (
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/frankandreas/family-hub/go/hub"
)

const (
	cookieName = "hub_session"
	// With the cookie, a change must carry this header: another page on the family's domain can make the browser send
	// the cookie, but not a custom header
	csrfHeader   = "X-Requested-With"
	csrfValue    = "fitness"
	renewHeader  = "X-Hub-Renew"
	tunnelHeader = "Cf-Connecting-Ip"
)

// Person is the logged-in person: their local id (the workouts folder), and their name and look from the hub.
type Person struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Theme string `json:"theme"`
}

// refusal is why a request has no person: the status and the code of the answer.
type refusal struct {
	status int
	code   string
}

func (r *refusal) Error() string { return r.code }

var (
	errNotLoggedIn    = &refusal{http.StatusUnauthorized, "not_logged_in"}
	errCSRF           = &refusal{http.StatusForbidden, "csrf"}
	errNoAccess       = &refusal{http.StatusForbidden, "no_access"}
	errHubUnavailable = &refusal{http.StatusServiceUnavailable, "hub_unavailable"}
)

// withPerson puts the login before handle: without a person the request gets the login's answer.
func (s *server) withPerson(handle func(http.ResponseWriter, *http.Request, Person)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		person, renew, err := s.currentPerson(r)
		var refused *refusal
		switch {
		case errors.As(err, &refused):
			if refused.status == http.StatusUnauthorized {
				w.Header().Set("WWW-Authenticate", "Bearer")
			}
			writeError(w, refused.status, map[string]string{"code": refused.code})
		case err != nil:
			slog.Error("The login failed", "error", err)
			writeError(w, http.StatusInternalServerError, "Internal Server Error")
		default:
			if renew {
				w = renewing{w}
			}
			handle(w, r, person)
		}
	}
}

// renewing asks the page to renew the hub login (it is in its last week) by sending the browser once through the hub.
// As in FastAPI, only an answer that went well asks for it.
type renewing struct{ http.ResponseWriter }

func (w renewing) WriteHeader(status int) {
	if status < http.StatusBadRequest {
		w.Header().Set(renewHeader, "1")
	}
	w.ResponseWriter.WriteHeader(status)
}

// Unwrap lets http.ResponseController reach the server's writer.
func (w renewing) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// currentPerson is the person behind the request's hub login, and whether that login is to be renewed. A *refusal is
// the login's answer; any other error is a 500.
func (s *server) currentPerson(r *http.Request) (Person, bool, error) {
	if _, outside := r.Header[tunnelHeader]; outside {
		return Person{}, false, errNotLoggedIn
	}
	login, fromCookie := requestLogin(r)
	if login == nil {
		return Person{}, false, errNotLoggedIn
	}
	safe := r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions
	if fromCookie && !safe && r.Header.Get(csrfHeader) != csrfValue {
		return Person{}, false, errCSRF
	}
	person, renew, err := s.resolve(*login)
	if errors.Is(err, hub.ErrUnavailable) {
		slog.Warn("The family hub can't be reached", "error", err)
		err = errHubUnavailable
	}
	return person, renew, err
}

// resolve asks the hub whose login it is and finds them in the people kept here.
func (s *server) resolve(login hub.Login) (Person, bool, error) {
	session, err := s.Hub.Session(login)
	if err != nil {
		return Person{}, false, err
	}
	if session.Person == nil {
		return Person{}, false, errNotLoggedIn
	}
	if !session.Access {
		return Person{}, false, errNoAccess
	}
	if err := s.People.Refresh(login, false); err != nil {
		return Person{}, false, err
	}
	found, err := s.People.Entry(session.Person.ID)
	if err != nil {
		return Person{}, false, err
	}
	if found == nil || found.Name != session.Person.Name {
		// Given access a moment ago, or renamed: the people kept here may be older than that. A name that still differs
		// afterwards is the client's kept session (up to a minute old), not a reason to refuse
		if err := s.People.Refresh(login, true); err != nil {
			return Person{}, false, err
		}
		if found, err = s.People.Entry(session.Person.ID); err != nil {
			return Person{}, false, err
		}
	}
	if found == nil {
		// Another request of theirs was refreshing at the same moment: wait for it, then look again
		s.People.WaitForRunning(hub.TimeoutSeconds * time.Second)
		if found, err = s.People.Entry(session.Person.ID); err != nil {
			return Person{}, false, err
		}
	}
	if found == nil {
		return Person{}, false, errNoAccess
	}
	return Person{ID: found.ID, Name: found.Name, Theme: session.Person.Theme}, session.Renew, nil
}

// requestLogin is the request's hub login (nil: none), and whether it came as the cookie (then a change needs the
// header).
func requestLogin(r *http.Request) (*hub.Login, bool) {
	scheme, value, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if value = strings.TrimSpace(value); strings.EqualFold(scheme, "bearer") && value != "" {
		return &hub.Login{Token: value}, false
	}
	if value = sessionCookie(r); value != "" {
		return &hub.Login{Token: value}, true
	}
	return nil, false
}

// sessionCookie is the hub's cookie as Starlette reads it, where r.Cookie would differ: of several the last counts.
func sessionCookie(r *http.Request) string {
	found := ""
	for _, header := range r.Header.Values("Cookie") {
		for chunk := range strings.SplitSeq(header, ";") {
			// Without "=" it is a value without a name to Starlette
			name, value, ok := strings.Cut(chunk, "=")
			if ok && strings.TrimSpace(name) == cookieName {
				found = unquote(strings.TrimSpace(value))
			}
		}
	}
	return found
}

var escaped = regexp.MustCompile(`\\(?:[0-3][0-7][0-7]|.)`)

// unquote is Python's http.cookies._unquote: a value in double quotes loses them and its backslashes.
func unquote(value string) string {
	if len(value) < 2 || value[0] != '"' || value[len(value)-1] != '"' {
		return value
	}
	return escaped.ReplaceAllStringFunc(value[1:len(value)-1], func(found string) string {
		// The length alone would also fit a backslash before a character of three bytes
		if len(found) == 4 && found[1] >= '0' && found[1] <= '3' {
			n, _ := strconv.ParseUint(found[1:], 8, 8) // three octal digits below 0o400
			return string([]byte{byte(n)})
		}
		return found[1:]
	})
}

// hubLinks says where the family hub is, for the page: its login, and its logout (which ends the login for every app).
func (s *server) hubLinks(w http.ResponseWriter, _ *http.Request) {
	login := s.Hub.PublicURL()
	writeJSON(w, http.StatusOK, map[string]string{"login_url": login, "logout_url": login + "/logout"})
}

func (s *server) me(w http.ResponseWriter, _ *http.Request, person Person) {
	writeJSON(w, http.StatusOK, person)
}
