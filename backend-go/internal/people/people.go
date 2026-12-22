// Package people is backend/hub_people.py and backend/link_user.py: the tracker's people in users.json, who come from
// the family hub.
//
// Everyone the hub lets use the tracker has an entry, linked by hub_id; the name follows the hub. An entry the hub no
// longer lists is hidden (is_active false) and its workouts stay. Local ids never change, so the workouts folder of an
// account from before the hub (user1) stays where it is; a new person gets hub<hub id>.
//
// Linking by name happens once, at the first sync (no entry has a hub_id yet), and only where the name (case and
// surrounding spaces ignored) belongs to exactly one hub person and exactly one entry here. Later nothing is linked by
// name: a new person with an old name must not take over someone's workouts. Link does the rest.
//
// An entry keeps the keys nobody here knows, and their order.
package people

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/frankandreas/family-hub/go/hub"

	"github.com/frankandreas/gainz/backend-go/internal/pyjson"
	"github.com/frankandreas/gainz/backend-go/internal/store"
)

const (
	refreshEvery = 60 * time.Second
	// After the hub failed to answer, the next try waits this long (requests go on with the people kept here)
	backoff = 10 * time.Second
)

// noUsers stands in for a users.json that isn't there.
var noUsers = []byte(`{"users": []}`)

// Entry is someone's entry in users.json.
type Entry struct{ ID, Name string }

// People keeps users.json in step with the hub.
type People struct {
	// Now is the clock, for the minute between refreshes and for a new entry's "created" (nil: time.Now).
	Now func() time.Time

	store *store.Store
	hub   *hub.Client

	mu sync.Mutex // never held while the hub is asked
	// When the last refresh finished; zero: not yet
	last time.Time
	// Closed when the running refresh ends; nil: none runs
	running chan struct{}
}

// New is the people of s, refreshed through c.
func New(s *store.Store, c *hub.Client) *People { return &People{store: s, hub: c} }

func (p *People) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// Forget makes the next chance refresh (tests, and the fake hub's changes).
func (p *People) Forget() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last = time.Time{}
}

func (p *People) setLast(at time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last = at
}

// Refresh takes the tracker's people from the hub, at most once a minute unless forced. When the hub answers no one
// (the asking person has no access), nothing changes. One refresh at a time: other requests meanwhile go on with the
// people kept here instead of waiting for a slow hub. A hub that doesn't answer is hub.ErrUnavailable.
func (p *People) Refresh(login hub.Login, force bool) error {
	p.mu.Lock()
	if p.running != nil || (!force && !p.last.IsZero() && p.now().Sub(p.last) < refreshEvery) {
		p.mu.Unlock()
		return nil
	}
	done := make(chan struct{})
	p.running = done
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.running = nil
		close(done)
	}()

	listed, err := p.hub.FetchPeople(login)
	if err != nil {
		if errors.Is(err, hub.ErrUnavailable) {
			p.setLast(p.now().Add(backoff - refreshEvery))
		}
		return err
	}
	if len(listed) > 0 {
		err := p.store.Update(p.store.UsersPath(), noUsers, func(raw []byte) ([]byte, error) {
			return p.apply(raw, listed)
		})
		if err != nil {
			return err
		}
	}
	p.setLast(p.now())
	return nil
}

