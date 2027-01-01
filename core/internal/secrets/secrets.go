// Package secrets holds credentials outside of profiles.
// Profiles refer to secrets by name; only this package ever returns the values.
//
// The in-memory store is the only implementation for now. A Windows
// implementation protected with DPAPI is planned; it will satisfy Store too.
package secrets

import (
	"errors"
	"sync"
)

// ErrNotFound is returned for unknown references. It never includes the value.
var ErrNotFound = errors.New("secret not found")

// MaxValueLen bounds a single secret value (SOCKS5 limits credentials to 255 bytes).
const MaxValueLen = 255

// Store is the contract used by the session layer to resolve references.
type Store interface {
	Get(ref string) (string, error)
	Put(ref, value string) error
	Delete(ref string) error
}

// Memory is a concurrency-safe in-memory Store. Values are lost on exit.
type Memory struct {
	mu sync.RWMutex
	m  map[string]string
}

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory {
	return &Memory{m: make(map[string]string)}
}

// Put stores or replaces a value. Empty refs and values are rejected.
func (s *Memory) Put(ref, value string) error {
	if ref == "" {
		return errors.New("secret reference is empty")
	}
	if value == "" || len(value) > MaxValueLen {
		return errors.New("secret value must be 1-255 bytes")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[ref] = value
	return nil
}

// Get returns the value for ref.
func (s *Memory) Get(ref string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.m[ref]
	if !ok {
		return "", ErrNotFound
	}
	return v, nil
}

// Delete removes a value. Deleting a missing ref is not an error.
func (s *Memory) Delete(ref string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, ref)
	return nil
}
