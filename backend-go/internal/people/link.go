package people

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/frankandreas/gainz/backend-go/internal/pyjson"
	"github.com/frankandreas/gainz/backend-go/internal/store"
)

// Refused says why Link changed nothing.
type Refused string

func (r Refused) Error() string { return string(r) }

func refuse(format string, args ...any) error { return Refused(fmt.Sprintf(format, args...)) }

// Link links an account from before the family hub to a hub person, when the first sync couldn't do it by name
// (backend/link_user.py). userID is the entry in users.json (its workouts are in workouts/<user id>). An entry the hub
// already gave that person (hub<id>) makes way, as long as it has no workouts yet.
func Link(s *store.Store, userID string, hubID int) error {
	return s.Update(s.UsersPath(), noUsers, func(raw []byte) ([]byte, error) {
		data, entries, err := parse(raw)
		if err != nil {
			return nil, err
		}
		if !anyLinked(entries) {
			// Linking by hand first would stop the first sync from linking everyone else by name
			return nil, refuse("Nobody has logged in through the family hub yet: log in once first, then link")
		}
		var target *pyjson.Object
		for _, found := range entries {
			id, ok := found.Get("id")
			if !ok {
				return nil, errors.New("users.json: an entry has no id")
			}
			if id == userID {
				target = found
				break
			}
		}
		if target == nil {
			return nil, refuse("No user %s in users.json", userID)
		}
		if id := hubIDOf(target); id != nil && !linkedTo(target, hubID) {
			return nil, refuse("%s is already linked to hub person %v", userID, id)
		}
		wanted := fmt.Sprintf("hub%d", hubID)
		if strings.HasPrefix(userID, "hub") && userID != wanted {
			// The sync would give that hub person their hub<id> entry again: two people in one workouts folder
			return nil, refuse("%s is another hub person's entry", userID)
		}
		for i, other := range entries {
			if other == target || !linkedTo(other, hubID) {
				continue
			}
			id, ok := other.Get("id")
			if !ok {
				return nil, errors.New("users.json: an entry has no id")
			}
			taken := id != wanted
			if !taken {
				if taken, err = exists(filepath.Join(s.Dir(), "workouts", wanted)); err != nil {
					return nil, err
				}
			}
			if taken {
				return nil, refuse("Hub person %d is already linked to %v", hubID, id)
			}
			entries = slices.Delete(entries, i, i+1)
			break
		}
		target.Set("hub_id", hubID)
		target.Set("is_active", true)
		return encode(data, entries)
	})
}

func exists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
