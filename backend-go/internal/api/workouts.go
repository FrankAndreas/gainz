package api

// The exercises and each person's days, workouts/<id>/<date>.json (backend/main.py).

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/frankandreas/gainz/backend-go/internal/pyjson"
)

const (
	maxBody = 1 << 20
	// Python's int() reads no longer a number, so a file holding one would be lost to the Python backend
	maxDigits = 4300
)

// datePattern is Python's _DATE_RE, whose \d is any decimal digit.
var datePattern = regexp.MustCompile(`^\p{Nd}{4}-\p{Nd}{2}-\p{Nd}{2}$`)

// checkDate is what is wrong with a date ("": nothing).
func checkDate(date string) string {
	if !datePattern.MatchString(date) {
		return "date must be YYYY-MM-DD"
	}
	// Python's years start at 1
	if _, err := time.Parse("2006-01-02", date); err != nil || strings.HasPrefix(date, "0000") {
		return "date must be a valid calendar date"
	}
	return ""
}

func (s *server) exercisesPath() string { return filepath.Join(s.Store.Dir(), "exercises.json") }

// workoutDir is the person's folder of days.
func (s *server) workoutDir(person Person) string {
	return filepath.Join(s.Store.Dir(), "workouts", person.ID)
}

// asStored is a file's JSON as Python would give it on: keys in their order, of a repeated one the last value.
func (s *server) asStored(path string) (json.RawMessage, error) {
	data, err := s.Store.Read(path)
	if err != nil {
		return nil, err
	}
	return pyjson.Indent(data)
}

// load is the file's value, as pyjson.Decode gives it.
func (s *server) load(path string) (any, error) {
	data, err := s.Store.Read(path)
	if err != nil {
		return nil, err
	}
	return pyjson.Decode(data)
}

// items is what Python's "for x in value" meets in a list; an empty text or object has nothing to meet. Anything else
// is an error: Python would fail at it or at its first item.
func items(value any) ([]any, error) {
	switch v := value.(type) {
	case []any:
		return v, nil
	case string:
		if v == "" {
			return nil, nil
		}
	case *pyjson.Object:
		if v.Len() == 0 {
			return nil, nil
		}
	}
	return nil, fmt.Errorf("a %T where a list is expected", value)
}

// member is value[key] of an object; an error if value is none or lacks the key.
func member(value any, key string) (any, error) {
	object, ok := value.(*pyjson.Object)
	if !ok {
		return nil, fmt.Errorf("a %T where an object is expected", value)
	}
	found, ok := object.Get(key)
	if !ok {
		return nil, fmt.Errorf("no %q", key)
	}
	return found, nil
}

func (s *server) exercises(w http.ResponseWriter, _ *http.Request, _ Person) {
	data, err := s.asStored(s.exercisesPath())
	if err != nil {
		fileFailed(w, err, "Could not read exercise data")
		return
	}
	writeJSON(w, http.StatusOK, data)
}

// knownExercise tells whether some category of exercises.json has an exercise with this id.
func (s *server) knownExercise(id string) (bool, error) {
	data, err := s.load(s.exercisesPath())
	if err != nil {
		return false, err
	}
	categories, ok := data.(*pyjson.Object)
	if !ok {
		return false, fmt.Errorf("exercises.json: a %T where an object is expected", data)
	}
	known := false
	for _, category := range categories.Keys() {
		value, _ := categories.Get(category)
		exercises, err := items(value)
		if err != nil {
			return false, fmt.Errorf("exercises.json: %w", err)
		}
		for _, exercise := range exercises {
			found, err := member(exercise, "id")
			if err != nil {
				return false, fmt.Errorf("exercises.json: %w", err)
			}
			switch found.(type) {
			case []any, *pyjson.Object: // Python can't put these in its set of ids
				return false, fmt.Errorf("exercises.json: an id is a %T", found)
			}
			known = known || found == id
		}
	}
	return known, nil
}

// workoutEntry is a POST /workouts body, its sets ready to be written.
type workoutEntry struct {
	exerciseID string
	sets       []any
	date       string
}

// isJSON tells whether FastAPI would read a body of this Content-Type as JSON.
func isJSON(contentType string) bool {
	kind, _, _ := strings.Cut(contentType, ";")
	main, sub, ok := strings.Cut(strings.ToLower(strings.TrimSpace(kind)), "/")
	return ok && main == "application" && !strings.Contains(sub, "/") && (sub == "json" || strings.HasSuffix(sub, "+json"))
}

