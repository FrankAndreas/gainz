// The tests of backend/test_hub_login.py's TestLinkUser. Invented people only: the repository is public.
package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type data struct {
	t   *testing.T
	dir string
}

// newData is a data folder of its own, named by DATA_DIR, with these people.
func newData(t *testing.T, users string) data {
	t.Helper()
	d := data{t, t.TempDir()}
	t.Setenv("DATA_DIR", d.dir)
	if err := os.WriteFile(filepath.Join(d.dir, "users.json"), []byte(`{"users": [`+users+`]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return d
}

func (d data) file() []byte {
	d.t.Helper()
	raw, err := os.ReadFile(filepath.Join(d.dir, "users.json"))
	if err != nil {
		d.t.Fatal(err)
	}
	return raw
}

func (d data) byID(id string) map[string]any {
	d.t.Helper()
	var all struct{ Users []map[string]any }
	if err := json.Unmarshal(d.file(), &all); err != nil {
		d.t.Fatal(err)
	}
	for _, u := range all.Users {
		if u["id"] == id {
			return u
		}
	}
	d.t.Fatalf("no user %s in %s", id, d.file())
	return nil
}

func linkCommand(args ...string) (code int, stdout, stderr string) {
	var out, errs strings.Builder
	code = run(append([]string{"link-user"}, args...), &out, &errs)
	return code, out.String(), errs.String()
}

// refusesAndKeeps runs link-user and expects this refusal, with nothing written.
func (d data) refusesAndKeeps(message string, args ...string) {
	d.t.Helper()
	before := d.file()
	code, stdout, stderr := linkCommand(args...)
	if code != 1 || stdout != "" || stderr != message+"\n" {
		d.t.Errorf("exit %d, %q, %q; want %q", code, stdout, stderr, message)
	}
	if !bytes.Equal(d.file(), before) {
		d.t.Errorf("written: %s", d.file())
	}
}

const (
	andreas = `{"id": "user1", "name": "Andreas", "created": "2026-01-01T00:00:00"}`
	member  = `{"id": "user2", "name": "Family Member", "created": "2026-01-01T00:00:00"}`
)

func synced(id, name, hubID string) string {
	return `{"id": "` + id + `", "name": "` + name + `", "created": "2026-01-01T00:00:00", "hub_id": ` + hubID +
		`, "is_active": true}`
}

// Linking by hand before the first login would stop the first sync from linking the others by name.
func TestRefusesBeforeFirstSync(t *testing.T) {
	d := newData(t, andreas+", "+member)
	d.refusesAndKeeps("Nobody has logged in through the family hub yet: log in once first, then link", "user2", "4")
}

func TestRefusesTargetLinkedToSomeoneElse(t *testing.T) {
	d := newData(t, synced("user1", "Andreas", "3")+", "+member)
	d.refusesAndKeeps("user1 is already linked to hub person 3", "user1", "4")
}

func TestRefusesAnotherHubEntryAsTarget(t *testing.T) {
	d := newData(t, synced("hub5", "Lena", "5")+", "+synced("hub7", "Kim", "7"))
	// Already linked comes first; an entry without a link is refused for its name
	d.refusesAndKeeps("hub5 is already linked to hub person 5", "hub5", "7")
	d = newData(t, `{"id": "hub5", "name": "Lena"}, `+synced("hub7", "Kim", "7"))
	d.refusesAndKeeps("hub5 is another hub person's entry", "hub5", "7")
}

func TestLinksEntry(t *testing.T) {
	d := newData(t, synced("user1", "Andreas", "1")+", "+member)
	code, stdout, stderr := linkCommand("user2", "5")
	if code != 0 || stdout != "Linked user2 to hub person 5\n" || stderr != "" {
		t.Errorf("exit %d, %q, %q", code, stdout, stderr)
	}
	if entry := d.byID("user2"); entry["hub_id"] != 5.0 || entry["is_active"] != true {
		t.Errorf("entry %v", entry)
	}
}

func TestUnknownUserId(t *testing.T) {
	d := newData(t, synced("user1", "Andreas", "1"))
	d.refusesAndKeeps("No user ghost in users.json", "ghost", "5")
}

func TestHubIdTaken(t *testing.T) {
	d := newData(t, `{"id": "user1", "name": "Andreas", "hub_id": 5}, `+member)
	d.refusesAndKeeps("Hub person 5 is already linked to user1", "user2", "5")
}

func TestUnusedHubEntryMakesWay(t *testing.T) {
	d := newData(t, member+", "+synced("hub5", "Lena", "5"))
	if code, _, stderr := linkCommand("user2", "5"); code != 0 {
		t.Fatalf("exit %d, %q", code, stderr)
	}
	if strings.Contains(string(d.file()), "hub5") || d.byID("user2")["hub_id"] != 5.0 {
		t.Errorf("users %s", d.file())
	}
}

func TestHubEntryWithWorkoutsStays(t *testing.T) {
	d := newData(t, member+", "+synced("hub5", "Lena", "5"))
	if err := os.MkdirAll(filepath.Join(d.dir, "workouts", "hub5"), 0o755); err != nil {
		t.Fatal(err)
	}
	d.refusesAndKeeps("Hub person 5 is already linked to hub5", "user2", "5")
}

func TestBadArguments(t *testing.T) {
	d := newData(t, synced("user1", "Andreas", "1")+", "+member)
	before := d.file()
	for _, args := range [][]string{
		{}, {"user2"}, {"user2", "x"}, {"user2", "5", "extra"},
		{"user2", "-5"}, {"user2", "+5"}, {"user2", ""}, {"user2", "99999999999999999999"},
	} {
		code, _, stderr := linkCommand(args...)
		if code != 2 || stderr != "usage: fitness link-user <user id> <hub id>\n" {
			t.Errorf("%v: exit %d, %q", args, code, stderr)
		}
	}
	if !bytes.Equal(d.file(), before) {
		t.Errorf("written: %s", d.file())
	}
}

func TestLinkUserWithAnUnreadableFileFails(t *testing.T) {
	d := newData(t, `{`)
	before := d.file()
	code, _, stderr := linkCommand("user2", "5")
	if code != 1 || !strings.Contains(stderr, "users.json") || !bytes.Equal(d.file(), before) {
		t.Errorf("exit %d, %q, %s", code, stderr, d.file())
	}
}
