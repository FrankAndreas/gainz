// The tests of backend/test_main.py's workouts and of test_hub_login.py's TestOwnWorkouts, and more. Everyone logs in
// as the fake hub's "Andreas", whose workouts are in workouts/hub1. Read failures: a folder where the file is read.
package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/frankandreas/gainz/backend/internal/api"
)

const (
	january = "/workouts?date_from=2026-01-01&date_to=2026-01-31"
	dayURL  = "/workouts/2026-01-15"
)

// entry is a POST /workouts body; without sets given, one of 10 reps.
func entry(exercise, date string, sets ...map[string]any) map[string]any {
	if len(sets) == 0 {
		sets = []map[string]any{{"reps": 10}}
	}
	return map[string]any{"exercise_id": exercise, "sets": sets, "date": date}
}

// post logs a workout as Andreas, which has to work.
func (a *testApp) post(body map[string]any) {
	a.t.Helper()
	if w := a.do("POST", "/workouts", body, a.login("Andreas")); w.Code != 200 {
		a.t.Errorf("POST %v: %d %s", body, w.Code, w.Body)
	}
}

func (a *testApp) get(path string) *httptest.ResponseRecorder {
	return a.do("GET", path, nil, a.login("Andreas"))
}

// dayPath is Andreas's file of that day.
func (a *testApp) dayPath(date string) string {
	return filepath.Join(a.dir, "workouts", "hub1", date+".json")
}

func (a *testApp) write(path, content string) {
	a.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		a.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		a.t.Fatal(err)
	}
}

func (a *testApp) read(path string) string {
	a.t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		a.t.Fatal(err)
	}
	return string(raw)
}

// folder puts a folder where a file was, so reading it fails.
func (a *testApp) folder(path string) {
	a.t.Helper()
	if err := os.RemoveAll(path); err != nil {
		a.t.Fatal(err)
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		a.t.Fatal(err)
	}
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return v
}

type day struct {
	Exercises []struct {
		ExerciseID string `json:"exercise_id"`
		Timestamp  string `json:"timestamp"`
	} `json:"exercises"`
}

// ids are the exercises of a day's answer, in order.
func ids(t *testing.T, w *httptest.ResponseRecorder) []string {
	t.Helper()
	found := []string{}
	for _, e := range decode[day](t, w).Exercises {
		found = append(found, e.ExerciseID)
	}
	return found
}

func status(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Errorf("%d %s, want %d", w.Code, w.Body, want)
	}
}

func TestGetExercises(t *testing.T) {
	a := newTestApp(t)
	data := decode[map[string]any](t, a.get("/exercises"))
	if data["bodyweight"] == nil || data["dumbbell"] == nil {
		t.Errorf("%v", data)
	}
}

func TestHandEditedExercisesKeepOrderAndKeys(t *testing.T) {
	a := newTestApp(t)
	a.write(filepath.Join(a.dir, "exercises.json"), `{
  "zuhause": [{"id": "klimmzug", "name": "Klimmz\u00fcge", "category": "zuhause", "muscle_groups": ["back"]}],
  "bodyweight": [],
  "hinweis": "Rücken gerade"
}`)
	w := a.get("/exercises")
	answers(t, w, 200, `{"zuhause": [{"id": "klimmzug", "name": "Klimmzüge", "category": "zuhause",
		"muscle_groups": ["back"]}], "bodyweight": [], "hinweis": "Rücken gerade"}`)
	body := w.Body.String()
	z, b, h := strings.Index(body, `"zuhause":`), strings.Index(body, `"bodyweight":`), strings.Index(body, `"hinweis":`)
	if !(0 <= z && z < b && b < h) {
		t.Errorf("order: %s", body)
	}
}

// Something of one's own next to the categories, e.g. a note, is no category: the exercises are still found.
func TestStrayEntryNextToTheCategoriesIsIgnored(t *testing.T) {
	a := newTestApp(t)
	h := a.login("Andreas")
	for _, stray := range []string{`"text"`, `""`, `1`, `true`, `null`, `{}`, `{"id": "note"}`} {
		a.write(filepath.Join(a.dir, "exercises.json"),
			`{"before": `+stray+`, "bodyweight": [{"id": "pushups"}], "after": `+stray+`}`)
		if w := a.do("POST", "/workouts", entry("pushups", "2026-01-15"), h); w.Code != 200 {
			t.Errorf("%s: %d %s", stray, w.Code, w.Body)
		}
		answers(t, a.do("POST", "/workouts", entry("note", "2026-01-15"), h), 404, `{"detail": "Exercise not found"}`)
	}
}

