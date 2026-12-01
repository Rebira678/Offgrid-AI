# Day 56: Docs site, week review, pilot users

**Roadmap:** docs site (install, concepts, security model, troubleshooting, API) built from the repo; review the week; weekly update; confirm pilot users. Done when a stranger gets from nothing to a synced pair in under 30 minutes and at least one pilot user is confirmed.

## What was built

- `internal/docsite` and `cmd/docsite`: a small Markdown-to-HTML builder (no dependencies, everything escaped) and a link checker. `go run ./cmd/docsite build -out site` writes the site; `go run ./cmd/docsite check` checks every link and `#anchor` in every Markdown file.
- `docs/site/`: Start here, Install, Quickstart (a synced pair), Concepts, Security model, Troubleshooting, and `site.json`, which also pulls in Running a node, Observability, the Alert runbook, the HTTP API, the Threat model and the Architecture.
- Examples as tests: the quickstart's commands are in `offgrid-test` blocks and `TestDocumentedExamplesRun` executes them (two scratch databases, a real `sync serve` in the background). A line `# expect: TEXT` checks the output. A test pins that the quickstart keeps at least 8 tested commands and one server, so removing a tag cannot make it pass silently.
- CI: a `docs` job (link check, site build, documented commands, the site kept as an artifact for 7 days).

## What the link checker found

12 links in `docs/complete_guide_day_1_to_17.md` pointed at heading anchors that do not exist (the headings end in a `(code)` part the links left out). Fixed. It also needs to know that `../../actions/...` in the README badges is a GitHub-relative address, not a file.

## Not done, and cannot be done by me

- **A stranger, in under 30 minutes.** Nobody has followed the quickstart cold. The commands are tested; the 30 minutes is not. Time one real person (below).
- **At least one confirmed pilot user.** That is a person saying yes.
- **Links to other websites are not checked** (they need the network and flake). Run a link checker over the built site before a launch.
- **The site is not published anywhere.** CI builds it; hosting it (GitHub Pages, say) is your choice.
- The Markdown renderer covers the subset these pages use: no nested lists, no reference-style links, no raw HTML. A page that needs those will show them as plain text.

## The week, for the weekly update (Days 50 to 55, what is true)

- Phone app: pair once, then it queues edits offline and syncs; tested with a real browser, not a real phone on a real network.
- Stable HTTP API (`/v1`, checked against its OpenAPI file), signed webhooks, CSV export and import.
- Backup, restore (never deletes), upgrade safety copies, golden databases for every schema version, support bundles with no task text.
- Metrics, health and readiness endpoints, eight alerts with a runbook section each, a deliberately broken sync that trips `sync_stalled`.
- Still unproven: a week of use by a real person; the 72-hour soak on real devices (Day 58).

## Your part

1. Run `go run ./cmd/docsite check` and `go run ./cmd/docsite build -out site`, and open `site/index.html` in a browser.
2. Give the quickstart to one person who did not build Offgrid, sit beside them, say nothing, and time them. Write down every place they stop. Fix the page, not the person.
3. Ask at least one pilot candidate and write down their name, device, what they will do with it, and the day they start. Day 58 needs real devices.
4. Send the weekly update (a draft is in the section above).