// readEntry is the request's workout; without one it has answered.
func readEntry(w http.ResponseWriter, r *http.Request) (workoutEntry, bool) {
	var wrong complaints
	refuse := func() (workoutEntry, bool) {
		writeError(w, http.StatusUnprocessableEntity, wrong)
		return workoutEntry{}, false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "Request body too large")
		return workoutEntry{}, false
	case err != nil, isJSON(r.Header.Get("Content-Type")) && !utf8.Valid(raw):
		writeError(w, http.StatusBadRequest, "There was an error parsing the body")
		return workoutEntry{}, false
	case len(raw) == 0:
		wrong.add("Field required", "body")
		return refuse()
	case !isJSON(r.Header.Get("Content-Type")):
		wrong.add("Input should be a valid dictionary", "body")
		return refuse()
	}
	value, err := pyjson.Decode(bytes.TrimPrefix(raw, []byte("\ufeff")))
	if err != nil {
		wrong.add("JSON decode error", "body")
		return refuse()
	}
	body, ok := value.(*pyjson.Object)
	if !ok {
		wrong.add("Input should be a valid dictionary", "body")
		return refuse()
	}
	entry := workoutEntry{sets: []any{}}
	// text is a required text field; "" and false without one
	text := func(key string) (string, bool) {
		value, there := body.Get(key)
		found, ok := value.(string)
		switch {
		case !there:
			wrong.add("Field required", "body", key)
		case !ok:
			wrong.add("Input should be a valid string", "body", key)
		}
		return found, ok
	}
	entry.exerciseID, _ = text("exercise_id")
	switch value, there := body.Get("sets"); sets := value.(type) {
	case []any:
		for i, set := range sets {
			entry.sets = append(entry.sets, readSet(set, i, &wrong))
		}
	default:
		if there {
			wrong.add("Input should be a valid list", "body", "sets")
		} else {
			wrong.add("Field required", "body", "sets")
		}
	}
	if date, ok := text("date"); ok {
		if msg := checkDate(date); msg != "" {
			wrong.add("Value error, "+msg, "body", "date")
		}
		entry.date = date
	}
	if len(wrong) > 0 {
		return refuse()
	}
	return entry, true
}

// readSet is one set as the file has it: {"reps": int, "weight": float or null}.
func readSet(value any, i int, wrong *complaints) *pyjson.Object {
	set, ok := value.(*pyjson.Object)
	if !ok {
		wrong.add("Input should be a valid dictionary", "body", "sets", i)
		return nil
	}
	stored := pyjson.NewObject()
	reps, there := set.Get("reps")
	number, _ := reps.(json.Number)
	whole, ok := wholeNumber(number)
	switch {
	case !there:
		wrong.add("Field required", "body", "sets", i, "reps")
	case !ok:
		wrong.add("Input should be a valid integer", "body", "sets", i, "reps")
	}
	stored.Set("reps", whole)
	stored.Set("weight", nil)
	if weight, _ := set.Get("weight"); weight != nil {
		number, _ := weight.(json.Number)
		f, err := strconv.ParseFloat(string(number), 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			wrong.add("Input should be a valid number", "body", "sets", i, "weight")
			return stored
		}
		if f == 0 && !strings.ContainsAny(string(number), ".eE") {
			f = 0 // "-0" is Python's int 0, so 0.0 and not -0.0
		}
		stored.Set("weight", json.Number(pyjson.Float(f)))
	}
	return stored
}

// wholeNumber is a JSON number without a fraction (5, 5.0, 5e0) as an integer's text.
func wholeNumber(number json.Number) (json.Number, bool) {
	text := string(number)
	if !strings.ContainsAny(text, ".eE") {
		i, ok := new(big.Int).SetString(text, 10)
		if !ok || len(strings.TrimPrefix(text, "-")) > maxDigits {
			return "", false
		}
		return json.Number(i.String()), true
	}
	f, err := strconv.ParseFloat(text, 64)
	// Pydantic turns only a float inside int64 into an int
	if err != nil || f != math.Trunc(f) || f >= math.MaxInt64 || f <= math.MinInt64 {
		return "", false
	}
	return json.Number(strconv.FormatInt(int64(f), 10)), true
}

