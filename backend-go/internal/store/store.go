// Package store is the data folder: the JSON files the Python backend reads and writes too. Each file is used under a
// lock of its own (flock on <path>.lock, as Python's filelock) and replaced as a whole.
package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/frankandreas/gainz/backend-go/internal/pyjson"
)

// DefaultDir is DATA_DIR, else the folder the images mount.
func DefaultDir() string {
	if dir := os.Getenv("DATA_DIR"); dir != "" {
		return dir
	}
	return "/app/backend/data"
}

// Store is one data folder.
type Store struct{ dir string }

// New is the store in dir.
func New(dir string) *Store { return &Store{dir: dir} }

// Dir is the data folder.
func (s *Store) Dir() string { return s.dir }

// UsersPath is the file with the people.
func (s *Store) UsersPath() string { return filepath.Join(s.dir, "users.json") }

// What a first start writes (initialize_data in backend/main.py), in Python's key order.
const (
	firstUsers     = `{"users": []}`
	firstExercises = `{
	"bodyweight": [
		{"id": "pushups", "name": "Push-ups", "category": "bodyweight", "muscle_groups": ["chest", "triceps"]},
		{"id": "squats", "name": "Squats", "category": "bodyweight", "muscle_groups": ["legs", "glutes"]},
		{"id": "planks", "name": "Planks", "category": "bodyweight", "muscle_groups": ["core"], "unit": "seconds"}
	],
	"dumbbell": [
		{"id": "bicep_curls", "name": "Bicep Curls", "category": "dumbbell", "muscle_groups": ["biceps"]},
		{"id": "shoulder_press", "name": "Shoulder Press", "category": "dumbbell", "muscle_groups": ["shoulders"]}
	]
}`
)

// Init makes the data folder (not its parents) and the files that aren't there yet; existing ones stay as they are.
func (s *Store) Init() error {
	if err := os.Mkdir(s.dir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("data folder %s: %w", s.dir, err)
	}
	for _, file := range []struct{ path, content string }{
		{s.UsersPath(), firstUsers},
		{filepath.Join(s.dir, "exercises.json"), firstExercises},
	} {
		if err := create(file.path, file.content); err != nil {
			return fmt.Errorf("data folder %s: %w", s.dir, err)
		}
	}
	return nil
}

// create writes content, indented as Python does, unless the file is there.
func create(path, content string) error {
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return err // nil: it is there
	}
	data, err := pyjson.Indent([]byte(content))
	if err != nil {
		return err
	}
	return locked(path, func() error {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			return err // someone else wrote it meanwhile
		}
		return replace(path, data)
	})
}

// Read is the file's text, read under its lock. A file that isn't JSON is an error.
func (s *Store) Read(path string) (data []byte, err error) {
	err = locked(path, func() error {
		data, err = load(path)
		return err
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Update reads the file, lets change make the new text and replaces the file, all under one lock. fallback stands in
// for a file that doesn't exist. When the file isn't JSON, or change returns an error, nothing is written. change must
// not use the same file through the store: it would wait for its own lock.
func (s *Store) Update(path string, fallback []byte, change func([]byte) ([]byte, error)) error {
	return locked(path, func() error {
		data, err := load(path)
		if errors.Is(err, fs.ErrNotExist) {
			data, err = fallback, nil
		}
		if err != nil {
			return err
		}
		data, err = change(data)
		if err != nil {
			return err
		}
		return replace(path, data)
	})
}

func load(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if !pyjson.Valid(data) {
		return nil, fmt.Errorf("%s: not JSON", path)
	}
	return data, nil
}

// locked runs do while holding the file's lock. Every call opens the lock file anew, so the lock holds between
// goroutines as it does between processes.
func locked(path string, do func() error) error {
	lock, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer lock.Close() // releases the lock
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("lock %s: %w", lock.Name(), err)
	}
	return do()
}

// replace writes data to <path>.tmp and renames it over path, so the file is always a whole one.
func replace(path string, data []byte) (err error) {
	tmp := path + ".tmp"
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(tmp)
		}
	}()
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
