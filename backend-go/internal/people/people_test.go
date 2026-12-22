// The tests of backend/test_hub_login.py's TestPeopleSync, and more. Invented people only: the repository is public.
package people_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/frankandreas/family-hub/go/hub"
	"github.com/frankandreas/family-hub/go/hub/fakehub"

	"github.com/frankandreas/gainz/backend-go/internal/people"
	"github.com/frankandreas/gainz/backend-go/internal/store"
)

type app struct {
	t      *testing.T
	dir    string
	store  *store.Store
	client *hub.Client
	fake   *fakehub.Hub
	people *people.People
}

func newApp(t *testing.T) *app {
	t.Helper()
	t.Setenv("HUB_APP_KEY", "")
	dir := t.TempDir()
	s := store.New(dir)
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	client := &hub.Client{DefaultAppKey: "fitness"}
	p := people.New(s, client)
	return &app{t: t, dir: dir, store: s, client: client, fake: fakehub.New(client, p.Forget), people: p}
}

// add puts a person in the hub under this id.
func (a *app) add(name string, id int) string { return a.fake.Add(name, "", fakehub.ID(id)) }

func (a *app) refresh(token string) {
	a.t.Helper()
	if err := a.people.Refresh(hub.Login{Token: token}, false); err != nil {
		a.t.Fatal(err)
	}
}

func (a *app) force(token string) {
	a.t.Helper()
	if err := a.people.Refresh(hub.Login{Token: token}, true); err != nil {
		a.t.Fatal(err)
	}
}

func (a *app) file() []byte {
	a.t.Helper()
	data, err := os.ReadFile(a.store.UsersPath())
	if err != nil {
		a.t.Fatal(err)
	}
	return data
}

func (a *app) write(content string) {
	a.t.Helper()
	if err := os.WriteFile(a.store.UsersPath(), []byte(content), 0o644); err != nil {
		a.t.Fatal(err)
	}
}

func (a *app) users() []map[string]any {
	a.t.Helper()
	var data struct{ Users []map[string]any }
	if err := json.Unmarshal(a.file(), &data); err != nil {
		a.t.Fatal(err)
	}
	return data.Users
}

func (a *app) byID(id string) map[string]any {
	a.t.Helper()
	for _, u := range a.users() {
		if u["id"] == id {
			return u
		}
	}
	a.t.Fatalf("no user %s in %s", id, a.file())
	return nil
}

func (a *app) ids() []string {
	ids := []string{}
	for _, u := range a.users() {
		ids = append(ids, u["id"].(string))
	}
	return ids
}

// localID is the local id of the hub person ("": none).
func (a *app) localID(hubID int) string {
	a.t.Helper()
	found, err := a.people.Entry(hubID)
	if err != nil {
		a.t.Fatal(err)
	}
	if found == nil {
		return ""
	}
	return found.ID
}

// calls are the paths the client asked the hub for.
func (a *app) calls() *[]string {
	seen := &[]string{}
	answer := a.client.Transport
	a.client.Transport = func(path string, headers map[string]string) (int, []byte, error) {
		*seen = append(*seen, path)
		return answer(path, headers)
	}
	return seen
}

// clock stops the people's clock; the returned function moves it on.
func (a *app) clock() func(seconds int) {
	now := time.Date(2026, 1, 5, 8, 0, 0, 0, time.Local)
	a.people.Now = func() time.Time { return now }
	return func(seconds int) { now = now.Add(time.Duration(seconds) * time.Second) }
}

func oldUser(id, name string) string {
	return `{"id": "` + id + `", "name": "` + name + `", "created": "2026-01-01T00:00:00"}`
}

func TestNewInstallHasNoPeople(t *testing.T) {
	a := newApp(t)
	if got := a.users(); len(got) != 0 {
		t.Errorf("users %v", got)
	}
}

func TestNewHubPersonGetsHubIdEntry(t *testing.T) {
	a := newApp(t)
	a.refresh(a.add("Lena", 7))
	entry := a.byID("hub7")
	if entry["name"] != "Lena" || entry["hub_id"] != 7.0 || entry["is_active"] != true {
		t.Errorf("entry %v", entry)
	}
	if got := a.localID(7); got != "hub7" {
		t.Errorf("local id %q", got)
	}
}

