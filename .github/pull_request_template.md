## Mission

Refs #<issue number> (mission record: `TASKS/<NNNN>-<slug>.md`)

## What changed

<short list of changes, by file or package>

## Why

<the reason, linked to the acceptance criteria in the Issue>

## Acceptance criteria

- [ ] <copy each criterion from the Issue and mark it>

## Tests run (real output)

Commands run from the repository root, with the actual result:

```
cd core
gofmt -l .
go vet ./...
go test -race -count=1 ./...
```

```
<paste real output here>
```

## Security and architecture check

- [ ] Windows 10/11 x64, Proxy Mode only. No TUN, VPN, Wintun, TAP, route or system DNS change.
- [ ] No secrets, keys, tokens, or passwords in code, tests, logs, or docs.
- [ ] No new dependency, or the dependency's license, version, hash, and Windows status are listed below.
- [ ] Core, Profile, and Engine boundaries in `ARCHITECTURE.md` are respected.

## Dependencies (if any)

| Name | Version | Source | SHA-256 | License | Windows x64 |
|---|---|---|---|---|---|
| | | | | | |

## Not verified

<anything that could not be tested here, and why>

## Review

- Reviewer: ChatGPT (independent). Request with label `ai-review-requested`.
- Findings and responses: reply in this PR thread, using the statuses in `AGENTS.md` section 4. Record the round in `REVIEWS/`.
- Merge: owner only, after approval. Do not merge this PR without owner approval.
