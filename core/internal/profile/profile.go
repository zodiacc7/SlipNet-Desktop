// Package profile defines the internal, engine-independent profile model.
//
// A profile is split into three sections:
//   - Common: identity, endpoint, resolvers and local proxy settings.
//   - Transport: which transport the engine should use, plus its options.
//   - Engine: options owned by one engine, versioned independently.
//
// Profiles never contain secrets. Credentials are referenced by name
// (for example ProxyLocal.AuthRef) and resolved through the secrets package.
package profile

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// CurrentSchemaVersion is the profile schema version written by this build.
const CurrentSchemaVersion = 1

// Allowed values for ProxyLocal.BindMode.
const (
	BindLoopback = "loopback"
	BindLAN      = "lan"
)

// Allowed values for Resolvers.Mode.
const (
	ResolverModeManual = "manual" // resolvers are listed explicitly in Entries
	ResolverModeAuto   = "auto"   // resolvers may be discovered; Entries is optional
)

// Allowed values for Resolvers.Strategy. An empty string means the engine default.
const (
	StrategyOrdered    = "ordered"
	StrategyRoundRobin = "round-robin"
	StrategyRandom     = "random"
)

// MaxResolvers bounds the number of resolver entries in one profile.
const MaxResolvers = 64

var (
	idPattern        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	transportPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	secretKeyPattern = regexp.MustCompile(`(?i)(password|passwd|secret|token|private[_-]?key|api[_-]?key)`)
)

// Profile is the versioned configuration of one tunnel session.
type Profile struct {
	// Common section.
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	EngineID      string     `json:"engineId"`
	SchemaVersion int        `json:"schemaVersion"`
	Endpoint      Endpoint   `json:"endpoint"`
	Resolvers     Resolvers  `json:"resolvers"`
	Proxy         ProxyLocal `json:"proxy"`

	// Transport section.
	Transport Transport `json:"transport"`

	// Engine section.
	Engine EngineConfig `json:"engineConfig"`
}

// Endpoint identifies the remote tunnel server. PublicKey is public material.
type Endpoint struct {
	Domain     string `json:"domain"`
	PublicKey  string `json:"publicKey,omitempty"`
	ServerName string `json:"serverName,omitempty"`
}

// Resolvers lists the DNS resolvers the engine may use.
type Resolvers struct {
	Mode     string   `json:"mode"`
	Entries  []string `json:"entries"`
	Strategy string   `json:"strategy,omitempty"`
}

// ProxyLocal describes the local SOCKS5 and HTTP CONNECT listeners.
// HTTPPort 0 means the HTTP CONNECT listener is disabled.
// AuthRef names a credential in the secret store; empty means no authentication.
type ProxyLocal struct {
	SOCKSPort int    `json:"socksPort"`
	HTTPPort  int    `json:"httpPort"`
	BindMode  string `json:"bindMode"`
	AuthRef   string `json:"authRef,omitempty"`
}

// Transport selects the transport type and carries its parameters.
type Transport struct {
	Type    string          `json:"type"`
	Options json.RawMessage `json:"options,omitempty"`
}

// EngineConfig carries engine-specific options with their own schema version.
type EngineConfig struct {
	SchemaVersion int             `json:"schemaVersion"`
	Options       json.RawMessage `json:"options,omitempty"`
}

// Issue is a single validation problem. Messages never include field values,
// so they are safe to show in the UI and to log.
type Issue struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// ValidStrategy reports whether s is an allowed resolver strategy (or empty).
func ValidStrategy(s string) bool {
	switch s {
	case "", StrategyOrdered, StrategyRoundRobin, StrategyRandom:
		return true
	}
	return false
}

// ValidTransportType reports whether s has the form of a transport identifier.
func ValidTransportType(s string) bool {
	return transportPattern.MatchString(s)
}

// ValidID reports whether s is a usable profile or engine identifier.
func ValidID(s string) bool {
	return idPattern.MatchString(s)
}

// Validate checks the engine-independent rules of a profile.
// Engine-specific rules are checked by the engine's own Validate.
func Validate(p Profile) []Issue {
	var issues []Issue
	add := func(field, msg string) { issues = append(issues, Issue{Field: field, Message: msg}) }

	validateCommon(p, add)
	validateTransport(p.Transport, add)
	validateEngineConfig(p.Engine, add)
	return issues
}

func validateCommon(p Profile, add func(string, string)) {
	if !ValidID(p.ID) {
		add("id", "id must be 1-64 characters: letters, digits, '.', '_' or '-'")
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(p.Name)); n == 0 || n > 128 {
		add("name", "name must be 1-128 characters")
	}
	if !ValidID(p.EngineID) {
		add("engineId", "engineId must be a valid identifier")
	}
	if p.SchemaVersion != CurrentSchemaVersion {
		add("schemaVersion", "schemaVersion is not supported by this build")
	}

	// Endpoint.
	if !validDomain(p.Endpoint.Domain) {
		add("endpoint.domain", "endpoint.domain must be a valid DNS name")
	}
	if p.Endpoint.ServerName != "" && !validDomain(p.Endpoint.ServerName) {
		add("endpoint.serverName", "endpoint.serverName must be a valid DNS name")
	}
	if p.Endpoint.PublicKey != "" && !validHexKey(p.Endpoint.PublicKey) {
		add("endpoint.publicKey", "endpoint.publicKey must be an even-length hex string of at most 256 characters")
	}

	// Resolvers.
	validateResolvers(p.Resolvers, add)

	// Local proxy.
	if p.Proxy.SOCKSPort < 1 || p.Proxy.SOCKSPort > 65535 {
		add("proxy.socksPort", "socksPort must be between 1 and 65535")
	}
	if p.Proxy.HTTPPort != 0 && (p.Proxy.HTTPPort < 1 || p.Proxy.HTTPPort > 65535) {
		add("proxy.httpPort", "httpPort must be 0 (disabled) or between 1 and 65535")
	}
	if p.Proxy.HTTPPort != 0 && p.Proxy.HTTPPort == p.Proxy.SOCKSPort {
		add("proxy.httpPort", "httpPort must differ from socksPort")
	}
	switch p.Proxy.BindMode {
	case BindLoopback:
	case BindLAN:
		// LAN listeners must always have credentials; see proxy.ValidateBind.
		if p.Proxy.AuthRef == "" {
			add("proxy.authRef", "authRef is required when bindMode is \"lan\"")
		}
	default:
		add("proxy.bindMode", "bindMode must be \"loopback\" or \"lan\"")
	}
	if p.Proxy.AuthRef != "" && !ValidID(p.Proxy.AuthRef) {
		add("proxy.authRef", "authRef must be a valid identifier")
	}
}