// WaitForRunning waits until a refresh another request is running has finished, at most timeout. Only for a person
// the app doesn't know yet: their first requests often come together, and the one that didn't refresh would answer "no
// access" a moment before the other one adds them. Everyone else goes on without waiting.
func (p *People) WaitForRunning(timeout time.Duration) {
	p.mu.Lock()
	done := p.running
	p.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

// Entry is the active entry linked to this hub person (nil: none).
func (p *People) Entry(hubID int) (*Entry, error) {
	path := p.store.UsersPath()
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	raw, err := p.store.Read(path)
	if err != nil {
		return nil, err
	}
	_, entries, err := parse(raw)
	if err != nil {
		return nil, err
	}
	for _, found := range entries {
		active, set := found.Get("is_active")
		if !linkedTo(found, hubID) || set && !truthy(active) {
			continue
		}
		id, err := text(found, "id")
		if err != nil {
			return nil, err
		}
		name, err := text(found, "name")
		if err != nil {
			return nil, err
		}
		return &Entry{ID: id, Name: name}, nil
	}
	return nil, nil
}

// apply is users.json after the hub listed these people.
func (p *People) apply(raw []byte, listed []hub.Person) ([]byte, error) {
	data, entries, err := parse(raw)
	if errors.Is(err, errNoUsers) {
		err = nil
	}
	if err != nil {
		return nil, err
	}
	linked := map[float64]*pyjson.Object{}
	for _, found := range entries {
		if n, ok := number(hubIDOf(found)); ok {
			linked[n] = found
		}
	}
	if !anyLinked(entries) {
		if linked, err = linkByName(entries, listed); err != nil {
			return nil, err
		}
	}
	here := map[float64]bool{}
	for _, person := range listed {
		found := linked[float64(person.ID)]
		if found == nil {
			id, err := freeID(entries, "hub"+strconv.Itoa(person.ID))
			if err != nil {
				return nil, err
			}
			found = pyjson.NewObject()
			found.Set("id", id)
			found.Set("created", isoformat(p.now()))
			entries = append(entries, found)
		}
		found.Set("name", person.Name)
		found.Set("hub_id", person.ID)
		found.Set("is_active", true)
		here[float64(person.ID)] = true
	}
	for _, found := range entries {
		if id := hubIDOf(found); id != nil {
			if n, ok := number(id); !ok || !here[n] {
				found.Set("is_active", false)
			}
		}
	}
	return encode(data, entries)
}

// linkByName are the first sync's links: hub id to entry, for names that only one hub person and one entry here have.
func linkByName(entries []*pyjson.Object, listed []hub.Person) (map[float64]*pyjson.Object, error) {
	here := map[string][]*pyjson.Object{}
	for _, found := range entries {
		name, err := text(found, "name")
		if err != nil {
			return nil, err
		}
		here[nameKey(name)] = append(here[nameKey(name)], found)
	}
	there := map[string][]hub.Person{}
	for _, person := range listed {
		there[nameKey(person.Name)] = append(there[nameKey(person.Name)], person)
	}
	links := map[float64]*pyjson.Object{}
	for name, persons := range there {
		if len(persons) == 1 && len(here[name]) == 1 {
			links[float64(persons[0].ID)] = here[name][0]
		}
	}
	return links, nil
}

// freeID is wanted, or wanted-2, -3, ... if an entry already has it: two people must never share a workouts folder.
func freeID(entries []*pyjson.Object, wanted string) (string, error) {
	taken := map[any]bool{}
	for _, found := range entries {
		id, ok := found.Get("id")
		if !ok {
			return "", errors.New("users.json: an entry has no id")
		}
		if s, ok := id.(string); ok {
			taken[s] = true
		}
	}
	candidate := wanted
	for n := 2; taken[candidate]; n++ {
		candidate = wanted + "-" + strconv.Itoa(n)
	}
	return candidate, nil
}

// isoformat is datetime.now().isoformat(): without a zone, and without microseconds when there are none.
func isoformat(t time.Time) string {
	if t.Nanosecond() < 1000 {
		return t.Format("2006-01-02T15:04:05")
	}
	return t.Format("2006-01-02T15:04:05.000000")
}

var errNoUsers = errors.New(`users.json: no "users"`)

// parse is the file and its entries. A file without "users" is errNoUsers, with data to add them to.
func parse(raw []byte) (data *pyjson.Object, entries []*pyjson.Object, err error) {
	value, err := pyjson.Decode(raw)
	if err != nil {
		return nil, nil, fmt.Errorf("users.json: %w", err)
	}
	data, ok := value.(*pyjson.Object)
	if !ok {
		return nil, nil, errors.New("users.json: not an object")
	}
	users, ok := data.Get("users")
	if !ok {
		return data, nil, errNoUsers
	}
	list, ok := users.([]any)
	if !ok {
		return nil, nil, errors.New(`users.json: "users" is no list`)
	}
	for _, item := range list {
		found, ok := item.(*pyjson.Object)
		if !ok {
			return nil, nil, errors.New("users.json: a user is no object")
		}
		entries = append(entries, found)
	}
	return data, entries, nil
}

// encode is the file's new text, with these entries.
func encode(data *pyjson.Object, entries []*pyjson.Object) ([]byte, error) {
	list := make([]any, len(entries))
	for i, found := range entries {
		list[i] = found
	}
	data.Set("users", list)
	return pyjson.Encode(data)
}

// text is the entry's string under key.
func text(entry *pyjson.Object, key string) (string, error) {
	value, _ := entry.Get(key)
	s, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("users.json: a user's %q is no text", key)
	}
	return s, nil
}

// hubIDOf is the entry's hub_id (nil: not linked).
func hubIDOf(entry *pyjson.Object) any {
	id, _ := entry.Get("hub_id")
	return id
}

func anyLinked(entries []*pyjson.Object) bool {
	for _, found := range entries {
		if hubIDOf(found) != nil {
			return true
		}
	}
	return false
}

func linkedTo(entry *pyjson.Object, hubID int) bool {
	n, ok := number(hubIDOf(entry))
	return ok && n == float64(hubID)
}

// number is the value as Python compares it with a number: 5 and 5.0 are the same, "5" is none.
func number(value any) (float64, bool) {
	switch v := value.(type) {
	case int: // one set here
		return float64(v), true
	case json.Number:
		n, err := v.Float64()
		return n, err == nil
	case bool:
		if v {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// truthy is Python's truth of a JSON value.
func truthy(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return v != ""
	case []any:
		return len(v) > 0
	case *pyjson.Object:
		return v.Len() > 0
	}
	n, ok := number(value)
	return !ok || n != 0
}
