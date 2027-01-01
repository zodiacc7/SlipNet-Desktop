# How the two AIs work together

GitHub is the shared channel. The executor and the reviewer do not pass reports by hand. Everything that matters is written on GitHub, where the owner can see it.

## Parties

- **Owner** (zodiacc7): sets the mission, approves, merges. Final decision maker.
- **Executor** (the AI agent that works in this repository): writes the plan, the code, the tests, the docs, and the replies.
- **Reviewer** (ChatGPT): reads the real repository and the pull request, and writes findings.

## Channels

| What | Where | Who writes |
|---|---|---|
| Mission, plan, acceptance criteria | GitHub Issue (`mission` label, form in `.github/ISSUE_TEMPLATE/mission.yml`) | Owner creates the mission; executor adds the plan |
| Code, tests, docs | Working branch and PR (`.github/pull_request_template.md`) | Executor |
| Review request | Label `ai-review-requested` on the PR, plus a comment | Workflow (`.github/workflows/ai-collab-notify.yml`) or executor |
| Review findings | PR review comments and the file in `REVIEWS/` | Reviewer (PR), executor (copy in `REVIEWS/`) |
| Responses to findings | Replies in the same PR thread, using the status values from `AGENTS.md` | Executor |
| Durable history | `TASKS/` and `REVIEWS/` in the repository | Executor |
| Approval and merge | PR approval by the owner, then merge by the owner | Owner |

## Step by step

1. **Mission.** The owner opens a mission Issue, or the executor opens one for work the owner approved.
2. **Plan.** The executor comments on the Issue with the plan and the acceptance criteria, and records them in `TASKS/NNNN-*.md`.
3. **Implement.** The executor works on the session's working branch and pushes commits.
4. **Pull request.** The executor opens a PR to `main` and links the Issue with `Refs #N`.
5. **Notify.** The PR receives the `ai-review-requested` label. The workflow posts one comment per head commit with the repository URL and the commit SHA. The reviewer can read the PR diff from GitHub.
6. **Review.** The reviewer posts findings as PR review comments, with severity and, where useful, a suggested fix. The reviewer also states a verdict.
7. **Respond.** The executor replies to each finding in the same thread with one status: FIXED, PARTIALLY_FIXED, NOT_FIXED, DISAGREE, or NEEDS_CLARIFICATION. Fixes go in new commits on the same branch.
8. **Re-review.** The executor comments that the PR is ready for another round. The label is added again for the new commit.
9. **Decide.** The owner reads the thread and the `REVIEWS/` record, then approves or merges, or asks for more work.

## Who can do what

- The executor cannot merge or approve. Cannot close a PR to dismiss a finding.
- The reviewer cannot push to the branch.
- Only the owner approves and merges.

## What is not automated yet

The notification workflow only labels PRs and posts a comment. It does not call any AI API, and it does not make the executor act. Arena runs the executor only when the owner starts a session, so a review comment does not wake the executor by itself. See `docs/AUTOMATION.md` for the current state and the options.