func validateResolvers(r Resolvers, add func(string, string)) {
	switch r.Mode {
	case ResolverModeManual, ResolverModeAuto:
	default:
		add("resolvers.mode", "mode must be \"manual\" or \"auto\"")
	}
	if !ValidStrategy(r.Strategy) {
		add("resolvers.strategy", "strategy must be \"ordered\", \"round-robin\", \"random\" or empty")
	}
	if len(r.Entries) > MaxResolvers {
		add("resolvers.entries", "too many resolver entries")
	}
	if r.Mode == ResolverModeManual && len(r.Entries) == 0 {
		add("resolvers.entries", "at least one resolver is required in manual mode")
	}
	seen := make(map[string]bool, len(r.Entries))
	for i, e := range r.Entries {
		field := "resolvers.entries[" + strconv.Itoa(i) + "]"
		if net.ParseIP(e) == nil {
			add(field, "resolver must be an IP address")
			continue
		}
		if seen[e] {
			add(field, "duplicate resolver")
		}
		seen[e] = true
	}
}

func validateTransport(t Transport, add func(string, string)) {
	if !ValidTransportType(t.Type) {
		add("transport.type", "transport.type must be a lowercase identifier")
	}
	checkOptionsObject("transport.options", t.Options, add)
}

func validateEngineConfig(e EngineConfig, add func(string, string)) {
	if e.SchemaVersion < 1 {
		add("engineConfig.schemaVersion", "engineConfig.schemaVersion must be >= 1")
	}
	checkOptionsObject("engineConfig.options", e.Options, add)
}

// checkOptionsObject requires options to be a JSON object with no secret-looking keys.
// Secrets must be referenced through the secret store, not stored in the profile.
func checkOptionsObject(field string, raw json.RawMessage, add func(string, string)) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return
	}
	if trimmed[0] != '{' || !json.Valid(trimmed) {
		add(field, "options must be a JSON object")
		return
	}
	var v any
	if err := json.Unmarshal(trimmed, &v); err != nil {
		add(field, "options must be a JSON object")
		return
	}
	paths := secretKeyPaths(v, field)
	sort.Strings(paths)
	for _, p := range paths {
		add(p, "secret-like value must be stored in the secret store, not in the profile")
	}
}

// secretKeyPaths returns the paths of keys that look like secrets.
func secretKeyPaths(v any, prefix string) []string {
	var out []string
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			p := prefix + "." + k
			if secretKeyPattern.MatchString(k) {
				out = append(out, p)
			}
			out = append(out, secretKeyPaths(val, p)...)
		}
	case []any:
		for i, val := range t {
			out = append(out, secretKeyPaths(val, prefix+"["+strconv.Itoa(i)+"]")...)
		}
	}
	return out
}

// ErrUnsupportedSchema is returned for profiles written by a newer build.
var ErrUnsupportedSchema = errors.New("profile schema version is newer than this build supports")

// migrations maps a schema version to a function that upgrades its JSON to version+1.
// Version 1 is the first released schema, so the table is empty for now.
var migrations = map[int]func([]byte) ([]byte, error){}

// Decode parses a stored profile. It migrates older schema versions, rejects
// newer ones and rejects unknown fields so that typos do not pass silently.
func Decode(data []byte) (Profile, error) {
	var head struct {
		SchemaVersion int `json:"schemaVersion"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return Profile{}, fmt.Errorf("invalid profile JSON: %w", err)
	}
	if head.SchemaVersion < 1 {
		return Profile{}, errors.New("profile schemaVersion is missing or invalid")
	}
	if head.SchemaVersion > CurrentSchemaVersion {
		return Profile{}, ErrUnsupportedSchema
	}
	for v := head.SchemaVersion; v < CurrentSchemaVersion; v++ {
		m, ok := migrations[v]
		if !ok {
			return Profile{}, fmt.Errorf("no migration from schema version %d", v)
		}
		var err error
		if data, err = m(data); err != nil {
			return Profile{}, fmt.Errorf("migration from schema version %d failed: %w", v, err)
		}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var p Profile
	if err := dec.Decode(&p); err != nil {
		return Profile{}, fmt.Errorf("invalid profile: %w", err)
	}
	return p, nil
}

func validHexKey(s string) bool {
	if len(s) == 0 || len(s) > 256 || len(s)%2 != 0 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func validDomain(d string) bool {
	if len(d) == 0 || len(d) > 253 || !strings.Contains(d, ".") {
		return false
	}
	for _, label := range strings.Split(d, ".") {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-'
			if !ok {
				return false
			}
		}
	}
	return true
}
