package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func validProfile() Profile {
	return Profile{
		ID:            "p1",
		Name:          "test",
		EngineID:      "dnstt",
		SchemaVersion: CurrentSchemaVersion,
		Endpoint:      Endpoint{Domain: "t.example.com", PublicKey: "00ff"},
		Resolvers:     Resolvers{Mode: ResolverModeManual, Entries: []string{"1.1.1.1"}, Strategy: StrategyOrdered},
		Proxy:         ProxyLocal{SOCKSPort: 1080, HTTPPort: 8080, BindMode: BindLoopback},
		Transport:     Transport{Type: "dns-udp", Options: json.RawMessage(`{"qps":10}`)},
		Engine:        EngineConfig{SchemaVersion: 1, Options: json.RawMessage(`{"mtu":1200}`)},
	}
}

func fieldsOf(issues []Issue) map[string]bool {
	m := make(map[string]bool, len(issues))
	for _, i := range issues {
		m[i.Field] = true
	}
	return m
}

func TestValidProfile(t *testing.T) {
	if issues := Validate(validProfile()); len(issues) != 0 {
		t.Fatalf("expected no issues, got %+v", issues)
	}
}

func TestInvalidProfileFields(t *testing.T) {
	cases := []struct {
		name  string
		mut   func(*Profile)
		field string
	}{
		{"bad domain", func(p *Profile) { p.Endpoint.Domain = "not a domain" }, "endpoint.domain"},
		{"bad serverName", func(p *Profile) { p.Endpoint.ServerName = "bad_name" }, "endpoint.serverName"},
		{"bad publicKey hex", func(p *Profile) { p.Endpoint.PublicKey = "zz" }, "endpoint.publicKey"},
		{"odd publicKey", func(p *Profile) { p.Endpoint.PublicKey = "abc" }, "endpoint.publicKey"},
		{"resolver mode invalid", func(p *Profile) { p.Resolvers.Mode = "magic" }, "resolvers.mode"},
		{"strategy invalid", func(p *Profile) { p.Resolvers.Strategy = "fastest" }, "resolvers.strategy"},
		{"manual without resolvers", func(p *Profile) { p.Resolvers.Entries = nil }, "resolvers.entries"},
		{"auto without resolvers is ok", func(p *Profile) { p.Resolvers.Mode = ResolverModeAuto; p.Resolvers.Entries = nil }, ""},
		{"resolver is hostname", func(p *Profile) { p.Resolvers.Entries = []string{"dns.example.com"} }, "resolvers.entries[0]"},
		{"duplicate resolver", func(p *Profile) { p.Resolvers.Entries = []string{"1.1.1.1", "1.1.1.1"} }, "resolvers.entries[1]"},
		{"too many resolvers", func(p *Profile) {
			var e []string
			for i := 0; i <= MaxResolvers; i++ {
				e = append(e, fmt.Sprintf("10.0.%d.%d", i/250, i%250+1))
			}
			p.Resolvers.Entries = e
		}, "resolvers.entries"},
		{"http equals socks", func(p *Profile) { p.Proxy.HTTPPort = p.Proxy.SOCKSPort }, "proxy.httpPort"},
		{"bind mode invalid", func(p *Profile) { p.Proxy.BindMode = "tun" }, "proxy.bindMode"},
		{"lan without authRef", func(p *Profile) { p.Proxy.BindMode = BindLAN }, "proxy.authRef"},
		{"lan with authRef ok", func(p *Profile) { p.Proxy.BindMode = BindLAN; p.Proxy.AuthRef = "lan-cred" }, ""},
		{"transport type invalid", func(p *Profile) { p.Transport.Type = "DNS UDP" }, "transport.type"},
		{"transport options not object", func(p *Profile) { p.Transport.Options = json.RawMessage(`[1]`) }, "transport.options"},
		{"secret in transport options", func(p *Profile) { p.Transport.Options = json.RawMessage(`{"password":"x"}`) }, "transport.options.password"},
		{"nested secret in engine options", func(p *Profile) {
			p.Engine.Options = json.RawMessage(`{"auth":{"privateKey":"x"}}`)
		}, "engineConfig.options.auth.privateKey"},
		{"engine schema zero", func(p *Profile) { p.Engine.SchemaVersion = 0 }, "engineConfig.schemaVersion"},
		{"profile schema unsupported", func(p *Profile) { p.SchemaVersion = 7 }, "schemaVersion"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := validProfile()
			tc.mut(&p)
			fields := fieldsOf(Validate(p))
			if tc.field == "" {
				if len(fields) != 0 {
					t.Fatalf("expected valid, got %v", fields)
				}
				return
			}
			if !fields[tc.field] {
				t.Fatalf("expected issue on %q, got %v", tc.field, fields)
			}
		})
	}
}

func TestIssueMessagesDoNotEchoValues(t *testing.T) {
	p := validProfile()
	p.Endpoint.PublicKey = "supersecretvalue!"
	p.Proxy.AuthRef = "bad ref with spaces"
	for _, i := range Validate(p) {
		if strings.Contains(i.Message, "supersecretvalue") || strings.Contains(i.Message, "bad ref") {
			t.Fatalf("issue echoes a value: %+v", i)
		}
	}
}

func TestDecodeRoundTrip(t *testing.T) {
	raw, err := json.Marshal(validProfile())
	if err != nil {
		t.Fatal(err)
	}
	p, err := Decode(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if issues := Validate(p); len(issues) != 0 {
		t.Fatalf("round-tripped profile invalid: %+v", issues)
	}
}

func TestDecodeRejectsUnknownFields(t *testing.T) {
	raw := []byte(`{"schemaVersion":1,"id":"p","name":"n","engineId":"e","typo":true}`)
	if _, err := Decode(raw); err == nil {
		t.Fatal("unknown field must be rejected")
	}
}

func TestDecodeSchemaVersions(t *testing.T) {
	if _, err := Decode([]byte(`{"id":"p"}`)); err == nil {
		t.Fatal("missing schemaVersion must fail")
	}
	if _, err := Decode([]byte(`{"schemaVersion":0}`)); err == nil {
		t.Fatal("schemaVersion 0 must fail")
	}
	_, err := Decode([]byte(`{"schemaVersion":99}`))
	if !errors.Is(err, ErrUnsupportedSchema) {
		t.Fatalf("newer schema must return ErrUnsupportedSchema, got %v", err)
	}
	// Older versions need a migration; none exist below v1.
	if _, err := Decode([]byte(`{"schemaVersion":-1}`)); err == nil {
		t.Fatal("negative schemaVersion must fail")
	}
}

func TestDecodeErrorsDoNotEchoInput(t *testing.T) {
	_, err := Decode([]byte(`{"schemaVersion":1,"password":"hunter2"`))
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("decode error must not echo input: %v", err)
	}
}

func TestValidStrategyAndID(t *testing.T) {
	if !ValidStrategy("") || !ValidStrategy(StrategyRandom) || ValidStrategy("x") {
		t.Fatal("ValidStrategy wrong")
	}
	if !ValidID("dnstt-1.a") || ValidID("") || ValidID("-bad") || ValidID("a b") {
		t.Fatal("ValidID wrong")
	}
}
