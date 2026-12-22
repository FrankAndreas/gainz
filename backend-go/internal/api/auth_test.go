// The tests of backend/test_hub_login.py's TestLogin, and more. TestOwnWorkouts is in workouts_test.go.
package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/frankandreas/family-hub/go/hub/fakehub"

	"github.com/frankandreas/gainz/backend-go/internal/people"
)

var workout = map[string]any{"exercise_id": "pushups", "sets": []any{map[string]any{"reps": 10}}, "date": "2026-01-05"}

// refused checks an answer of the login: the status and {"detail": {"code": code}}.
func refused(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	answers(t, w, status, `{"detail": {"code": "`+code+`"}}`)
	want := ""
	if status == http.StatusUnauthorized {
		want = "Bearer"
	}
	if got := w.Header().Get("WWW-Authenticate"); got != want {
		t.Errorf("WWW-Authenticate %q, want %q", got, want)
	}
}

func userCount(a *testApp) int {
	a.t.Helper()
	raw, err := os.ReadFile(a.store.UsersPath())
	if err != nil {
		a.t.Fatal(err)
	}
	var data struct{ Users []any }
	if err := json.Unmarshal(raw, &data); err != nil {
		a.t.Fatal(err)
	}
	return len(data.Users)
}

func nameOf(t *testing.T, w *httptest.ResponseRecorder, key string) string {
	t.Helper()
	var me map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &me); err != nil || w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return me[key]
}

func TestBearerLoginMe(t *testing.T) {
	a := newTestApp(t)
	answers(t, a.do("GET", "/me", nil, a.login("Andreas")), 200, `{"id": "hub1", "name": "Andreas", "theme": "aurora"}`)
}

func TestThemeFollowsTheHub(t *testing.T) {
	a := newTestApp(t)
	if got := nameOf(t, a.do("GET", "/me", nil, a.login("Andreas")), "theme"); got != "aurora" {
		t.Errorf("theme %q", got)
	}
	// Passed on as the hub sends it: the page decides what it can show
	a.fake.SetTheme("Andreas", "daely")
	if got := nameOf(t, a.do("GET", "/me", nil, a.login("Andreas")), "theme"); got != "daely" {
		t.Errorf("theme %q", got)
	}
}

func cookie(value string) http.Header { return http.Header{"Cookie": {"hub_session=" + value}} }