func TestValidEntry(t *testing.T) {
	a := newTestApp(t)
	answers(t, a.do("POST", "/workouts",
		entry("pushups", "2026-01-15", map[string]any{"reps": 10}, map[string]any{"reps": 8, "weight": 20.0}),
		a.login("Andreas")), 200, `{"message": "Workout logged successfully"}`)
}

func TestAppendsToExistingDay(t *testing.T) {
	a := newTestApp(t)
	a.post(entry("pushups", "2026-01-15"))
	a.post(entry("squats", "2026-01-15"))
	if got := ids(t, a.get(dayURL)); len(got) != 2 {
		t.Errorf("%v", got)
	}
}

func TestInvalidDateRejected(t *testing.T) {
	a := newTestApp(t)
	status(t, a.do("POST", "/workouts", entry("pushups", "../../etc/passwd"), a.login("Andreas")), 422)
}

func TestImpossibleCalendarDateRejected(t *testing.T) {
	a := newTestApp(t)
	status(t, a.do("POST", "/workouts", entry("pushups", "2026-02-31"), a.login("Andreas")), 422)
}

func TestUnknownExerciseRejected(t *testing.T) {
	a := newTestApp(t)
	answers(t, a.do("POST", "/workouts", entry("nonexistent", "2026-01-15"), a.login("Andreas")),
		404, `{"detail": "Exercise not found"}`)
	// Python looks the exercise up before it makes the person's folder
	if _, err := os.Stat(filepath.Join(a.dir, "workouts")); !os.IsNotExist(err) {
		t.Errorf("workouts folder: %v", err)
	}
}

func TestEmptyDayReturnsEmptyList(t *testing.T) {
	a := newTestApp(t)
	answers(t, a.get(dayURL), 200, `{"date": "2026-01-15", "exercises": []}`)
}

func TestLoggedWorkoutIsReturned(t *testing.T) {
	a := newTestApp(t)
	a.post(entry("squats", "2026-01-15", map[string]any{"reps": 15}))
	if got := ids(t, a.get(dayURL)); !slices.Equal(got, []string{"squats"}) {
		t.Errorf("%v", got)
	}
}

func TestInvalidDateInPathRejected(t *testing.T) {
	a := newTestApp(t)
	answers(t, a.get("/workouts/not-a-date"), 400, `{"detail": "date must be YYYY-MM-DD"}`)
}

func TestImpossibleCalendarDateInPathRejected(t *testing.T) {
	a := newTestApp(t)
	answers(t, a.get("/workouts/2026-02-31"), 400, `{"detail": "date must be a valid calendar date"}`)
}

func TestGetWorkoutReadFailureReturns500(t *testing.T) {
	a := newTestApp(t)
	a.post(entry("pushups", "2026-01-15"))
	a.folder(a.dayPath("2026-01-15"))
	answers(t, a.get(dayURL), 500, `{"detail": "Could not read workout data"}`)
}

func TestListWorkoutDatesNoWorkoutsReturnsEmpty(t *testing.T) {
	a := newTestApp(t)
	answers(t, a.get(january), 200, `{"dates": []}`)
}

func TestReturnsDatesWithWorkouts(t *testing.T) {
	a := newTestApp(t)
	a.post(entry("pushups", "2026-01-15"))
	answers(t, a.get(january), 200, `{"dates": ["2026-01-15"]}`)
}

func TestFiltersToDateRange(t *testing.T) {
	a := newTestApp(t)
	a.post(entry("pushups", "2026-01-10"))
	a.post(entry("pushups", "2026-01-20"))
	answers(t, a.get("/workouts?date_from=2026-01-15&date_to=2026-01-31"), 200, `{"dates": ["2026-01-20"]}`)
	// Both ends count, and of a value given twice the last
	answers(t, a.get("/workouts?date_from=2026-02-01&date_from=2026-01-10&date_to=2026-01-10"), 200,
		`{"dates": ["2026-01-10"]}`)
}

