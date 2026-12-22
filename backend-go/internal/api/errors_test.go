package api

import (
	"net/http/httptest"
	"testing"
)

func TestAnErrorIsItsDetail(t *testing.T) {
	for _, c := range []struct {
		detail any
		want   string
	}{
		{"Exercise <not> found", `{"detail":"Exercise <not> found"}`},
		{map[string]string{"code": "csrf"}, `{"detail":{"code":"csrf"}}`},
	} {
		w := httptest.NewRecorder()
		writeError(w, 403, c.detail)
		if w.Code != 403 || w.Body.String() != c.want {
			t.Errorf("%d %s, want %s", w.Code, w.Body, c.want)
		}
	}
}

func TestWhatCantBeWrittenAsJSONIsA500(t *testing.T) {
	w := httptest.NewRecorder()
	writeJSON(w, 200, func() {})
	if w.Code != 500 || w.Body.String() != `{"detail":"Internal Server Error"}` {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}
