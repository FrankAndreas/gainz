package api

// Each exercise's most reps and most weight over all of a person's days (get_records in backend/main.py).

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/frankandreas/gainz/backend-go/internal/pyjson"
)

// count is a number of a file: its value, to compare, and as it was written, to answer with. The zero count is none.
type count struct {
	value  *big.Float
	stored any
}

// countOf takes what Python can compare with a number: a number, or true and false.
func countOf(value any) (count, error) {
	switch v := value.(type) {
	case bool:
		n := int64(0)
		if v {
			n = 1
		}
		return count{big.NewFloat(float64(n)), v}, nil
	case json.Number:
		if !strings.ContainsAny(string(v), ".eE") {
			if i, ok := new(big.Int).SetString(string(v), 10); ok {
				return count{new(big.Float).SetInt(i), v}, nil
			}
		}
		f, err := strconv.ParseFloat(string(v), 64)
		if err != nil {
			return count{}, err
		}
		return count{big.NewFloat(f), v}, nil
	}
	return count{}, fmt.Errorf("a %T where a number is expected", value)
}

// max is Python's max(c, other): c unless other is larger.
func (c count) max(other count) count {
	if other.value.Cmp(c.value) > 0 {
		return other
	}
	return c
}

var zero = count{new(big.Float), json.Number("0")}

type record struct {
	ExerciseID any `json:"exercise_id"`
	MaxReps    any `json:"max_reps"`
	MaxWeight  any `json:"max_weight"`
	reps       count
	weight     count
}

// records collects the days' records, in the order an exercise is first met.
type records struct {
	rows []*record
	byID map[string]*record
}

// add counts one day's sets in.
func (all *records) add(day any) error {
	object, ok := day.(*pyjson.Object)
	if !ok {
		return fmt.Errorf("a day is a %T, not an object", day)
	}
	value, there := object.Get("exercises")
	if !there {
		return nil
	}
	exercises, err := items(value)
	if err != nil {
		return err
	}
	for _, exercise := range exercises {
		id, err := member(exercise, "exercise_id")
		if err != nil {
			return err
		}
		switch id.(type) {
		case []any, *pyjson.Object:
			return fmt.Errorf("an exercise_id is a %T", id) // no key of a dict
		}
		key := fmt.Sprintf("%T %v", id, id)
		row := all.byID[key]
		if row == nil {
			row = &record{ExerciseID: id, reps: zero}
			all.rows, all.byID[key] = append(all.rows, row), row
		}
		sets, there := exercise.(*pyjson.Object).Get("sets") // member found a key in it
		if !there {
			continue
		}
		list, err := items(sets)
		if err != nil {
			return err
		}
		for _, set := range list {
			if err := row.add(set); err != nil {
				return err
			}
		}
	}
	return nil
}

func (row *record) add(value any) error {
	set, ok := value.(*pyjson.Object)
	if !ok {
		return fmt.Errorf("a set is a %T, not an object", value)
	}
	if reps, there := set.Get("reps"); there {
		n, err := countOf(reps)
		if err != nil {
			return err
		}
		row.reps = row.reps.max(n)
	}
	if weight, _ := set.Get("weight"); weight != nil {
		n, err := countOf(weight)
		if err != nil {
			return err
		}
		// Python's "max_weight or 0": none yet and a weight of 0 are both the whole number 0
		base := row.weight
		if base.value == nil || base.value.Sign() == 0 {
			base = zero
		}
		row.weight = base.max(n)
	}
	return nil
}

func (s *server) records(w http.ResponseWriter, _ *http.Request, person Person) {
	const failed = "Could not read workout records"
	dir := s.workoutDir(person)
	// ReadDir sorts by name, and so the days
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		fileFailed(w, err, failed)
		return
	}
	all := records{rows: []*record{}, byID: map[string]*record{}}
	for _, entry := range entries {
		if !datePattern.MatchString(stem(entry.Name())) {
			continue
		}
		day, err := s.load(filepath.Join(dir, entry.Name()))
		if err == nil {
			err = all.add(day)
		}
		if err != nil {
			fileFailed(w, err, failed)
			return
		}
	}
	for _, row := range all.rows {
		row.MaxReps, row.MaxWeight = row.reps.stored, row.weight.stored
	}
	writeJSON(w, http.StatusOK, map[string]any{"records": all.rows})
}