func TestFirstSyncLinksByName(t *testing.T) {
	a := newApp(t)
	a.write(`{"users": [` + oldUser("user1", "Andreas") + `, ` + oldUser("user2", "Family Member") + `]}`)
	a.refresh(a.add(" andreas ", 3))
	if a.byID("user1")["hub_id"] != 3.0 || a.byID("user2")["hub_id"] != nil {
		t.Errorf("users %s", a.file())
	}
	if ids := a.ids(); len(ids) != 2 || ids[0] != "user1" || ids[1] != "user2" {
		t.Errorf("ids %v", ids)
	}
	if got := a.localID(3); got != "user1" {
		t.Errorf("local id %q", got)
	}
}

func TestLaterSyncNeverLinksByName(t *testing.T) {
	a := newApp(t)
	a.write(`{"users": [` + oldUser("user1", "Andreas") + `, ` + oldUser("user2", "Family Member") + `]}`)
	token := a.add("Andreas", 1)
	a.refresh(token)
	a.add("Family Member", 2)
	a.refresh(token)
	if a.byID("user2")["hub_id"] != nil || a.byID("hub2")["name"] != "Family Member" {
		t.Errorf("users %s", a.file())
	}
	if got := a.localID(2); got != "hub2" {
		t.Errorf("local id %q", got)
	}
}

func TestSameNameTwiceInHubNotLinked(t *testing.T) {
	a := newApp(t)
	a.write(`{"users": [` + oldUser("user1", "Kim") + `]}`)
	token := a.add("Kim", 4)
	// The fake hub keys people by name: the second Kim differs in spaces only, as the linking ignores them
	a.add("Kim ", 5)
	a.refresh(token)
	if a.byID("user1")["hub_id"] != nil || a.byID("hub4")["hub_id"] != 4.0 || a.byID("hub5")["hub_id"] != 5.0 {
		t.Errorf("users %s", a.file())
	}
}

func TestSameNameTwiceHereNotLinked(t *testing.T) {
	a := newApp(t)
	a.write(`{"users": [` + oldUser("user1", "Kim") + `, ` + oldUser("user2", "kim") + `]}`)
	a.refresh(a.add("Kim", 4))
	if a.byID("user1")["hub_id"] != nil || a.byID("user2")["hub_id"] != nil {
		t.Errorf("users %s", a.file())
	}
	if got := a.localID(4); got != "hub4" {
		t.Errorf("local id %q", got)
	}
}

// An entry already called hub5 (linked to someone else, or not at all) keeps its folder to itself.
func TestNewPersonNeverTakesAnExistingId(t *testing.T) {
	a := newApp(t)
	a.write(`{"users": [{"id": "hub5", "name": "Lena", "created": "2026-01-01T00:00:00", "hub_id": 7, "is_active": true}]}`)
	token := a.add("Lena", 7)
	a.add("Kim", 5)
	a.refresh(token)
	count := 0
	for _, id := range a.ids() {
		if id == "hub5" {
			count++
		}
	}
	if count != 1 || a.localID(7) != "hub5" {
		t.Errorf("users %s", a.file())
	}
	if got := a.localID(5); got == "" || got == "hub5" {
		t.Errorf("local id %q", got)
	}
}

func TestRenameFollowsHub(t *testing.T) {
	a := newApp(t)
	a.add("Andreas", 1)
	a.refresh("tok-Andreas")
	a.fake.Rename("Andreas", "Andi")
	a.force("tok-Andi")
	if a.byID("hub1")["name"] != "Andi" || a.localID(1) != "hub1" {
		t.Errorf("users %s", a.file())
	}
}

