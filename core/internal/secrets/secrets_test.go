package secrets

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

func TestMemoryPutGetDelete(t *testing.T) {
	s := NewMemory()
	if err := s.Put("lan-cred", "hunter2"); err != nil {
		t.Fatal(err)
	}
	v, err := s.Get("lan-cred")
	if err != nil || v != "hunter2" {
		t.Fatalf("Get = %q, %v", v, err)
	}
	if err := s.Delete("lan-cred"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("lan-cred"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if err := s.Delete("never-there"); err != nil {
		t.Fatalf("deleting a missing ref should not fail: %v", err)
	}
}

func TestMemoryRejectsBadInput(t *testing.T) {
	s := NewMemory()
	if err := s.Put("", "x"); err == nil {
		t.Fatal("empty ref must be rejected")
	}
	if err := s.Put("r", ""); err == nil {
		t.Fatal("empty value must be rejected")
	}
	if err := s.Put("r", strings.Repeat("x", MaxValueLen+1)); err == nil {
		t.Fatal("oversized value must be rejected")
	}
}

func TestNotFoundDoesNotLeakRef(t *testing.T) {
	_, err := NewMemory().Get("secret-name")
	if strings.Contains(err.Error(), "secret-name") {
		t.Fatal("error must not echo the reference")
	}
}

func TestMemoryConcurrentAccess(t *testing.T) {
	s := NewMemory()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); _ = s.Put("k", "v") }()
		go func() { defer wg.Done(); _, _ = s.Get("k") }()
	}
	wg.Wait()
}
