package people_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/frankandreas/gainz/backend-go/internal/people"
)

// What the command's tests (cmd/fitness) don't reach.
func TestLinkOfAHandEditedFile(t *testing.T) {
	a := newApp(t)
	// Numbers that are equal are the same hub person, and only the first other entry is looked at
	a.write(`{"users": [{"id": "user1", "hub_id": 1.0}, {"id": "user2"}, {"id": "hub5", "hub_id": 5.0}]}`)
	if err := people.Link(a.store, "user2", 5); err != nil {
		t.Fatal(err)
	}
	if ids := a.ids(); len(ids) != 2 || a.byID("user2")["hub_id"] != 5.0 {
		t.Errorf("users %s", a.file())
	}

	var refused people.Refused
	err := people.Link(a.store, "user1", 2)
	if !errors.As(err, &refused) || err.Error() != "user1 is already linked to hub person 1.0" {
		t.Errorf("error %v", err)
	}
	err = people.Link(a.store, "user1", 1)
	if err != nil {
		t.Errorf("linking again: %v", err)
	}

	if err := os.Remove(a.store.UsersPath()); err != nil {
		t.Fatal(err)
	}
	if err := people.Link(a.store, "user1", 1); !errors.As(err, &refused) {
		t.Errorf("without a file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(a.dir, "users.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refusal wrote the file: %v", err)
	}
}
