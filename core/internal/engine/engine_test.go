package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/zodiacc7/slipnet-desktop/core/internal/profile"
)

// fakeEngine is a configurable engine used by the registry tests.
type fakeEngine struct {
	id   string
	caps Capabilities
	// needKey makes Validate fail when the public key is empty.
	needKey bool
	started int
	mu      sync.Mutex
}

func validCaps() Capabilities {
	return Capabilities{
		Transports:         []string{"dns-udp"},
		ResolverStrategies: []string{profile.StrategyOrdered},
		AuthMethods:        []string{AuthSharedKey},
		Platforms:          []string{"windows/amd64"},
	}
}

func newFake(id string) *fakeEngine { return &fakeEngine{id: id, caps: validCaps()} }

func (f *fakeEngine) ID() string                 { return f.id }
func (f *fakeEngine) Version() string            { return "0.0.0-test" }
func (f *fakeEngine) Capabilities() Capabilities { return f.caps.Clone() }
func (f *fakeEngine) Validate(p profile.Profile) []profile.Issue {
	if f.needKey && p.Endpoint.PublicKey == "" {
		return []profile.Issue{{Field: "endpoint.publicKey", Message: "publicKey is required"}}
	}
	return nil
}
func (f *fakeEngine) Start(ctx context.Context, p profile.Profile) (Session, error) {
	f.mu.Lock()
	f.started++
	f.mu.Unlock()
	return NewLifecycle(ctx, nil), nil
}

// nilPtrEngine is a typed nil pointer stored in the Engine interface.
type nilPtrEngine struct{ *fakeEngine }

func validProfileFor(engineID string) profile.Profile {
	return profile.Profile{
		ID: "p", Name: "n", EngineID: engineID, SchemaVersion: profile.CurrentSchemaVersion,
		Endpoint:  profile.Endpoint{Domain: "t.example.com"},
		Resolvers: profile.Resolvers{Mode: profile.ResolverModeManual, Entries: []string{"1.1.1.1"}},
		Proxy:     profile.ProxyLocal{SOCKSPort: 1080, BindMode: profile.BindLoopback},
		Transport: profile.Transport{Type: "dns-udp"},
		Engine:    profile.EngineConfig{SchemaVersion: 1},
	}
}

func TestRegisterRejectsNilAndTypedNil(t *testing.T) {
	r := NewRegistry()
	if err := r.Register(nil); err == nil {
		t.Fatal("nil engine must be rejected")
	}
	var typedNil *fakeEngine
	if err := r.Register(typedNil); err == nil {
		t.Fatal("typed nil pointer must be rejected without panicking")
	}
	// nilPtrEngine embeds a nil *fakeEngine; ID() would panic, so it must be refused.
	if err := r.Register(nilPtrEngine{}); err == nil {
		t.Fatal("engine with nil embedded pointer must not be accepted")
	}
}

func TestRegisterRejectsInvalidIDAndCapabilities(t *testing.T) {
	r := NewRegistry()
	if err := r.Register(newFake("")); err == nil {
		t.Fatal("empty ID must be rejected")
	}
	if err := r.Register(newFake("has space")); err == nil {
		t.Fatal("ID with space must be rejected")
	}
	bad := newFake("bad-caps")
	bad.caps.Transports = nil
	if err := r.Register(bad); err == nil {
		t.Fatal("engine without transports must be rejected")
	}
	badAuth := newFake("bad-auth")
	badAuth.caps.AuthMethods = []string{"plaintext-password"}
	if err := r.Register(badAuth); err == nil {
		t.Fatal("unknown auth method must be rejected")
	}
	badPlat := newFake("bad-plat")
	badPlat.caps.Platforms = []string{"windows"}
	if err := r.Register(badPlat); err == nil {
		t.Fatal("malformed platform must be rejected")
	}
}

func TestRegisterDuplicate(t *testing.T) {
	r := NewRegistry()
	if err := r.Register(newFake("a")); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(newFake("a")); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("expected ErrDuplicate, got %v", err)
	}
}

