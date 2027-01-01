# ARCHITECTURE.md: SlipNet-Desktop

This document states the fixed architecture of SlipNet-Desktop. It is the reference for every mission and every review. A change here needs an owner-approved Issue.

Status labels used below: **Implemented** (in code and tested), **Planned** (decided, not built), **Not started**.

## 1. Product scope (fixed)

| Rule | Status |
|---|---|
| Windows 10 and 11, x64 only | Planned |
| Proxy Mode only | Planned |
| Local SOCKS5 listener, and HTTP CONNECT listener when enabled | Implemented in `core/internal/proxy` (not yet wired to a running session) |
| LAN Proxy Sharing: a listener reachable from the LAN. Connected devices must set their own proxy. | Implemented as a bind rule in `core/internal/proxy` (`Server.Listen`), requires credentials |
| No TUN, VPN, Wintun, TAP, or VPN adapter | Fixed rule |
| No route hijacking, no system-wide traffic redirection | Fixed rule |
| No change to system DNS settings | Fixed rule |
| No installed Windows service or driver | Fixed rule |

Anything outside this table is out of scope until the owner approves it.

## 2. Technology (fixed)

| Layer | Choice | Reason |
|---|---|---|
| Core (orchestration, proxy, profiles, engines) | Go | Matches the DNS tunnel engines, simple Windows builds, good concurrency |
| UI | Wails + React + TypeScript | Web UI, direct Go bindings, no Qt runtime |
| Engines written in other languages | Rust or other, only when technically required | Must be isolated behind an external-process boundary |
| Storage | SQLite for profiles and settings (Planned) | Structured data, single file |
| Secrets | Secret store; DPAPI-protected on Windows (Planned). In-memory store implemented now. | Secrets never live in profiles |

## 3. Components

```
UI (React / TypeScript)                             Planned
  │  typed bindings (Wails)
  ▼
Application service                                 Planned
  ├─ Profile service (versioned import/export)      Profile model: Implemented
  ├─ Engine registry and capability resolver        Implemented (core/internal/engine)
  ├─ Session manager and lifecycle                  Lifecycle state machine: Implemented
  ├─ Proxy gateway (SOCKS5, HTTP CONNECT)           Implemented (core/internal/proxy)
  ├─ Secret store                                   In-memory: Implemented; DPAPI: Planned
  ├─ Resolver catalog and scanner                   Not started
  ├─ Event bus, metrics, redacted logs              Not started
  └─ Update and diagnostics                         Not started
  │
  ├─ Native Go engine adapters                      Not started (no engine is integrated)
  └─ External engine host (process, stdin/stdout)   Not started
```

### 3.1 Dependency direction

- `profile` depends on nothing inside the project.
- `secrets` depends on nothing inside the project.
- `engine` depends on `profile`. It defines the contract that engines implement.
- `proxy` depends on nothing inside the project. It receives a `DialFunc` from the session layer.
- Engines depend on `engine` and `profile`. They must not import `proxy`, the UI, or each other.
- The UI depends only on the application service, never on an engine package.
- Nothing in `core/` imports code from the old CLI or from any third-party product. Third-party code is only allowed through a reviewed dependency (see section 7).

Any new import that breaks these directions is a `HIGH` finding.

## 4. Profile model (Implemented)

A profile has three sections, defined in `core/internal/profile/profile.go`:

- **Common:** `id`, `name`, `engineId`, `schemaVersion`, `endpoint`, `resolvers`, `proxy`.
- **Transport:** `transport.type` and `transport.options` (a JSON object).
- **Engine:** `engineConfig.schemaVersion` and `engineConfig.options` (a JSON object, owned by the engine).

Rules:

1. A profile never contains a secret. Keys that look like secrets are rejected. Credentials are referenced by name (`proxy.authRef`).
2. `bindMode: "lan"` requires `proxy.authRef`.
3. Unknown JSON fields are rejected on load.
4. Schema versions: a version newer than the build is rejected. Older versions go through migrations. The migration table is empty, because version 1 is the first schema.
5. Validation messages never include the value that failed.

## 5. Engine contract (Implemented)

Defined in `core/internal/engine`.

- `Engine` has `ID()`, `Version()`, `Capabilities()`, `Validate(profile)`, and `Start(ctx, profile)`.
- `Capabilities` fields: `Transports`, `ResolverStrategies`, `AuthMethods`, `Multiplexing`, `TLS`, `Platforms`. Each has one defined meaning, documented in the code.
- The registry stores a copy of the capabilities at registration. Later changes to the engine have no effect.
- The registry rejects nil and typed-nil engines, invalid IDs, invalid capabilities, and duplicate IDs.
- `Registry.ValidateProfile` runs the common rules first, then checks transport support, then runs the engine's own rules. Engine rules run only if the common rules pass.
- `Registry.Start` validates before it calls the engine.

### 5.1 Session lifecycle (Implemented)