func TestRemovedPersonHiddenAndBack(t *testing.T) {
	a := newApp(t)
	token := a.add("Andreas", 1)
	a.add("Lena", 2)
	a.refresh(token)
	workout := filepath.Join(a.dir, "workouts", "hub2", "2026-01-05.json")
	if err := os.MkdirAll(filepath.Dir(workout), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(workout, []byte(`{"date": "2026-01-05", "exercises": []}`), 0o644); err != nil {
		t.Fatal(err)
	}

	a.fake.RemoveAccess("Lena")
	a.refresh(token)
	if a.byID("hub2")["is_active"] != false || a.localID(2) != "" {
		t.Errorf("users %s", a.file())
	}
	if _, err := os.Stat(workout); err != nil {
		t.Error(err)
	}

	a.fake.GiveAccess("Lena")
	a.refresh(token)
	if a.byID("hub2")["is_active"] != true || a.localID(2) != "hub2" || len(a.users()) != 2 {
		t.Errorf("users %s", a.file())
	}
}

func TestEmptyAnswerChangesNothing(t *testing.T) {
	a := newApp(t)
	a.add("Andreas", 1)
	a.refresh("tok-Andreas")
	before := a.file()
	a.fake.Add("Kim", "", fakehub.NoAccess())
	a.force("tok-Kim")
	if !bytes.Equal(a.file(), before) {
		t.Errorf("changed: %s", a.file())
	}
}

func TestRefreshAtMostEveryMinute(t *testing.T) {
	a := newApp(t)
	calls, pass := a.calls(), a.clock()
	a.fake.Add("Andreas", "")
	a.refresh("tok-Andreas")
	pass(59)
	a.refresh("tok-Andreas")
	if len(*calls) != 1 {
		t.Errorf("calls %v", *calls)
	}
	pass(2)
	a.refresh("tok-Andreas")
	if len(*calls) != 2 {
		t.Errorf("calls %v", *calls)
	}
	a.force("tok-Andreas")
	if len(*calls) != 3 {
		t.Errorf("calls %v", *calls)
	}
}

func TestBackoffAfterHubDown(t *testing.T) {
	a := newApp(t)
	calls, pass := a.calls(), a.clock()
	a.fake.Add("Andreas", "")
	a.fake.Down(true)
	if err := a.people.Refresh(hub.Login{Token: "tok-Andreas"}, false); !errors.Is(err, hub.ErrUnavailable) {
		t.Fatalf("error %v", err)
	}
	a.fake.Down(false)
	pass(9)
	a.refresh("tok-Andreas")
	if len(*calls) != 1 || len(a.users()) != 0 {
		t.Errorf("calls %v, users %v", *calls, a.users())
	}
	pass(2)
	a.refresh("tok-Andreas")
	if len(*calls) != 2 || a.localID(1) != "hub1" {
		t.Errorf("calls %v, users %v", *calls, a.users())
	}
}

func TestUnknownKeysInUsersSurviveARefresh(t *testing.T) {
	a := newApp(t)
	a.write(`{"users": [{"name": "Lena", "note": "x", "id": "user1"}]}`)
	a.refresh(a.add("Lena", 2))
	const want = `{
  "users": [
    {
      "name": "Lena",
      "note": "x",
      "id": "user1",
      "hub_id": 2,
      "is_active": true
    }
  ]
}`
	if got := string(a.file()); got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

func golden(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// What Python wrote for the same hub people and the same clock (testdata/dump_python.py).
func TestUsersFileAsPythonWritesIt(t *testing.T) {
	a := newApp(t)
	at := time.Date(2026, 1, 5, 8, 30, 0, 42_000, time.Local)
	a.people.Now = func() time.Time { return at }
	a.refresh(a.add("Zoë", 1))
	if got, want := string(a.file()), golden(t, "users_first_sync.json"); got != want {
		t.Errorf("%s\nwant %s", got, want)
	}

	// A file from before the hub: linked by name (ß is ss), then someone hidden and someone renamed
	a = newApp(t)
	// Less than a microsecond is none, as in Python
	at = time.Date(2026, 12, 31, 23, 59, 59, 999, time.Local)
	a.people.Now = func() time.Time { return at }
	a.write(golden(t, "users_before.json"))
	a.add("jörg weiss", 3)
	a.add("Old Name", 2)
	a.force(a.add("Mia", 4))
	if got, want := string(a.file()), golden(t, "users_linked.json"); got != want {
		t.Errorf("%s\nwant %s", got, want)
	}
	a.fake.RemoveAccess("Mia")
	a.fake.Rename("jörg weiss", "Jörg")
	a.force("tok-Jörg")
	if got, want := string(a.file()), golden(t, "users_hidden.json"); got != want {
		t.Errorf("%s\nwant %s", got, want)
	}
}

func TestWhoHasAnEntry(t *testing.T) {
	a := newApp(t)
	a.write(`{"users": [
		{"id": "a", "name": "A", "hub_id": 1},
		{"id": "b", "name": "B", "hub_id": 2, "is_active": false},
		{"id": "c", "name": "C", "hub_id": 3, "is_active": null},
		{"id": "d", "name": "D", "hub_id": "4"},
		{"id": "e", "name": "E", "hub_id": 5.0, "is_active": true}
	]}`)
	for hubID, want := range map[int]string{1: "a", 2: "", 3: "", 4: "", 5: "e", 6: ""} {
		if got := a.localID(hubID); got != want {
			t.Errorf("hub %d: %q, want %q", hubID, got, want)
		}
	}
	if err := os.Remove(a.store.UsersPath()); err != nil {
		t.Fatal(err)
	}
	if got := a.localID(1); got != "" {
		t.Errorf("without a file: %q", got)
	}
}

func TestAnUnusableUsersFileIsAnErrorAndStays(t *testing.T) {
	for _, content := range []string{
		``, `{"users": [`, `[]`, `{"users": {}}`, `{"users": [1]}`, `{"users": [{"id": "user1"}]}`,
	} {
		a := newApp(t)
		token := a.add("Lena", 1)
		a.write(content)
		err := a.people.Refresh(hub.Login{Token: token}, false)
		if err == nil || errors.Is(err, hub.ErrUnavailable) {
			t.Errorf("%q: error %v", content, err)
		}
		if got := string(a.file()); got != content {
			t.Errorf("%q: rewritten as %q", content, got)
		}
		// The next one isn't held up by the failed one
		a.write(`{"users": []}`)
		a.refresh(token)
		if a.localID(1) != "hub1" {
			t.Errorf("%q: no refresh after it", content)
		}
	}
}

func TestAWaiterGoesOnWhenTheRunningRefreshEnds(t *testing.T) {
	a := newApp(t)
	token := a.add("Lena", 1)
	a.people.WaitForRunning(time.Minute) // none runs: at once
	asked, answer := make(chan struct{}), make(chan struct{})
	fake := a.client.Transport
	a.client.Transport = func(path string, headers map[string]string) (int, []byte, error) {
		close(asked)
		<-answer
		return fake(path, headers)
	}
	done := make(chan error)
	go func() { done <- a.people.Refresh(hub.Login{Token: token}, false) }()
	<-asked
	// Another one is skipped meanwhile, forced or not; a short wait gives up
	if err := a.people.Refresh(hub.Login{Token: token}, true); err != nil {
		t.Fatal(err)
	}
	a.people.WaitForRunning(10 * time.Millisecond)
	if a.localID(1) != "" {
		t.Error("synced already")
	}
	waited := make(chan struct{})
	go func() {
		a.people.WaitForRunning(time.Minute)
		close(waited)
	}()
	close(answer)
	<-waited
	if a.localID(1) != "hub1" {
		t.Errorf("waiter went on too early: %s", a.file())
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestLinkUserWhileServing(t *testing.T) {
	a := newApp(t)
	token := a.add("Andreas", 1)
	a.add("Kim", 3)
	before := `{"users": [{"id": "user1", "name": "Andreas", "hub_id": 1}, ` + oldUser("user2", "Family Member") + `]}`
	both := func() {
		t.Helper()
		if a.byID("user2")["hub_id"] != 2.0 || a.byID("hub3")["name"] != "Kim" {
			t.Fatalf("a change is lost: %s", a.file())
		}
	}
	for range 50 {
		a.write(before)
		linked := make(chan error)
		go func() { linked <- people.Link(a.store, "user2", 2) }()
		a.force(token)
		if err := <-linked; err != nil {
			t.Fatal(err)
		}
		both()
	}
	// And for certain while the refresh waits for the hub
	a.write(before)
	answer := a.client.Transport
	a.client.Transport = func(path string, headers map[string]string) (int, []byte, error) {
		if err := people.Link(a.store, "user2", 2); err != nil {
			t.Error(err)
		}
		return answer(path, headers)
	}
	a.force(token)
	both()
}
