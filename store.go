package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/sreenivas-sadhu-prabhakara/bir-receipt-sc-pwd-discount-engine/internal/billing"
)

// Store keeps the invoice book in memory and on disk in one plain JSON file.
//
// There is no database and no server. The file sits wherever the owner points
// -data at, so it can live in a folder that is already being backed up or on a
// pen drive that goes home at night. Writes go to a temporary file in the same
// directory and are then renamed over the old one, so a crash, a full disk or a
// closed laptop leaves the previous good file intact rather than half of a new
// one.
type Store struct {
	mu   sync.RWMutex
	path string
	book *billing.Book
}

// OpenStore loads the data file, or starts an empty book if there is not
// one yet. It does not create the file until something is saved, so running
// the tool to look at it leaves nothing behind.
func OpenStore(path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	s := &Store{path: absolute, book: billing.New()}

	raw, err := os.ReadFile(absolute)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read the data file %s: %w", absolute, err)
	}
	if len(raw) == 0 {
		return s, nil
	}
	loaded := billing.New()
	if err := json.Unmarshal(raw, loaded); err != nil {
		return nil, fmt.Errorf("the data file %s is not valid JSON: %w", absolute, err)
	}
	loaded.Normalise()
	s.book = loaded
	return s, nil
}

// Path is where the data file lives, printed at startup and shown in the
// interface so the owner always knows which file they are editing.
func (s *Store) Path() string { return s.path }

// Read runs fn against the book under a read lock. fn must not keep the
// pointer or change anything behind it.
func (s *Store) Read(fn func(r *billing.Book)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.book)
}

// Write runs fn against a copy of the book under a write lock, saves the copy
// and only then makes it current. If fn fails or the file cannot be written,
// the book in memory is exactly what it was: an invoice number is never
// handed out that is not also on disk.
//
// shortcut: the copy is a JSON round trip of the whole book, fine for years
// of a small restaurant's invoices; split the file by year if it grows huge.
func (s *Store) Write(fn func(r *billing.Book) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := json.Marshal(s.book)
	if err != nil {
		return fmt.Errorf("could not copy the book: %w", err)
	}
	next := billing.New()
	if err := json.Unmarshal(raw, next); err != nil {
		return fmt.Errorf("could not copy the book: %w", err)
	}
	if err := fn(next); err != nil {
		return err
	}
	if err := save(s.path, next); err != nil {
		return err
	}
	s.book = next
	return nil
}

// save writes the data file atomically: a temporary file in the same
// directory, flushed to disk, then renamed over the target.
func save(path string, book *billing.Book) error {
	raw, err := json.MarshalIndent(book, "", "  ")
	if err != nil {
		return fmt.Errorf("could not encode the book: %w", err)
	}
	raw = append(raw, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("could not write beside %s: %w", path, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // harmless once the rename has happened

	// The book holds a business's sales and its customers' senior citizen
	// and PWD ID numbers. It is readable by its owner and nobody else.
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("could not set permissions on %s: %w", tmpName, err)
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return fmt.Errorf("could not write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("could not flush %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("could not close %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("could not replace %s: %w", path, err)
	}
	return nil
}