// timestamp is datetime.now().isoformat(): local time without a zone, the microseconds only when there are some.
func timestamp(now time.Time) string {
	now = now.Local()
	text := now.Format("2006-01-02T15:04:05")
	if micro := now.Nanosecond() / 1000; micro != 0 {
		text += fmt.Sprintf(".%06d", micro)
	}
	return text
}

// appendEntry is the day's text with the exercise added; all else the file holds stays.
func appendEntry(data []byte, exercise *pyjson.Object) ([]byte, error) {
	value, err := pyjson.Decode(data)
	if err != nil {
		return nil, err
	}
	exercises, err := member(value, "exercises")
	if err != nil {
		return nil, err
	}
	list, ok := exercises.([]any)
	if !ok {
		return nil, fmt.Errorf(`"exercises" is a %T, not a list`, exercises)
	}
	day := value.(*pyjson.Object) // member found a key in it
	day.Set("exercises", append(list, exercise))
	return pyjson.Encode(day)
}

func (s *server) logWorkout(w http.ResponseWriter, r *http.Request, person Person) {
	entry, ok := readEntry(w, r)
	if !ok {
		return
	}
	known, err := s.knownExercise(entry.exerciseID)
	if err != nil {
		fileFailed(w, err, "Could not read exercise data")
		return
	}
	if !known {
		writeError(w, http.StatusNotFound, "Exercise not found")
		return
	}
	// As Python: a folder that can't be made is its bare 500
	dir := s.workoutDir(person)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fileFailed(w, err, "Internal Server Error")
		return
	}
	// The request's context is not asked: the write finishes when the client has hung up
	err = s.Store.Update(filepath.Join(dir, entry.date+".json"),
		[]byte(`{"date": `+pyjson.Quote(entry.date)+`, "exercises": []}`),
		func(data []byte) ([]byte, error) {
			exercise := pyjson.NewObject()
			exercise.Set("exercise_id", entry.exerciseID)
			exercise.Set("sets", entry.sets)
			exercise.Set("timestamp", timestamp(s.Now()))
			return appendEntry(data, exercise)
		})
	if err != nil {
		fileFailed(w, err, "Could not save workout")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "Workout logged successfully"})
}

// query is the parameter as Starlette reads it, where r.URL.Query() would differ: of several the last counts, and one
// with a broken escape is there all the same.
func query(r *http.Request, name string) (value string, there bool) {
	unescape := func(s string) string {
		if decoded, err := url.QueryUnescape(s); err == nil {
			return decoded
		}
		return s
	}
	for pair := range strings.SplitSeq(r.URL.RawQuery, "&") {
		key, v, _ := strings.Cut(pair, "=")
		if pair != "" && unescape(key) == name {
			value, there = unescape(v), true
		}
	}
	return value, there
}

// stem is pathlib's: the name without its last suffix.
func stem(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 && i < len(name)-1 {
		return name[:i]
	}
	return name
}

// noFolder tells whether Python's Path.exists() would say no.
func noFolder(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

func (s *server) workoutDates(w http.ResponseWriter, r *http.Request, person Person) {
	from, hasFrom := query(r, "date_from")
	to, hasTo := query(r, "date_to")
	var wrong complaints
	if !hasFrom {
		wrong.add("Field required", "query", "date_from")
	}
	if !hasTo {
		wrong.add("Field required", "query", "date_to")
	}
	if len(wrong) > 0 {
		writeError(w, http.StatusUnprocessableEntity, wrong)
		return
	}
	for _, date := range []string{from, to} {
		if msg := checkDate(date); msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
	}
	// ReadDir sorts by name, and so the days
	entries, err := os.ReadDir(s.workoutDir(person))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		fileFailed(w, err, "Could not read workout dates")
		return
	}
	dates := []string{}
	for _, entry := range entries {
		if day := stem(entry.Name()); datePattern.MatchString(day) && from <= day && day <= to {
			dates = append(dates, day)
		}
	}
	writeJSON(w, http.StatusOK, map[string][]string{"dates": dates})
}

func (s *server) workout(w http.ResponseWriter, r *http.Request, person Person) {
	date := r.PathValue("date")
	if msg := checkDate(date); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	path := filepath.Join(s.workoutDir(person), date+".json")
	if _, err := os.Stat(path); noFolder(err) {
		writeJSON(w, http.StatusOK, map[string]any{"date": date, "exercises": []any{}})
		return
	}
	data, err := s.asStored(path)
	if err != nil {
		fileFailed(w, err, "Could not read workout data")
		return
	}
	writeJSON(w, http.StatusOK, data)
}
