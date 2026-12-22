// The tests of backend/test_main.py's TestGetRecords, and more.
package api_test

import (
	"net/http/httptest"
	"testing"
)

// records are the rows of GET /records.
func records(t *testing.T, w *httptest.ResponseRecorder) []map[string]any {
	t.Helper()
	return decode[struct{ Records []map[string]any }](t, w).Records
}

// recordOf is that exercise's row.
func recordOf(t *testing.T, a *testApp, exercise string) map[string]any {
	t.Helper()
	for _, row := range records(t, a.get("/records")) {
		if row["exercise_id"] == exercise {
			return row
		}
	}
	t.Fatalf("no record of %s", exercise)
	return nil
}

func TestGetRecordsNoWorkoutsReturnsEmpty(t *testing.T) {
	a := newTestApp(t)
	answers(t, a.get("/records"), 200, `{"records": []}`)
}

func TestReturnsMaxRepsAcrossAllDays(t *testing.T) {
	a := newTestApp(t)
	for date, reps := range map[string]int{"2026-01-10": 8, "2026-01-11": 15, "2026-01-12": 10} {
		a.post(entry("pushups", date, map[string]any{"reps": reps}))
	}
	if got := recordOf(t, a, "pushups")["max_reps"]; got != 15.0 {
		t.Errorf("max_reps %v", got)
	}
}

func TestReturnsMaxWeightAcrossAllDays(t *testing.T) {
	a := newTestApp(t)
	for date, weight := range map[string]float64{"2026-01-10": 10, "2026-01-11": 20, "2026-01-12": 15} {
		a.post(entry("bicep_curls", date, map[string]any{"reps": 10, "weight": weight}))
	}
	if got := recordOf(t, a, "bicep_curls")["max_weight"]; got != 20.0 {
		t.Errorf("max_weight %v", got)
	}
}

func TestMaxWeightNullForBodyweightExercise(t *testing.T) {
	a := newTestApp(t)
	a.post(entry("pushups", "2026-01-10"))
	row := recordOf(t, a, "pushups")
	if got, there := row["max_weight"]; !there || got != nil {
		t.Errorf("%v", row)
	}
}

func TestMultipleExercisesReturned(t *testing.T) {
	a := newTestApp(t)
	a.post(entry("pushups", "2026-01-10"))
	a.post(entry("squats", "2026-01-10"))
	found := map[any]bool{}
	for _, row := range records(t, a.get("/records")) {
		found[row["exercise_id"]] = true
	}
	if len(found) != 2 || !found["pushups"] || !found["squats"] {
		t.Errorf("%v", found)
	}
}

func TestGetRecordsIoErrorReturns500(t *testing.T) {
	a := newTestApp(t)
	a.post(entry("pushups", "2026-01-10"))
	a.folder(a.dayPath("2026-01-10"))
	answers(t, a.get("/records"), 500, `{"detail": "Could not read workout records"}`)
}

// In the order an exercise is first met going through the days; a weight of 0 or below counts as 0, as in Python.
func TestRecordsAsPythonCountsThem(t *testing.T) {
	a := newTestApp(t)
	a.write(a.dayPath("2026-01-11"), `{"exercises": [{"exercise_id": "squats", "sets": [{"reps": 7}]},
		{"exercise_id": "pushups", "sets": [{"reps": 30.5, "weight": null}, {"weight": 2}]}]}`)
	a.write(a.dayPath("2026-01-10"), `{"exercises": [{"exercise_id": "planks"},
		{"exercise_id": "pushups", "sets": [{"reps": 3, "weight": 0.0}]},
		{"exercise_id": "squats", "sets": [{"reps": -1, "weight": -5}]}]}`)
	a.write(a.dayPath("2026-01-12"), `{}`)
	answers(t, a.get("/records"), 200, `{"records": [
		{"exercise_id": "planks", "max_reps": 0, "max_weight": null},
		{"exercise_id": "pushups", "max_reps": 30.5, "max_weight": 2},
		{"exercise_id": "squats", "max_reps": 7, "max_weight": 0}]}`)
}

func TestUnusableDaysGiveNoRecords(t *testing.T) {
	a := newTestApp(t)
	for _, content := range []string{
		`[]`, `{"exercises": null}`, `{"exercises": [{}]}`, `{"exercises": [{"exercise_id": []}]}`,
		`{"exercises": [{"exercise_id": "a", "sets": null}]}`,
		`{"exercises": [{"exercise_id": "a", "sets": [{"reps": "5"}]}]}`,
		`{"exercises": [{"exercise_id": "a", "sets": [{"reps": null}]}]}`,
		`{"exercises": [{"exercise_id": "a", "sets": [{"weight": "5"}]}]}`,
	} {
		a.write(a.dayPath("2026-01-10"), content)
		answers(t, a.get("/records"), 500, `{"detail": "Internal Server Error"}`)
	}
}