```
starting --MarkReady--> ready --Close--> stopping --> stopped
    |                                         ^
    +--------------Finish(err)----------------+--> failed
```

- `Ready` closes only through `MarkReady`, and only from `starting`. Starting a process or opening a listener is not enough.
- `Done` closes once, through `Finish`.
- `Close` is idempotent. It calls the engine's stop function once, and waits at most `DefaultStopTimeout` (10 s) or until the caller's context ends. After that the session is finished with `ErrStopTimeout`.
- Cancelling the start context stops the session.

Planned: a full event bus for state changes, and per-engine handshake checks that set `Ready`.

## 6. Proxy gateway (Implemented, not yet wired)

Defined in `core/internal/proxy`.

- `NewServer` requires a `DialFunc`. Without one, construction fails.
- `Server.Listen(addr, protocol)` is the only way to open a listener. It checks the bind address first. Only a literal loopback IP (`127.0.0.0/8`, `::1`) may be bound without credentials. Hostnames, including `localhost`, are refused without credentials, because a name can resolve differently on each machine. Any other address (including `0.0.0.0`, `::`, an empty host, and LAN IPs) requires credentials.
- `NewServer` copies the credentials. Later changes by the caller have no effect.
- Limits: concurrent connections (default 256), handshake deadline (10 s), dial deadline (15 s).
- A panic in one connection closes that connection only.
- SOCKS5: RFC 1928 and RFC 1929. Only `CONNECT`. BIND and UDP ASSOCIATE return reply `0x07`.
- HTTP CONNECT: only `CONNECT`. Bodies are refused. Basic `Proxy-Authorization` is required when credentials are set.
- The gateway does not log. Logs, when added, must never record credentials, full URIs, or targets.

**LAN credentials are not encryption.** On a LAN listener, SOCKS5 username/password (RFC 1929) and HTTP Basic credentials are sent in clear text. Requiring credentials only stops unauthenticated clients. It does not protect the credentials or the traffic from other devices that can see the LAN. Therefore:

- Every non-loopback listener reports `LANCleartextWarning` through `Listener.Warnings()`. The UI must show this warning to the owner before LAN sharing is turned on. (UI not built yet.)
- The user-facing text must never describe LAN credentials as secure transport.
- Encrypted LAN access (for example TLS on the listener) is not in scope. It needs a separate owner decision.

**Relay behaviour.** When one direction of a relay ends, the peer is half-closed if it supports `CloseWrite` (TCP). If it does not (for example a wrapped TLS connection), the connection is not closed. Instead, a read deadline (`RelayLinger`, 30 s) bounds the remaining direction.

## 7. Dependencies and licenses

Before any dependency or reused code is added, the PR must record:

- the license, and whether it is compatible with the project's license decision (the owner decides this; until then, no copyleft code is copied),
- the exact version, source URL, and SHA-256 hash,
- the maintenance status and known security issues,
- Windows x64 build status.

Reference projects reviewed so far, and their status:

| Project | License | Use |
|---|---|---|
| Unbar for Windows | GPL-3.0 (overall) | Architecture reference only (process boundary, control API). No code copied. |
| Soar (getlantern) | Apache-2.0 | Candidate dependency for the Soar engine. Not added yet. |
| Rawline | GPL-3.0 | Reference for a lock file with revision and SHA-256. No code copied. |
| WhiteDNS Desktop | Proprietary ("source-available") | Observed behavior and high-level architecture only. No code, UI, asset, or schema copied. |
| dnstt client app | See upstream | Reference for SOCKS5 desktop builds. Not added. |

Pinned external sources must appear in a lock manifest with a SHA-256 hash. No unpinned source is fetched at build time.

## 8. Security requirements (fixed)

- Host-key verification for SSH is mandatory. No insecure bypass.
- TLS certificate verification is never disabled in production code.
- Credentials are never logged, never put in URLs, never put in command-line arguments or environment variables visible to other processes.
- The control channel between the UI and the core (when it exists) listens on loopback only, uses an ephemeral port, and uses a random token of at least 256 bits. The token is passed over stdin or an inherited pipe, not on the command line.
- Input from URIs and profiles is validated before any engine starts.
- Errors shown to the user never contain passwords, private keys, tokens, or full URIs.

## 9. Testing policy

- `go vet`, `go test -race`, and `gofmt` must pass for every PR that touches `core/`.
- Security rules have negative tests: bind without credentials, nil dialer, wrong passwords, malformed input, oversized input, timeouts.
- Network behavior is tested with loopback listeners. Tests must not reach the internet.
- A real end-to-end test with a real engine is required before any engine is called "working". It is not required for the core scaffold.

## 10. Not decided yet (owner decisions needed)

- Project license (affects which reference code may be reused).
- The first engine to integrate after the scaffold. The preliminary priority in the research spec is DNSTT, then VayDNS.
- Whether the UI control channel uses HTTP, gRPC, or a custom framed protocol.
- Update and release channel.
