# REVIEWS

Reports from the independent reviewer (ChatGPT), and the executor's responses to them.

The review conversation happens on the pull request, where it is visible to the owner. This folder keeps a durable copy: each finding, its severity, the response status, and the commit that answers it. The copy lets the owner and the next reviewer see the history without reading the PR thread.

## Naming

`REVIEWS/<mission>-<review-number>.md`, for example `REVIEWS/0001-1.md` for the first review of mission 0001. Later rounds use `0001-2.md`, and so on.

## Rules

- Create the file from `TEMPLATE.md` when a review arrives.
- Copy each finding exactly as written, then add the response status and the commit SHA.
- Do not delete or rewrite earlier rounds. Add a new file for the next round.
- Statuses and severities are defined in `AGENTS.md` section 4.
