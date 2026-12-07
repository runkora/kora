package integrations

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"
)

// Registry reads the operator's integrations.json into entries of the caller's
// own type T. It re-reads the file only when its modification time or size changes.
type Registry[T any] struct {
	path      string
	onFailure func(error)

	mu      sync.Mutex
	modTime time.Time
	size    int64
	entries []T
	err     error
}

// NewRegistry returns the registry at path. An empty path has no entries.
// onFailure, when set, hears each read of a changed file that fails.
func NewRegistry[T any](path string, onFailure func(error)) *Registry[T] {
	return &Registry[T]{path: path, onFailure: onFailure}
}

// Entries returns the last contents that parsed, and the error of the latest
// read while the file is missing or does not parse.
func (r *Registry[T]) Entries() ([]T, error) {
	if r == nil || r.path == "" {
		return nil, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	info, err := os.Stat(r.path)
	if err != nil {
		return r.entries, fmt.Errorf("read integration registry %q: %w", r.path, err)
	}
	if !r.modTime.IsZero() && info.ModTime().Equal(r.modTime) && info.Size() == r.size {
		return r.entries, r.err
	}
	r.modTime, r.size = info.ModTime(), info.Size()
	r.err = nil
	var entries []T
	data, err := os.ReadFile(r.path)
	if err != nil {
		r.err = fmt.Errorf("read integration registry %q: %w", r.path, err)
	}
	if r.err == nil && len(data) > 0 {
		if err := json.Unmarshal(data, &entries); err != nil {
			r.err = fmt.Errorf("parse integration registry %q: %w", r.path, err)
		}
	}
	if r.err != nil {
		if r.onFailure != nil {
			r.onFailure(r.err)
		}
		return r.entries, r.err
	}
	r.entries = entries
	return entries, nil
}