func TestCookieLoginGet(t *testing.T) {
	a := newTestApp(t)
	a.login("Andreas")
	if w := a.do("GET", "/exercises", nil, cookie("tok-Andreas")); w.Code != 200 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestCookieChangeNeedsCsrfHeader(t *testing.T) {
	a := newTestApp(t)
	a.login("Andreas")
	h := cookie("tok-Andreas")
	refused(t, a.do("POST", "/workouts", workout, h), 403, "csrf")
	h.Set("X-Requested-With", "fitness")
	if w := a.do("POST", "/workouts", workout, h); w.Code != 200 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestBearerChangeNeedsNoCsrfHeader(t *testing.T) {
	a := newTestApp(t)
	if w := a.do("POST", "/workouts", workout, a.login("Andreas")); w.Code != 200 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestNoToken401(t *testing.T) {
	a := newTestApp(t)
	refused(t, a.do("GET", "/me", nil, nil), 401, "not_logged_in")
}

func TestUnknownToken401(t *testing.T) {
	a := newTestApp(t)
	refused(t, a.do("GET", "/me", nil, bearer("tok-Nobody")), 401, "not_logged_in")
}

func TestTunnelHeader401(t *testing.T) {
	a := newTestApp(t)
	h := a.login("Andreas")
	h.Set("Cf-Connecting-Ip", "203.0.113.9")
	refused(t, a.do("GET", "/me", nil, h), 401, "not_logged_in")
	// Whatever else it carries: the header alone counts, empty too; and it comes before the CSRF rule
	h = cookie("tok-Andreas")
	h.Set("Cf-Connecting-Ip", "")
	h.Set("Cf-Access-Jwt-Assertion", fakehub.CloudflareToken("Andreas"))
	refused(t, a.do("GET", "/me", nil, h), 401, "not_logged_in")
	refused(t, a.do("POST", "/workouts", workout, h), 401, "not_logged_in")
}

func TestNoAccess403(t *testing.T) {
	a := newTestApp(t)
	refused(t, a.do("GET", "/me", nil, a.login("Kim", fakehub.NoAccess())), 403, "no_access")
}

func TestHubDown503(t *testing.T) {
	a := newTestApp(t)
	h := a.login("Andreas")
	a.fake.Down(true)
	refused(t, a.do("GET", "/me", nil, h), 503, "hub_unavailable")
	if n := userCount(a); n != 0 {
		t.Errorf("%d users", n)
	}
}

func TestRenewHeader(t *testing.T) {
	a := newTestApp(t)
	h := a.login("Andreas")
	if _, sent := a.do("GET", "/me", nil, h).Header()["X-Hub-Renew"]; sent {
		t.Error("renewal asked for")
	}
	a.fake.Renewing("Andreas")
	a.client.Forget(nil)
	if got := a.do("GET", "/me", nil, h).Header().Get("X-Hub-Renew"); got != "1" {
		t.Errorf("X-Hub-Renew %q", got)
	}
	// As FastAPI: only an answer that went well asks for it
	unknown := map[string]any{"exercise_id": "nonexistent", "sets": []any{}, "date": "2026-01-15"}
	if w := a.do("POST", "/workouts", unknown, h); w.Code != 404 || w.Header().Get("X-Hub-Renew") != "" {
		t.Errorf("%d, X-Hub-Renew %q", w.Code, w.Header().Get("X-Hub-Renew"))
	}
}

func TestGivenAccessAMomentAgo(t *testing.T) {
	a := newTestApp(t)
	h := a.login("Kim", fakehub.NoAccess())
	if w := a.do("GET", "/me", nil, h); w.Code != 403 {
		t.Errorf("%d", w.Code)
	}
	a.fake.GiveAccess("Kim")
	if w := a.do("GET", "/me", nil, h); w.Code != 200 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestRenameShowsAtOnce(t *testing.T) {
	a := newTestApp(t)
	a.do("GET", "/me", nil, a.login("Andreas"))
	a.fake.Rename("Andreas", "Andi")
	if got := nameOf(t, a.do("GET", "/me", nil, bearer("tok-Andi")), "name"); got != "Andi" {
		t.Errorf("name %q", got)
	}
}

// The client keeps Bob's session (old name) for a minute; someone else's request already synced the new name.
func TestRenameWhileSessionKept(t *testing.T) {
	a := newTestApp(t)
	bob, carol := a.login("Bob"), a.login("Carol")
	if w := a.do("GET", "/me", nil, bob); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// A quiet rename: the fake's Rename would make the client forget Bob's session, as a change in the real hub doesn't
	a.fake.Edit("Bob", nameIs("Bobby"))
	a.people.Forget()
	if w := a.do("GET", "/me", nil, carol); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	answers(t, a.do("GET", "/me", nil, bob), 200, `{"id": "hub1", "name": "Bobby", "theme": "aurora"}`)
}

func TestHubLinks(t *testing.T) {
	t.Setenv("HUB_PUBLIC_URL", "https://home.local.example")
	a := newTestApp(t)
	answers(t, a.do("GET", "/hub", nil, nil), 200,
		`{"login_url": "https://home.local.example", "logout_url": "https://home.local.example/logout"}`)
}

func TestLoginEndpointGone(t *testing.T) {
	a := newTestApp(t)
	w := a.do("POST", "/login", map[string]string{"user_id": "user1", "password": "x"}, nil)
	if w.Code != 404 && w.Code != 405 {
		t.Errorf("%d", w.Code)
	}
}

func TestLinkedEntryIsUsedAtLogin(t *testing.T) {
	a := newTestApp(t)
	users := `{"users": [{"id": "user1", "name": "Andreas", "hub_id": 1, "is_active": true},
		{"id": "user2", "name": "Family Member"}]}`
	if err := os.WriteFile(a.store.UsersPath(), []byte(users), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := people.Link(a.store, "user2", 2); err != nil {
		t.Fatal(err)
	}
	a.login("Andreas")
	answers(t, a.do("GET", "/me", nil, a.login("Lena")), 200, `{"id": "user2", "name": "Lena", "theme": "aurora"}`)
}

func TestFirstRequestsTogether(t *testing.T) {
	a := newTestApp(t)
	h := a.login("Andreas")
	answer := a.client.Transport
	a.client.Transport = func(path string, headers map[string]string) (int, []byte, error) {
		time.Sleep(50 * time.Millisecond)
		return answer(path, headers)
	}
	var together sync.WaitGroup
	for range 10 {
		together.Go(func() {
			if w := a.do("GET", "/me", nil, h); w.Code != 200 {
				t.Errorf("%d %s", w.Code, w.Body)
			}
		})
	}
	together.Wait()
	if n := userCount(a); n != 1 {
		t.Errorf("%d users", n)
	}
}

// Which header or cookie counts, as backend/auth.py and Starlette read them.
func TestWhereTheLoginIsRead(t *testing.T) {
	a := newTestApp(t)
	a.login("Andreas")
	for _, c := range []struct {
		name   string
		header http.Header
		status int
	}{
		{"any case, spaces around the token", http.Header{"Authorization": {"bEaReR   tok-Andreas "}}, 200},
		{"no token", http.Header{"Authorization": {"tok-Andreas"}}, 401},
		{"another scheme", http.Header{"Authorization": {"Basic tok-Andreas"}}, 401},
		{"an empty Bearer falls back to the cookie",
			http.Header{"Authorization": {"Bearer "}, "Cookie": {"hub_session=tok-Andreas"}}, 200},
		{"a Bearer counts before the cookie",
			http.Header{"Authorization": {"Bearer tok-Nobody"}, "Cookie": {"hub_session=tok-Andreas"}}, 401},
		{"among other cookies", http.Header{"Cookie": {`a=b; c="x y"; hub_session = tok-Andreas ; d`}}, 200},
		{"a quoted value", cookie(`"tok-\101ndreas"`), 200},
		{"of two, the last", http.Header{"Cookie": {"hub_session=tok-Nobody; hub_session=tok-Andreas"}}, 200},
		{"of two headers, the last", http.Header{"Cookie": {"hub_session=tok-Andreas", "hub_session=tok-Nobody"}}, 401},
		{"an empty last one", cookie("tok-Andreas; hub_session="), 401},
		{"a chunk without = is no cookie of that name", cookie("tok-Andreas; hub_session"), 200},
		{"another name", http.Header{"Cookie": {"Hub_session=tok-Andreas"}}, 401},
	} {
		if w := a.do("GET", "/me", nil, c.header); w.Code != c.status {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body)
		}
	}
}

func TestOnlySafeMethodsNeedNoCsrfHeader(t *testing.T) {
	a := newTestApp(t)
	a.login("Andreas")
	h := cookie("tok-Andreas")
	if w := a.do("HEAD", "/me", nil, h); w.Code != 200 {
		t.Errorf("HEAD: %d", w.Code)
	}
	h.Set("X-Requested-With", "XMLHttpRequest")
	refused(t, a.do("POST", "/workouts", workout, h), 403, "csrf")
}

// The CSRF rule comes before the hub is asked.
func TestCsrfBeforeTheHub(t *testing.T) {
	a := newTestApp(t)
	a.fake.Down(true)
	refused(t, a.do("POST", "/workouts", workout, cookie("tok-Andreas")), 403, "csrf")
}

func TestAnUnreadableUsersFileIsA500(t *testing.T) {
	a := newTestApp(t)
	h := a.login("Andreas")
	if err := os.WriteFile(a.store.UsersPath(), []byte(`{"users": [`), 0o644); err != nil {
		t.Fatal(err)
	}
	answers(t, a.do("GET", "/me", nil, h), 500, `{"detail": "Internal Server Error"}`)
}

func TestEveryGuardedRouteNeedsALogin(t *testing.T) {
	a := newTestApp(t)
	for _, c := range []struct{ method, path string }{
		{"GET", "/me"}, {"GET", "/exercises"}, {"POST", "/workouts"},
		{"GET", "/workouts?date_from=2026-01-01&date_to=2026-01-31"}, {"GET", "/workouts"},
		{"GET", "/workouts/2026-01-05"}, {"GET", "/workouts/not-a-date"}, {"GET", "/records"},
	} {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			refused(t, a.do(c.method, c.path, nil, nil), 401, "not_logged_in")
		})
	}
	// Before the body is read
	refused(t, a.send("POST", "/workouts", "{", nil), 401, "not_logged_in")
}
