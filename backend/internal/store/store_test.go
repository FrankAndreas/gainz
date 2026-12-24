package store_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/frankandreas/gainz/backend/internal/store"
)

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func noTmp(t *testing.T, dir string) {
	t.Helper()
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

// testdata holds what the former Python backend wrote on its first start.
func TestInitWritesWhatPythonWrites(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s := store.New(dir)
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if s.Dir() != dir || s.UsersPath() != filepath.Join(dir, "users.json") {
		t.Errorf("Dir %s, UsersPath %s", s.Dir(), s.UsersPath())
	}
	for _, name := range []string{"users.json", "exercises.json"} {
		path := filepath.Join(dir, name)
		if got, want := read(t, path), read(t, filepath.Join("testdata", name)); got != want {
			t.Errorf("%s:\n%q\nwant\n%q", name, got, want)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		// 0644 as far as the umask allows
		if info.Mode().Perm()&^0o644 != 0 || info.Mode().Perm()&0o600 != 0o600 {
			t.Errorf("%s has mode %v", name, info.Mode())
		}
	}
	noTmp(t, dir)
}

func TestInitLeavesExistingFilesAlone(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "users.json"), `{"users": [{"id": "anna"}]}`)
	put(t, filepath.Join(dir, "exercises.json"), `not even JSON`)
	if err := store.New(dir).Init(); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(dir, "users.json")); got != `{"users": [{"id": "anna"}]}` {
		t.Errorf("users.json: %s", got)
	}
	if got := read(t, filepath.Join(dir, "exercises.json")); got != "not even JSON" {
		t.Errorf("exercises.json: %s", got)
	}
}

func TestInitFailsWithTheFoldersPathWhenItCantWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes everywhere")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	err := store.New(dir).Init()
	if err == nil || !strings.Contains(err.Error(), dir) {
		t.Errorf("Init: %v", err)
	}
	// Nor can a folder that isn't there be made
	missing := filepath.Join(dir, "data")
	if err := store.New(missing).Init(); err == nil || !strings.Contains(err.Error(), missing) {
		t.Errorf("Init: %v", err)
	}
}

func TestReadRefusesWhatIsNoJSON(t *testing.T) {
	dir := t.TempDir()
	s := store.New(dir)
	path := filepath.Join(dir, "day.json")
	if _, err := s.Read(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing file: %v", err)
	}
	for _, text := range []string{"", `{"date": "2026-01-15", "exer`, "\"\xff\""} {
		put(t, path, text)
		if got, err := s.Read(path); err == nil {
			t.Errorf("Read of %q = %q, want an error", text, got)
		}
	}
	put(t, path, `{"a": 1}`)
	if got, err := s.Read(path); err != nil || string(got) != `{"a": 1}` {
		t.Errorf("Read = %q, %v", got, err)
	}
}

func TestUpdateStartsFromTheFallbackForAMissingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "day.json")
	err := store.New(dir).Update(path, []byte(`[]`), func(data []byte) ([]byte, error) {
		return append([]byte(`{"was": `), append(data, '}')...), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, path); got != `{"was": []}` {
		t.Errorf("written: %s", got)
	}
	noTmp(t, dir)
}

func TestUpdateNeverOverwritesWhatIsNoJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "day.json")
	for _, text := range []string{"", `{"date": "2026-01-15", "exer`} {
		put(t, path, text)
		err := store.New(dir).Update(path, []byte(`{}`), func([]byte) ([]byte, error) {
			t.Error("change was called")
			return []byte(`{}`), nil
		})
		if err == nil || read(t, path) != text {
			t.Errorf("Update of %q: %v, now %q", text, err, read(t, path))
		}
	}
}

func TestAFailingChangeWritesNothing(t *testing.T) {
	dir := t.TempDir()
	s := store.New(dir)
	path := filepath.Join(dir, "users.json")
	put(t, path, `{"a": 1}`)
	refused := errors.New("refused")
	err := s.Update(path, nil, func([]byte) ([]byte, error) { return []byte(`{"a": 2}`), refused })
	if !errors.Is(err, refused) {
		t.Errorf("Update: %v", err)
	}
	if got := read(t, path); got != `{"a": 1}` {
		t.Errorf("file: %s", got)
	}
	noTmp(t, dir)
}

func TestConcurrentUpdatesAllCount(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "count.json")
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			err := store.New(dir).Update(path, []byte(`0`), func(data []byte) ([]byte, error) {
				var n int
				if err := json.Unmarshal(data, &n); err != nil {
					return nil, err
				}
				time.Sleep(time.Millisecond)
				return json.Marshal(n + 1)
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := read(t, path); got != "20" {
		t.Errorf("count %s, want 20", got)
	}
}

// Python's filelock and link-user hold the same lock: flock on <path>.lock.
func TestReadAndUpdateWaitForTheFilesLock(t *testing.T) {
	dir := t.TempDir()
	s := store.New(dir)
	path := filepath.Join(dir, "users.json")
	put(t, path, `{}`)
	for name, use := range map[string]func() error{
		"Read": func() error { _, err := s.Read(path); return err },
		"Update": func() error {
			return s.Update(path, nil, func(data []byte) ([]byte, error) { return data, nil })
		},
	} {
		lock, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- use() }()
		select {
		case <-done:
			t.Errorf("%s didn't wait for the lock", name)
		case <-time.After(100 * time.Millisecond):
		}
		lock.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s still waits", name)
		}
	}
}

// The browser tests run a backend with a data folder of their own, never backend/data (real workouts).
func TestDataDirFromTheEnvironment(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	if got := store.DefaultDir(); got != dir {
		t.Errorf("DefaultDir = %s, want %s", got, dir)
	}
	t.Setenv("DATA_DIR", "")
	if got := store.DefaultDir(); got != "/app/backend/data" {
		t.Errorf("DefaultDir = %s", got)
	}
}
