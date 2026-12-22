package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/frankandreas/family-hub/go/hub"
	"github.com/frankandreas/family-hub/go/hub/fakehub"

	"github.com/frankandreas/gainz/backend-go/internal/api"
	"github.com/frankandreas/gainz/backend-go/internal/people"
	"github.com/frankandreas/gainz/backend-go/internal/store"
)

// testApp is the API on a data folder and with a family hub of its own (backend/conftest.py). Invented people only:
// the repository is public.
type testApp struct {
	t       *testing.T
	dir     string
	store   *store.Store
	client  *hub.Client
	fake    *fakehub.Hub
	people  *people.People
	handler http.Handler
}

func newTestApp(t *testing.T) *testApp {
	t.Helper()
	t.Setenv("HUB_APP_KEY", "")
	dir := t.TempDir()
	s := store.New(dir)
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	client := &hub.Client{DefaultAppKey: "fitness"}
	p := people.New(s, client)
	return &testApp{
		t: t, dir: dir, store: s, client: client, fake: fakehub.New(client, p.Forget), people: p,
		handler: api.New(api.Deps{Store: s, Hub: client, People: p}),
	}
}

// bearer is the header of the hub login with this token.
func bearer(token string) http.Header { return http.Header{"Authorization": {"Bearer " + token}} }

// login is the headers of that person's hub login, adding them to the hub first if needed.
func (a *testApp) login(name string, opts ...fakehub.Option) http.Header {
	if _, there := a.fake.Person(name); !there {
		a.fake.Add(name, "", opts...)
	}
	return bearer(fakehub.Token(name))
}

// do sends a request; body (if not nil) goes as JSON. It may be called from several goroutines at once.
func (a *testApp) do(method, path string, body any, h http.Header) *httptest.ResponseRecorder {
	if body == nil {
		return a.send(method, path, "", h)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		a.t.Error(err)
	}
	h = h.Clone()
	if h == nil {
		h = http.Header{}
	}
	h.Set("Content-Type", "application/json")
	return a.send(method, path, string(raw), h)
}

// send sends a request with the body as it is.
func (a *testApp) send(method, path, body string, h http.Header) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for name, values := range h {
		for _, value := range values {
			r.Header.Add(name, value)
		}
	}
	w := httptest.NewRecorder()
	a.handler.ServeHTTP(w, r)
	return w
}

// nameIs changes a hub person's name, for fakehub's Edit.
func nameIs(name string) func(*hub.Person) { return func(p *hub.Person) { p.Name = name } }
