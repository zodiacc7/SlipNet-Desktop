# SlipNet-Desktop

Windows 10/11 x64 desktop client. **Proxy-only**: it exposes local SOCKS5 and HTTP CONNECT listeners. It never creates a TUN/VPN adapter, never installs drivers or services, and never changes system routes or DNS.

Status: **pre-alpha core.** No tunnel engine is integrated yet. The current code is the engine-independent foundation in `core/`.

## Layout

```
core/                       Go module (standard library only)
  internal/profile/         Profile model, validation, schema decode and migration
  internal/secrets/         Secret store (in-memory only for now)
  internal/engine/          Engine contract, capabilities, lifecycle, registry
  internal/proxy/           SOCKS5 (CONNECT) and HTTP CONNECT gateway
```

## Profile model

A profile has three sections:

- **Common:** `id`, `name`, `engineId`, `endpoint`, `resolvers`, `proxy`.
- **Transport:** `transport.type` and its options (must be a JSON object).
- **Engine:** `engineConfig.schemaVersion` and engine-owned options (must be a JSON object).

Rules that are enforced:

- Profiles never contain secrets. Option keys that look like secrets (`password`, `secret`, `token`, `privateKey`, `apiKey`, ...) are rejected. Credentials are referenced by name through `proxy.authRef` and resolved by the secret store.
- `bindMode: "lan"` requires `proxy.authRef`.
- Resolver `mode` is `manual` (at least one resolver required) or `auto`. Strategy is `ordered`, `round-robin`, `random`, or empty for the engine default. Resolvers must be unique IP addresses, at most 64.
- `publicKey` is validated only as even-length hex. Its exact length is engine-specific.
- `profile.Decode` rejects unknown fields and versions newer than this build. It has a migration table for older versions. Version 1 is the first schema, so the table is still empty and the migration path has no test yet.
- Validation messages never echo the values they refer to.

## Engine contract

- `Capabilities` has one meaning per field: `Transports`, `ResolverStrategies`, `AuthMethods`, `Multiplexing`, `TLS`, `Platforms`. It is validated at registration and copied into the registry, so later changes to the engine have no effect.
- `Registry` rejects nil and typed-nil engines, invalid or duplicate IDs, and invalid capabilities. It is safe for concurrent use.
- `Registry.ValidateProfile` runs the common rules first. Engine-specific rules run only after those pass, and the transport must be one the engine supports.
- `Lifecycle` is the shared session state machine: `starting → ready → stopping → stopped`, or `failed`. `Ready` closes only through `MarkReady`. `Close` is idempotent and bounded by a deadline (at most `DefaultStopTimeout`). Cancelling the start context stops the session. Counters are atomic.

## Proxy gateway

- `proxy.NewServer` requires a dialer and validates credentials and limits.
- `NewServer` copies the credentials, so the caller cannot change them afterwards.
- `Server.Listen` is the only way to open a listener. Without credentials it accepts only a literal loopback IP. Hostnames (including `localhost`), `0.0.0.0`, `::`, an empty host, and LAN IPs need credentials.
- `Listener.Warnings()` returns `LANCleartextWarning` for LAN listeners. The UI must show it.
- Each connection has a handshake deadline (default 10 s) and a dial deadline (default 15 s). The number of concurrent connections is capped (default 256); extra connections are refused (HTTP gets 503).
- A panic inside one connection closes only that connection.
- SOCKS5: username/password (RFC 1929) and no-auth methods. Only `CONNECT` is supported. `BIND` and `UDP ASSOCIATE` return reply `0x07`. A nonzero RSV, port 0, and malformed or unknown address types are rejected with the matching reply code.
- HTTP CONNECT: only `CONNECT`. Requests with a body are refused. Basic `Proxy-Authorization` is required when credentials are configured (407 with `Proxy-Authenticate` otherwise).
- Bytes the client sent before the handshake finished are forwarded. Each direction uses TCP half-close when supported. If the connection wrapper does not support half-close, the relay sets a bounded read deadline; if that deadline cannot be set, it closes the connection to prevent a stuck relay.

## Known limits

- **LAN credentials are not encrypted.** SOCKS5 username/password and HTTP Basic credentials travel in clear text on the LAN. Requiring them stops unauthenticated clients only. Use LAN mode only on networks you trust. Encrypted LAN access is a separate owner decision.
- **Secrets are in memory only.** There is no persistent encrypted store yet. A DPAPI-backed store is planned.
- **No engine is integrated.** DNSTT, VayDNS, and others are not wired up, and no end-to-end tunnel has been tested.
- **No UDP proxying** and no transport chaining yet.
- **No logging** exists in the core yet. When it is added, it must never record credentials, full URIs, or request targets.

## Testing

```
cd core
go vet ./...
go test -race ./...
```

Requires Go 1.21 or newer. Go was not available in the development sandbox. The toolchain used for verification was Go 1.27.5 from a third-party PyPI wheel, not from go.dev.

## Licensing

The reference projects (Unbar, Soar, Rawline, WhiteDNS, DNSTT client) were reviewed for behaviour and architecture only. WhiteDNS is proprietary; none of its code, UI, or assets are used here. Before any code is reused from another project, check its license.
