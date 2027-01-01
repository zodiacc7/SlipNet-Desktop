// Package engine defines the tunnel engine contract and a registry of engines.
// Engines are registered explicitly in code; there is no dynamic discovery.
package engine

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/zodiacc7/slipnet-desktop/core/internal/profile"
)

// Authentication methods an engine may use with its tunnel server.
const (
	AuthNone      = "none"
	AuthSharedKey = "shared-key"
	AuthPublicKey = "public-key"
)

var (
	platformPattern = regexp.MustCompile(`^[a-z0-9]+/[a-z0-9]+$`)
	validAuth       = map[string]bool{AuthNone: true, AuthSharedKey: true, AuthPublicKey: true}
)

// Capabilities describes what an engine supports. Each field has one meaning:
//
//   - Transports: transport types (profile.transport.type) the engine can run.
//   - ResolverStrategies: resolver strategies the engine implements.
//   - AuthMethods: tunnel authentication methods the engine implements.
//   - Multiplexing: the engine carries several proxied streams over one session.
//   - TLS: the engine wraps its transport in TLS.
//   - Platforms: "os/arch" pairs where the engine is built and tested.
//
// Capabilities are read once at registration and stored; later changes
// to the engine's returned value have no effect on the registry.
type Capabilities struct {
	Transports         []string `json:"transports"`
	ResolverStrategies []string `json:"resolverStrategies"`
	AuthMethods        []string `json:"authMethods"`
	Multiplexing       bool     `json:"multiplexing"`
	TLS                bool     `json:"tls"`
	Platforms          []string `json:"platforms"`
}

// Clone returns a deep copy, so callers cannot change registry state through it.
func (c Capabilities) Clone() Capabilities {
	c.Transports = cloneStrings(c.Transports)
	c.ResolverStrategies = cloneStrings(c.ResolverStrategies)
	c.AuthMethods = cloneStrings(c.AuthMethods)
	c.Platforms = cloneStrings(c.Platforms)
	return c
}

// SupportsTransport reports whether the engine can run the transport type.
func (c Capabilities) SupportsTransport(t string) bool {
	return containsString(c.Transports, t)
}

// Validate checks that the capability values are well formed.
func (c Capabilities) Validate() error {
	if len(c.Transports) == 0 {
		return errors.New("at least one transport is required")
	}
	for _, t := range c.Transports {
		if !profile.ValidTransportType(t) {
			return fmt.Errorf("invalid transport %q", t)
		}
	}
	if hasDuplicates(c.Transports) {
		return errors.New("duplicate transport")
	}
	for _, s := range c.ResolverStrategies {
		if s == "" || !profile.ValidStrategy(s) {
			return fmt.Errorf("unknown resolver strategy %q", s)
		}
	}
	if len(c.AuthMethods) == 0 {
		return errors.New("at least one auth method is required (use \"none\" if unauthenticated)")
	}
	for _, a := range c.AuthMethods {
		if !validAuth[a] {
			return fmt.Errorf("unknown auth method %q", a)
		}
	}
	if len(c.Platforms) == 0 {
		return errors.New("at least one platform is required")
	}
	for _, p := range c.Platforms {
		if !platformPattern.MatchString(p) {
			return fmt.Errorf("invalid platform %q", p)
		}
	}
	return nil
}

// Session is a running engine instance.
//
// Ready is closed only after the engine has verified the tunnel end to end.
// Starting a process or opening a listener is not enough. Waiters should also
// select on Done, because Ready never closes if the session fails first.
type Session interface {
	// State returns the current lifecycle state.
	State() State
	// Ready is closed once the tunnel is verified end-to-end.
	Ready() <-chan struct{}
	// Done is closed when the session has fully stopped or failed.
	Done() <-chan struct{}
	// Err returns the reason the session failed, or nil for a clean stop.
	Err() error
	// Stats returns timing and traffic counters.
	Stats() Stats
	// Close stops the session. It is safe to call more than once.
	Close(ctx context.Context) error
}

// Engine is a tunnel engine adapter.
type Engine interface {
	// ID returns a stable identifier matching idPattern. It is read once, at registration.
	ID() string
	// Version returns the engine build version, for diagnostics.
	Version() string
	// Capabilities describes what the engine supports.
	Capabilities() Capabilities
	// Validate checks engine-specific rules. The registry calls it only after
	// the common profile rules pass.
	Validate(p profile.Profile) []profile.Issue
	// Start launches the engine. Implementations should build their session
	// with NewLifecycle so the state rules are shared.
	Start(ctx context.Context, p profile.Profile) (Session, error)
}