func TestReturnsDatesSortedAscending(t *testing.T) {
	a := newTestApp(t)
	for _, date := range []string{"2026-01-20", "2026-01-05", "2026-01-15"} {
		a.post(entry("pushups", date))
	}
	answers(t, a.get(january), 200, `{"dates": ["2026-01-05", "2026-01-15", "2026-01-20"]}`)
}

// Beside each day lies its .lock, and a write that was cut off leaves a .tmp: neither is a day.
func TestOnlyDaysAreListed(t *testing.T) {
	a := newTestApp(t)
	a.post(entry("pushups", "2026-01-15"))
	for _, name := range []string{"2026-01-16.json.lock", "2026-01-17.json.tmp", "notes.txt"} {
		a.write(filepath.Join(a.dir, "workouts", "hub1", name), "{")
	}
	answers(t, a.get(january), 200, `{"dates": ["2026-01-15"]}`)
	status(t, a.get("/records"), 200)
}

func TestInvalidDateFromRejected(t *testing.T) {
	a := newTestApp(t)
	answers(t, a.get("/workouts?date_from=not-a-date&date_to=2026-01-31"), 400,
		`{"detail": "date must be YYYY-MM-DD"}`)
}

func TestInvalidDateToRejected(t *testing.T) {
	a := newTestApp(t)
	answers(t, a.get("/workouts?date_from=2026-01-01&date_to=not-a-date"), 400,
		`{"detail": "date must be YYYY-MM-DD"}`)
}

