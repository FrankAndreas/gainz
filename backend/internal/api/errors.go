package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"syscall"
)

// writeJSON answers with v as JSON, "<", ">" and "&" left as they are.
func writeJSON(w http.ResponseWriter, status int, v any) {
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(v); err != nil {
		slog.Error("An answer can't be written as JSON", "error", err)
		writeError(w, http.StatusInternalServerError, "Internal Server Error")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(bytes.TrimSuffix(body.Bytes(), []byte("\n"))) // the client is gone: nothing to do
}

// writeError answers as FastAPI's HTTPException does: {"detail": …}, detail a text or an object like {"code": …}.
func writeError(w http.ResponseWriter, status int, detail any) {
	writeJSON(w, status, map[string]any{"detail": detail})
}

// fileFailed is the 500 for a file that couldn't be used. As in Python, only an error of the system (OSError there)
// has the route's own detail; a file that isn't what it should be gets the bare one.
func fileFailed(w http.ResponseWriter, err error, detail string) {
	var system syscall.Errno
	if !errors.As(err, &system) {
		detail = "Internal Server Error"
	}
	slog.Error(detail, "error", err)
	writeError(w, http.StatusInternalServerError, detail)
}

// invalid is one complaint of a 422, where FastAPI's answer has Pydantic's.
type invalid struct {
	Loc  []any  `json:"loc"`
	Msg  string `json:"msg"`
	Type string `json:"type"`
}

type complaints []invalid

func (c *complaints) add(msg string, loc ...any) {
	*c = append(*c, invalid{Loc: loc, Msg: msg, Type: "value_error"})
}
