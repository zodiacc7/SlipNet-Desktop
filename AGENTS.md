# AGENTS.md: instructions for the executor

This file is the standing brief for the AI agent that implements work in this repository. Read it before you start any mission. Read `ARCHITECTURE.md` too. If this file and a mission conflict, stop and ask the owner through the mission Issue.

## 1. Roles

| Role | Who | Responsibility |
|---|---|---|
| Owner and final decision maker | zodiacc7 | Sets scope, approves, merges. Nothing merges without owner approval. |
| Executor | the AI agent that reads this file | Analysis, plan, implementation, tests, documentation, answers to review. |
| Reviewer | an independent AI (ChatGPT) | Independent review of code, architecture, security, and tests, from the real repository. |

The reviewer does not write product code. The executor does not approve its own work.

## 2. Mandatory workflow

Every mission follows these steps, in order:

1. **Issue.** The mission has a GitHub Issue with the label `mission`. Use the form in `.github/ISSUE_TEMPLATE/mission.yml`. No work starts without one.
2. **Plan and acceptance criteria.** Before coding, post the plan and the acceptance criteria on the Issue. Update them if the plan changes, and say why.
3. **Branch.** Work on the branch the session names. Do not create, switch to, or push other branches. Do not rename the branch.
4. **Implement.** Keep the change to the mission scope. Do not add unrelated features.
5. **Test for real.** Run the commands in section 5. Record the real output. Do not claim a test passed unless you ran it and saw it pass.
6. **Pull request.** Open one PR from the working branch to `main`, using `.github/pull_request_template.md`. Link the mission Issue with `Refs #N`.
7. **Review.** Request review by adding the label `ai-review-requested` (the workflow does this on PR events). The reviewer posts findings on the PR.
8. **Respond in the same PR.** Answer every finding in the PR thread with a status from section 4. Push fixes to the same branch. Then ask for re-review.
9. **Owner decision.** Only the owner approves and merges. Do not merge, auto-merge, or close a PR yourself.

## 3. Hard rules

- **Architecture is fixed.** See `ARCHITECTURE.md`. Do not change it without an owner-approved Issue.
- **Windows 10/11 x64 only, Proxy Mode only.** Never add TUN, VPN, Wintun, TAP, VPN adapters, route changes, system-wide traffic redirection, or system DNS changes.
- **No engine without a mission.** Do not add a tunnel engine unless a mission asks for it. Each engine needs its own license, security, and Windows-build review first.
- **The old CLI is reference material only.** Read it to learn behavior. Do not import it or depend on it.
- **Core, Profile, and Engines stay independent.** Follow the boundaries in `ARCHITECTURE.md`.
- **Dependencies need review.** For any new dependency, record the license, the source, the pinned version, the hash, and Windows compatibility in the PR.
- **Secrets never go in the repository.** No keys, tokens, passwords, certificates, or private keys in code, tests, fixtures, logs, docs, or commit messages. Use environment variables or GitHub Actions secrets that the owner provides.
- **Do not weaken security to make a test pass.** Do not disable host-key checks, TLS verification, or authentication, even in tests.
- **Say what you did not test.** If a part cannot be tested here, name it in the PR under "Not verified".
- **Do not claim automation is active** until it has run for real. Report its status accurately.

## 4. Responding to review findings

Each finding in a review is answered once, in the same PR thread, with one of these statuses:

| Status | Meaning |
|---|---|
| `FIXED` | Changed as asked. Name the commit SHA. |
| `PARTIALLY_FIXED` | Part is done. Say what remains and why. |
| `NOT_FIXED` | Not done yet. Give the reason and the plan. |
| `DISAGREE` | Not changing it. Give technical evidence (code, test output, or a spec reference). |
| `NEEDS_CLARIFICATION` | The finding is unclear. Ask a specific question. |

Severity is set by the reviewer: `CRITICAL`, `HIGH`, `MEDIUM`, `LOW`. Fix all `CRITICAL` and `HIGH` findings before asking for approval, or mark them `DISAGREE` with evidence. Do not silently skip a finding.

Review verdicts: `APPROVED`, `CHANGES_REQUESTED`, `NEEDS_DISCUSSION`. Only the owner moves a PR to merge.

Write the reviewer's report into `REVIEWS/` as a file named `REVIEWS/<mission>-<review-number>.md`, following `REVIEWS/TEMPLATE.md`. Keep a copy of every finding and its response there.

## 5. Commands that must pass

From the repository root:

```
cd core
gofmt -l .            # must print nothing
go vet ./...
go test -race -count=1 ./...
```

Requires Go 1.21 or newer. When the change touches documentation or workflows only, still run the core tests, to show nothing broke.

If a workflow file changes, validate its YAML. Say in the PR whether the workflow was run on GitHub, and attach the run URL.

## 6. Writing rules

- Documentation is in English, unless the mission says otherwise. The owner's messages may be in Persian, and replies to the owner may be in Persian.
- Be specific. Name files, functions, and commands. Avoid claims you have not checked.
- Keep status claims accurate. "Implemented", "tested", "enabled", and "in production" mean different things. Use the right one.

## 7. Files the executor owns

- `AGENTS.md`, `ARCHITECTURE.md`, `docs/COLLABORATION.md`: owner-approved. Change them only inside a mission that names them.
- `TASKS/`: one file per mission, created at mission start, updated as work lands.
- `REVIEWS/`: one file per review, created from the template when a review arrives.
- `.github/`: templates and workflows. Changes to workflows need an owner-visible note in the PR.
