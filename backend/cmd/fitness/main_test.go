package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAnUnknownCommandShowsTheUsage(t *testing.T) {
	for _, args := range [][]string{{"nonsense"}, {"serve", "extra"}, {"serve", "--port", "0"}, {"healthcheck", "x"}} {
		var out strings.Builder
		if code := run(args, io.Discard, &out); code != 2 || !strings.Contains(out.String(), "usage: fitness") {
			t.Errorf("%v: exit %d, %q", args, code, out.String())
		}
	}
}

func TestServeAddrIsEveryInterface(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{{nil, "0.0.0.0:8000"}, {[]string{"--port", "8123"}, "0.0.0.0:8123"}} {
		if got, err := serveAddr(c.args); err != nil || got != c.want {
			t.Errorf("serveAddr(%v) = %q, %v", c.args, got, err)
		}
	}
}

func TestHealthcheck(t *testing.T) {
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			status = http.StatusNotFound
		}
		w.WriteHeader(status)
	}))
	defer server.Close()
	if err := healthcheck(server.URL + "/health"); err != nil {
		t.Errorf("healthy: %v", err)
	}
	status = http.StatusInternalServerError
	if err := healthcheck(server.URL + "/health"); err == nil {
		t.Error("a 500 is not healthy")
	}
	server.Close()
	if err := healthcheck(server.URL + "/health"); err == nil {
		t.Error("nothing listens")
	}
}

func TestServeStopsOnlyAfterTheRunningRequests(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	slow := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		io.WriteString(w, "done")
	})
	ctx, stop := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- serveUntil(ctx, listener, slow) }()
	answer := make(chan string, 1)
	go func() {
		resp, err := http.Get("http://" + listener.Addr().String())
		if err != nil {
			answer <- err.Error()
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		answer <- string(body)
	}()
	<-started
	stop()
	select {
	case err := <-served:
		t.Fatalf("stopped with a request running: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if err := <-served; err != nil {
		t.Errorf("serve: %v", err)
	}
	if got := <-answer; got != "done" {
		t.Errorf("answer %q", got)
	}
}

func TestServeFailsWithoutADataFolder(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATA_DIR", file)
	var out strings.Builder
	if code := run([]string{"serve"}, io.Discard, &out); code != 1 || !strings.Contains(out.String(), file) {
		t.Errorf("exit %d, %q", code, out.String())
	}
}
