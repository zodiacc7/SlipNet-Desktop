# Mission 0001: AI collaboration infrastructure

- **Issue:** #1
- **Branch:** `arena/4c89fc56-slipnet-desktop`
- **PR:** #2
- **Status:** in review
- **Owner approval:** pending

## Goal

Make GitHub the shared channel between the executor and the independent reviewer.

## Scope

- In: `AGENTS.md`, `ARCHITECTURE.md`, `docs/COLLABORATION.md`, `docs/AUTOMATION.md`, `TASKS/`, `REVIEWS/`, `.github/` templates and the review-request workflow.
- Out: engines, product features, any call to an external AI API.

## Plan

1. Inspect the repository, branches, and docs. Done: one working branch, no existing PRs, no `.github/`, no AGENTS.md.
2. Write the documents and templates.
3. Add the workflow and test it on the real PR.
4. Validate YAML and Markdown.
5. Open the PR. Do not merge it.

## Acceptance criteria

- [ ] AGENTS.md, ARCHITECTURE.md, docs/COLLABORATION.md, TASKS/, REVIEWS/ exist and match the rules in Issue #1.
- [ ] Issue forms and PR template exist under `.github/`.
- [ ] The workflow runs on the real PR, adds `ai-review-requested`, and posts one request comment per head SHA. Checked with `gh run list` and `gh pr view`.
- [ ] No secret, key, or token is in the repository.
- [ ] Automation not tested is reported as not enabled (`docs/AUTOMATION.md`).
- [ ] `core/` tests still pass.
- [ ] PR opened, not merged.

## Work log

| Change | Commit |
|---|---|
| Mission Issue #1 created, labels created | n/a |
| Documents, templates, workflow | see PR commits |

## Test results (real output)

- `gofmt -l .`, `go vet ./...`, `go test -race -count=1 ./...` in `core/`: all pass.
- YAML of `.github/**/*.yml` parsed with PyYAML: OK.
- Workflow `AI collaboration notify`, run 53196559818 on PR #2 (`pull_request: opened`): conclusion **success**. The label `ai-review-requested` was added. One review-request comment was posted for head SHA `c8674f6`.
- The same run was re-run (attempt 2): still success. The PR still had **one** request comment, so the per-SHA dedupe works.
- Not checked: the job log text could not be read through `gh run view --log`. The result is based on the job conclusion and the comment count.

## Not verified

- Option B (API reviewer): not implemented, so not tested.
- Branch protection: not configured, so the merge rule is a policy, not yet enforced.