// detail of a 422: where each complaint is.
func locs(t *testing.T, w *httptest.ResponseRecorder) []string {
	t.Helper()
	var body struct {
		Detail []struct {
			Loc  []any  `json:"loc"`
			Msg  string `json:"msg"`
			Type string `json:"type"`
		} `json:"detail"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 422 || len(body.Detail) == 0 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	found := []string{}
	for _, d := range body.Detail {
		if d.Msg == "" || d.Type != "value_error" {
			t.Errorf("%s", w.Body)
		}
		found = append(found, fmt.Sprint(d.Loc))
	}
	return found
}

func TestMissingDatesAreRefused(t *testing.T) {
	a := newTestApp(t)
	for path, want := range map[string][]string{
		"/workouts":                      {"[query date_from]", "[query date_to]"},
		"/workouts?date_from=2026-01-01": {"[query date_to]"},
		"/workouts?date_to=2026-01-01":   {"[query date_from]"},
	} {
		if got := locs(t, a.get(path)); !slices.Equal(got, want) {
			t.Errorf("%s: %v", path, got)
		}
	}
	// Empty is not missing
	status(t, a.get("/workouts?date_from=&date_to=2026-01-31"), 400)
	status(t, a.get("/workouts?date_from=%zz&date_to=2026-01-31"), 400)
}

func TestListWorkoutDatesIoErrorReturns500(t *testing.T) {
	a := newTestApp(t)
	a.post(entry("pushups", "2026-01-15"))
	folder := filepath.Join(a.dir, "workouts", "hub1")
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	a.write(folder, "no folder")
	answers(t, a.get(january), 500, `{"detail": "Could not read workout dates"}`)
}

func TestGetExercisesIoErrorReturns500(t *testing.T) {
	a := newTestApp(t)
	a.folder(filepath.Join(a.dir, "exercises.json"))
	answers(t, a.get("/exercises"), 500, `{"detail": "Could not read exercise data"}`)
}

func TestLogWorkoutExerciseReadFailureReturns500(t *testing.T) {
	a := newTestApp(t)
	a.folder(filepath.Join(a.dir, "exercises.json"))
	answers(t, a.do("POST", "/workouts", entry("pushups", "2026-01-15"), a.login("Andreas")),
		500, `{"detail": "Could not read exercise data"}`)
}

func TestLogWorkoutWriteFailureReturns500(t *testing.T) {
	a := newTestApp(t)
	a.folder(a.dayPath("2026-01-15"))
	answers(t, a.do("POST", "/workouts", entry("pushups", "2026-01-15"), a.login("Andreas")),
		500, `{"detail": "Could not save workout"}`)
}

// What Python can't use either is its bare 500, and is left as it is.
func TestUnusableFilesAreA500(t *testing.T) {
	a := newTestApp(t)
	const broken = `{"detail": "Internal Server Error"}`
	for _, content := range []string{`[]`, `{}`, `{"exercises": {}}`} {
		a.write(a.dayPath("2026-01-15"), content)
		answers(t, a.do("POST", "/workouts", entry("pushups", "2026-01-15"), a.login("Andreas")), 500, broken)
		if got := a.read(a.dayPath("2026-01-15")); got != content {
			t.Errorf("%s became %s", content, got)
		}
	}
	for _, content := range []string{``, `[]`, `{"a": [{"name": "no id"}]}`, `{"a": [{"id": "pushups"}, {"id": []}]}`} {
		a.write(filepath.Join(a.dir, "exercises.json"), content)
		answers(t, a.do("POST", "/workouts", entry("pushups", "2026-01-16"), a.login("Andreas")), 500, broken)
	}
}

func TestTwoWorkoutsAtOnceAreBothKept(t *testing.T) {
	a := newTestApp(t)
	h := a.login("Andreas")
	status(t, a.do("GET", "/me", nil, h), 200)
	var together sync.WaitGroup
	for range 20 {
		together.Go(func() {
			if w := a.do("POST", "/workouts", entry("pushups", "2026-01-15"), h); w.Code != 200 {
				t.Errorf("%d %s", w.Code, w.Body)
			}
		})
	}
	together.Wait()
	if got := ids(t, a.get(dayURL)); len(got) != 20 {
		t.Errorf("%d exercises", len(got))
	}
}

func TestUnknownKeysInADaySurvive(t *testing.T) {
	a := newTestApp(t)
	a.write(a.dayPath("2026-01-15"), `{"note": "x", "date": "2026-01-15", "exercises": [], "mood": 1.50}`)
	a.post(entry("pushups", "2026-01-15"))
	got := a.read(a.dayPath("2026-01-15"))
	if !strings.HasPrefix(got, "{\n  \"note\": \"x\",\n  \"date\": \"2026-01-15\",\n  \"exercises\": [\n") ||
		!strings.HasSuffix(got, "  ],\n  \"mood\": 1.5\n}") {
		t.Errorf("%s", got)
	}
}

func TestBrokenDayIsNotOverwritten(t *testing.T) {
	for name, content := range map[string]string{"empty": "", "cut off": `{"date": "2026-01-15", "exercises": [`} {
		t.Run(name, func(t *testing.T) {
			a := newTestApp(t)
			a.write(a.dayPath("2026-01-15"), content)
			status(t, a.do("POST", "/workouts", entry("pushups", "2026-01-15"), a.login("Andreas")), 500)
			status(t, a.get(dayURL), 500)
			status(t, a.get("/records"), 500)
			if got := a.read(a.dayPath("2026-01-15")); got != content {
				t.Errorf("became %q", got)
			}
		})
	}
}

// testdata/day_python.json is what the former Python backend wrote for these two posts.
func TestDayFileAsPythonWritesIt(t *testing.T) {
	a := newTestApp(t)
	var now time.Time
	a.handler = api.New(api.Deps{Store: a.store, Hub: a.client, People: a.people, Now: func() time.Time { return now }})
	now = time.Date(2026, 1, 5, 8, 30, 0, 42_999, time.Local)
	a.post(entry("pushups", "2026-01-05", map[string]any{"reps": 10}, map[string]any{"reps": 8, "weight": 20}))
	now = time.Date(2026, 1, 5, 18, 0, 0, 999, time.Local)
	a.post(map[string]any{"exercise_id": "pushups", "sets": []any{}, "date": "2026-01-05"})
	want := a.read("testdata/day_python.json")
	if got := a.read(a.dayPath("2026-01-05")); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestDateRules(t *testing.T) {
	a := newTestApp(t)
	h := a.login("Andreas")
	for _, date := range []string{"2026-02-31", "0000-01-01", "2026-1-5", "2026-13-01", "2026-01-05\n"} {
		body := locs(t, a.do("POST", "/workouts", entry("pushups", date), h))
		if !slices.Equal(body, []string{"[body date]"}) {
			t.Errorf("%q: %v", date, body)
		}
		escaped := strings.ReplaceAll(date, "\n", "%0A")
		status(t, a.get("/workouts/"+escaped), 400)
		status(t, a.get("/workouts?date_from="+escaped+"&date_to=2026-01-31"), 400)
		status(t, a.get("/workouts?date_from=2026-01-01&date_to="+escaped), 400)
	}
	status(t, a.do("POST", "/workouts", entry("pushups", "2028-02-29"), h), 200)
	// Starlette takes the address apart after decoding it: an encoded slash is another address
	answers(t, a.get("/workouts/2026%2F01"), 404, `{"detail": "Not Found"}`)
}

func TestBodyTooLarge(t *testing.T) {
	a := newTestApp(t)
	body := entry("pushups", "2026-01-15")
	body["note"] = strings.Repeat("x", 1<<20)
	status(t, a.do("POST", "/workouts", body, a.login("Andreas")), 413)
	body["note"] = strings.Repeat("x", 1<<19)
	status(t, a.do("POST", "/workouts", body, a.login("Andreas")), 200)
}

// jsonLogin is Andreas's login with the header a JSON body needs.
func (a *testApp) jsonLogin() http.Header {
	h := a.login("Andreas")
	h.Set("Content-Type", "application/json")
	return h
}

func TestWrongTypes(t *testing.T) {
	a := newTestApp(t)
	h := a.jsonLogin()
	with := func(sets string) string {
		return `{"exercise_id": "pushups", "date": "2026-01-15", "sets": ` + sets + `}`
	}
	for _, c := range []struct{ body, loc string }{
		{with(`[{"reps": "5"}]`), "[body sets 0 reps]"},
		{with(`[{"reps": 1.5}]`), "[body sets 0 reps]"},
		{with(`[{"reps": true}]`), "[body sets 0 reps]"},
		{with(`[{"reps": null}]`), "[body sets 0 reps]"},
		// A number with a fraction or an exponent has to fit 64 bits, as for Pydantic
		{with(`[{"reps": 9223372036854775808.0}]`), "[body sets 0 reps]"},
		{with(`[{"reps": -9223372036854775808.0}]`), "[body sets 0 reps]"},
		{with(`[{"reps": 1` + strings.Repeat("0", 5000) + `}]`), "[body sets 0 reps]"},
		{with(`[{"reps": 1}, {}]`), "[body sets 1 reps]"},
		{with(`[{"Reps": 5}]`), "[body sets 0 reps]"},
		{with(`[{"reps": 5, "weight": "20"}]`), "[body sets 0 weight]"},
		{with(`[{"reps": 5, "weight": 1` + strings.Repeat("0", 400) + `}]`), "[body sets 0 weight]"},
		{with(`[5]`), "[body sets 0]"},
		{with(`{}`), "[body sets]"},
		{with(`null`), "[body sets]"},
		{`{"exercise_id": "pushups", "date": "2026-01-15"}`, "[body sets]"},
		{`{"exercise_id": 1, "date": "2026-01-15", "sets": []}`, "[body exercise_id]"},
		{`{"date": "2026-01-15", "sets": []}`, "[body exercise_id]"},
		{`{"exercise_id": "pushups", "sets": []}`, "[body date]"},
		{`{"exercise_id": "pushups", "sets": [], "date": 20260115}`, "[body date]"},
		{`{"Exercise_id": "pushups", "sets": [], "date": "2026-01-15"}`, "[body exercise_id]"},
		{`[]`, "[body]"},
		{`null`, "[body]"},
		{``, "[body]"},
		{`{`, "[body]"},
		{`{"exercise_id": "pushups", "date": "2026-01-15", "sets": []} x`, "[body]"},
		{with(`[{"reps": 5, "weight": NaN}]`), "[body]"},
		{with(`[{"reps": 5, "weight": Infinity}]`), "[body]"},
		{with(`[{"reps": 5, "weight": 1e400}]`), "[body]"},
	} {
		if got := locs(t, a.send("POST", "/workouts", c.body, h)); !slices.Equal(got, []string{c.loc}) {
			t.Errorf("%.80s: %v, want %s", c.body, got, c.loc)
		}
	}
	// FastAPI reads a body as JSON only when it says it is
	body := with(`[]`)
	for _, kind := range []string{"", "text/plain", "json", "text/json"} {
		h.Set("Content-Type", kind)
		status(t, a.send("POST", "/workouts", body, h), 422)
	}
	for _, kind := range []string{"Application/JSON; charset=utf-8", "application/vnd.x+json"} {
		h.Set("Content-Type", kind)
		status(t, a.send("POST", "/workouts", body, h), 200)
	}
	h.Set("Content-Type", "application/json")
	answers(t, a.send("POST", "/workouts", with("[]")+"\xff", h), 400,
		`{"detail": "There was an error parsing the body"}`)
}

// What Python takes and writes as numbers.
func TestNumbersAsPythonWritesThem(t *testing.T) {
	a := newTestApp(t)
	body := `{"exercise_id": "pushups", "date": "2026-01-15", "sets": [{"reps": 5.0, "weight": -0}, {"reps": -0,
		"weight": -0.0}, {"reps": 1e2, "weight": 1e16}], "extra": 1}`
	status(t, a.send("POST", "/workouts", body, a.jsonLogin()), 200)
	got := strings.Join(strings.Fields(a.read(a.dayPath("2026-01-15"))), "")
	want := `"sets":[{"reps":5,"weight":0.0},{"reps":0,"weight":-0.0},{"reps":100,"weight":1e+16}],"timestamp"`
	if !strings.Contains(got, want) {
		t.Errorf("%s", got)
	}
}

func TestEmptySetsAccepted(t *testing.T) {
	a := newTestApp(t)
	status(t, a.send("POST", "/workouts", `{"exercise_id": "pushups", "sets": [], "date": "2026-01-15"}`,
		a.jsonLogin()), 200)
}

func TestAWriteFinishesWhenTheClientHangsUp(t *testing.T) {
	a := newTestApp(t)
	gone, hangUp := context.WithCancel(context.Background())
	hangUp()
	r := httptest.NewRequestWithContext(gone, "POST", "/workouts",
		strings.NewReader(`{"exercise_id": "pushups", "sets": [], "date": "2026-01-15"}`))
	r.Header = a.jsonLogin()
	a.handler.ServeHTTP(httptest.NewRecorder(), r)
	if got := ids(t, a.get(dayURL)); len(got) != 1 {
		t.Errorf("%v", got)
	}
}

func TestWorkoutsAreTheLoginsOwn(t *testing.T) {
	a := newTestApp(t)
	andreas, lena := a.login("Andreas"), a.login("Lena")
	status(t, a.do("POST", "/workouts", workout, andreas), 200)
	other := entry("squats", "2026-01-05", map[string]any{"reps": 20})
	status(t, a.do("POST", "/workouts", other, lena), 200)

	answers(t, a.do("GET", january, nil, andreas), 200, `{"dates": ["2026-01-05"]}`)
	if got := ids(t, a.do("GET", "/workouts/2026-01-05?user_id=hub2", nil, andreas)); !slices.Equal(got, []string{"pushups"}) {
		t.Errorf("%v", got)
	}
	found := records(t, a.do("GET", "/records?user_id=hub2", nil, andreas))
	if len(found) != 1 || found[0]["exercise_id"] != "pushups" {
		t.Errorf("%v", found)
	}
	if got := ids(t, a.do("GET", "/workouts/2026-01-05", nil, lena)); !reflect.DeepEqual(got, []string{"squats"}) {
		t.Errorf("%v", got)
	}
}

func TestUserIdInBodyIgnored(t *testing.T) {
	a := newTestApp(t)
	body := entry("pushups", "2026-01-05")
	body["user_id"] = "hub2"
	a.post(body)
	if _, err := os.Stat(a.dayPath("2026-01-05")); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(a.dir, "workouts", "hub"+strconv.Itoa(2))); !os.IsNotExist(err) {
		t.Errorf("hub2: %v", err)
	}
}

func TestLinkedPersonSeesOldWorkouts(t *testing.T) {
	a := newTestApp(t)
	a.write(a.store.UsersPath(), `{"users": [{"id": "user1", "name": "Andreas"}]}`)
	a.write(filepath.Join(a.dir, "workouts", "user1", "2026-01-05.json"),
		`{"date": "2026-01-05", "exercises": [{"exercise_id": "planks", "sets": []}]}`)
	if got := ids(t, a.get("/workouts/2026-01-05")); !slices.Equal(got, []string{"planks"}) {
		t.Errorf("%v", got)
	}
}
