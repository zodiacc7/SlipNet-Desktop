# Automation status

This file states what is automated, what is not, and what the owner must provide for each option. Statuses are kept accurate: an item is **active** only after it has run for real on GitHub.

## Active

| Item | What it does | Needs | Verified by |
|---|---|---|---|
| PR review-request workflow (`.github/workflows/ai-collab-notify.yml`) | On PR open, reopen, new commit, or ready-for-review: adds the label `ai-review-requested` and posts one comment per head commit SHA. | Nothing. Uses the built-in `GITHUB_TOKEN` with `pull-requests: write`. | See the mission record `TASKS/0001-collaboration-infrastructure.md`, section "Test results". |

## Not active

| Item | Status | What is needed |
|---|---|---|
| Automatic AI review by an API call from Actions | **Not implemented.** | An API key for the review model, stored as a GitHub Actions secret named by the owner (for example `REVIEWER_API_KEY`). The owner must also approve the model, the cost limit, and the data sent (the PR diff leaves GitHub). |
| Automatic wake-up of the executor when a review arrives | **Not implemented.** | The executor runs only when the owner starts a session in Arena. A GitHub event cannot start it. A mechanism from Arena (for example a webhook or a scheduled session that reads open PRs) is needed. Owner decision. |
| Enforced "no merge without owner approval" | **Not configured.** | Branch protection on `main`: require one approving review, from the owner, and block direct pushes. This is a repository setting. The owner configures it, or approves the executor to do it. |

## Option analysis

### Option A: GitHub-only collaboration (current)

- The reviewer reads the public repository and the PR, and posts findings on the PR.
- The workflow notifies both sides through labels and comments.
- The owner, or a session started by the owner, passes the executor to the thread.
- Needs no keys. Its weakness is that the executor waits until someone starts a session.

### Option B: API reviewer inside Actions

A workflow on `pull_request` would:

1. read the diff through the GitHub API,
2. send it to the review model with a fixed review prompt,
3. post the model's output as a PR review.

Risks that must be handled before it is enabled:

- **Prompt injection.** PR titles, descriptions, and code comments come from contributors. The model output is untrusted text. It must never trigger commands, and the workflow must never run it.
- **Secret exposure.** The API key is only read in the Actions job. It must not be echoed in logs. Forked PRs do not get secrets, so the job must not run for them.
- **Cost and size limits.** Diffs must be capped. The review must be rate-limited per PR.
- **Permissions.** The job gets `pull-requests: write` only. It must not get `contents: write`.

Not implemented. Not active.

### Option C: executor wake-up

A GitHub webhook can only notify an external service. The executor cannot receive it unless Arena provides a way to start a session from that service. Until then, the owner starts each session.

## What the owner needs to provide

1. Decision on Option B: yes or no, and which review model and budget.
2. If Option B: a repository secret named `REVIEWER_API_KEY`. Never paste the key into chat, an Issue, or a file in the repository.
3. Decision on Option C, or confirmation that sessions are started by hand.
4. Branch protection on `main` (see "Not active").