// ErrDuplicate is returned when an engine ID is registered twice.
var ErrDuplicate = errors.New("engine already registered")

// ErrNotFound is returned when an engine ID is not registered.
var ErrNotFound = errors.New("engine not registered")

// ValidationError is returned by Registry.Start when the profile is invalid.
type ValidationError struct {
	Issues []profile.Issue
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("profile is invalid: %d issue(s)", len(e.Issues))
}

type entry struct {
	id   string
	eng  Engine
	caps Capabilities // snapshot taken at registration
}

// Registry holds the known engines. It is safe for concurrent use.
type Registry struct {
	mu      sync.RWMutex
	engines map[string]entry
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{engines: make(map[string]entry)}
}

// Register adds an engine. It rejects nil (including typed nil pointers),
// invalid IDs, invalid capabilities and duplicate IDs. Registration is
// atomic: the lock is held across the duplicate check and the insert.
func (r *Registry) Register(e Engine) error {
	if isNil(e) {
		return errors.New("engine is nil")
	}
	id, caps, err := readMeta(e)
	if err != nil {
		return err
	}
	if !profile.ValidID(id) {
		return fmt.Errorf("invalid engine ID %q", id)
	}
	if err := caps.Validate(); err != nil {
		return fmt.Errorf("engine %s: invalid capabilities: %w", id, err)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.engines[id]; ok {
		return fmt.Errorf("%w: %s", ErrDuplicate, id)
	}
	r.engines[id] = entry{id: id, eng: e, caps: caps.Clone()}
	return nil
}

// Get returns the engine registered under id.
func (r *Registry) Get(id string) (Engine, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	en, ok := r.engines[id]
	return en.eng, ok
}

// Capabilities returns a copy of the capabilities stored at registration.
func (r *Registry) Capabilities(id string) (Capabilities, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	en, ok := r.engines[id]
	if !ok {
		return Capabilities{}, ErrNotFound
	}
	return en.caps.Clone(), nil
}

// List returns all registered engines sorted by ID.
func (r *Registry) List() []Engine {
	r.mu.RLock()
	defer r.mu.RUnlock()
	ids := make([]string, 0, len(r.engines))
	for id := range r.engines {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]Engine, 0, len(ids))
	for _, id := range ids {
		out = append(out, r.engines[id].eng)
	}
	return out
}

// ValidateProfile runs the common profile rules, then checks that the engine
// supports the transport, then runs the engine's own rules. It returns nil
// when the profile is valid for the engine.
func (r *Registry) ValidateProfile(p profile.Profile) []profile.Issue {
	issues := profile.Validate(p)

	r.mu.RLock()
	en, ok := r.engines[p.EngineID]
	r.mu.RUnlock()
	if !ok {
		return append(issues, profile.Issue{Field: "engineId", Message: "unknown engine"})
	}
	if len(issues) > 0 {
		return issues
	}
	if !en.caps.SupportsTransport(p.Transport.Type) {
		return []profile.Issue{{Field: "transport.type", Message: "transport is not supported by this engine"}}
	}
	return en.eng.Validate(p)
}

// Start validates the profile and, if it is valid, starts the engine.
func (r *Registry) Start(ctx context.Context, p profile.Profile) (Session, error) {
	if issues := r.ValidateProfile(p); len(issues) > 0 {
		return nil, &ValidationError{Issues: issues}
	}
	en, ok := r.Get(p.EngineID)
	if !ok {
		return nil, ErrNotFound
	}
	return en.Start(ctx, p)
}

// readMeta calls ID and Capabilities. A panic (for example from a struct that
// embeds a nil pointer) becomes an error instead of crashing the process.
func readMeta(e Engine) (id string, caps Capabilities, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errors.New("engine failed to report its identity")
		}
	}()
	return e.ID(), e.Capabilities(), nil
}

func isNil(e Engine) bool {
	if e == nil {
		return true
	}
	v := reflect.ValueOf(e)
	switch v.Kind() {
	case reflect.Ptr, reflect.Map, reflect.Slice, reflect.Func, reflect.Interface, reflect.Chan:
		return v.IsNil()
	}
	return false
}

func cloneStrings(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func hasDuplicates(list []string) bool {
	seen := make(map[string]bool, len(list))
	for _, x := range list {
		k := strings.ToLower(x)
		if seen[k] {
			return true
		}
		seen[k] = true
	}
	return false
}