func TestRegisterConcurrentOnlyOneWins(t *testing.T) {
	r := NewRegistry()
	const n = 50
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- r.Register(newFake("same"))
		}()
	}
	wg.Wait()
	close(errs)
	ok, dup := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrDuplicate):
			dup++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 1 || dup != n-1 {
		t.Fatalf("expected 1 success and %d duplicates, got %d and %d", n-1, ok, dup)
	}
}

func TestRegisterManyEnginesConcurrently(t *testing.T) {
	r := NewRegistry()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := r.Register(newFake(fmt.Sprintf("engine-%02d", i))); err != nil {
				t.Errorf("register %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()
	if got := len(r.List()); got != 20 {
		t.Fatalf("expected 20 engines, got %d", got)
	}
}

func TestListSorted(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(newFake("b"))
	_ = r.Register(newFake("a"))
	list := r.List()
	if len(list) != 2 || list[0].ID() != "a" || list[1].ID() != "b" {
		t.Fatalf("unexpected order")
	}
}

func TestCapabilitiesAreSnapshotAndCopied(t *testing.T) {
	r := NewRegistry()
	f := newFake("snap")
	if err := r.Register(f); err != nil {
		t.Fatal(err)
	}
	// Changing the engine after registration must not change the registry.
	f.caps.Transports[0] = "changed"
	f.caps.Transports = append(f.caps.Transports, "extra")

	got, err := r.Capabilities("snap")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Transports) != 1 || got.Transports[0] != "dns-udp" {
		t.Fatalf("registry capabilities changed after registration: %v", got.Transports)
	}
	// Changing the returned copy must not change the registry either.
	got.Transports[0] = "mutated"
	again, _ := r.Capabilities("snap")
	if again.Transports[0] != "dns-udp" {
		t.Fatal("returned capabilities share memory with the registry")
	}
	if _, err := r.Capabilities("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestValidateProfileUnknownEngine(t *testing.T) {
	r := NewRegistry()
	issues := r.ValidateProfile(validProfileFor("missing"))
	if len(issues) != 1 || issues[0].Field != "engineId" {
		t.Fatalf("expected unknown engine issue, got %+v", issues)
	}
}

func TestValidateProfileChecksTransportSupport(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(newFake("e"))
	p := validProfileFor("e")
	p.Transport.Type = "quic"
	issues := r.ValidateProfile(p)
	if len(issues) != 1 || issues[0].Field != "transport.type" {
		t.Fatalf("expected unsupported transport issue, got %+v", issues)
	}
}

func TestValidateProfileRunsEngineRulesOnlyAfterCommonRules(t *testing.T) {
	r := NewRegistry()
	f := newFake("e")
	f.needKey = true
	_ = r.Register(f)

	p := validProfileFor("e")
	p.Endpoint.Domain = "bad domain"
	issues := r.ValidateProfile(p)
	for _, i := range issues {
		if i.Field == "endpoint.publicKey" {
			t.Fatal("engine rules should not run on a profile with common errors")
		}
	}

	p = validProfileFor("e")
	issues = r.ValidateProfile(p)
	if len(issues) != 1 || issues[0].Field != "endpoint.publicKey" {
		t.Fatalf("expected engine key issue, got %+v", issues)
	}
}

func TestStartValidatesBeforeStarting(t *testing.T) {
	r := NewRegistry()
	f := newFake("e")
	f.needKey = true
	_ = r.Register(f)

	_, err := r.Start(context.Background(), validProfileFor("e"))
	var ve *ValidationError
	if !errors.As(err, &ve) || len(ve.Issues) == 0 {
		t.Fatalf("expected ValidationError, got %v", err)
	}
	if f.started != 0 {
		t.Fatal("engine must not start an invalid profile")
	}

	p := validProfileFor("e")
	p.Endpoint.PublicKey = "00ff"
	s, err := r.Start(context.Background(), p)
	if err != nil {
		t.Fatalf("valid profile should start: %v", err)
	}
	_ = s.Close(context.Background())
	if f.started != 1 {
		t.Fatalf("expected one start, got %d", f.started)
	}
}
