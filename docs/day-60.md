# Day 60: The beta release

**Roadmap:** release v1.0.0-beta; start the pilot with at least one real user on their own devices; a public write-up with measured numbers and limits; plan the next 30 days from what the pilot says.

## What is in this day's change

- `scripts/beta-gate.sh`: a go/no-go check run before tagging. It refuses unless: the tag is `vX.Y.Z-beta.N` and unused; go-sqlite3 is v1.14.49 or newer; a soak verdict file says `SOAK PASSED` with no failing line; the soak report has no blanks and states zero open data-loss bugs; the changelog has an entry; no `{{PLACEHOLDER}}` is left in the write-up, plan, known issues or changelog; the working tree is clean. Tested with a passing repository and eleven refusals, mutation-tested, and shown to refuse the real repository today.
- `CHANGELOG.md`, [the public write-up](public-beta-writeup.md) (measured numbers with date and hardware, and the list of what was not done), [pilot feedback form](pilot/feedback.md), [next-30-days](next-30-days.md) as a template.

## What I could not do, and why it matters

I cannot tag, publish, or install anything on a user's machine, and there is no pilot user or soak result in this environment. So **the beta is not released**: the gate fails on the real repository on purpose until you have done the steps below. A beta tagged without a passing soak would be a promise nobody has tested.

The write-up has one marked gap (`{{SOAK_RESULT}}`) that only the real run can fill. Write what the verdict printed, including anything that failed and what you did about it.

## Your part, in order

1. Apply the SQLite bump, run `go test -race ./...`, commit.
2. Run the 72-hour soak on two real devices with `chaos.sh`, three power pulls each, then `offgrid sync verdict ... | tee verdict.txt`. Fill in `docs/pilot/soak-report.md`. If it fails: fix, bump to rc.2, run again.
3. Fill the `{{...}}` markers: release date in `CHANGELOG.md`, the soak result in the write-up, the feedback address in the form. Update `known-issues.md` with the real findings.
4. Run `scripts/beta-gate.sh v1.0.0-beta.1 verdict.txt`. It must print GO.
5. Tag `v1.0.0-beta.1` and push; the release pipeline builds, signs and publishes. Run `scripts/verify-release.sh DIR v1.0.0-beta.1` on the download. This is the pipeline's first real run: expect to fix something, and do not announce until it verifies.
6. Give the pilot kit to at least one user and **watch their first install** (call or screen share). Their feedback, not this document, fills `next-30-days.md`.
7. `cmd/offgrid/main.go` still says `version = "0.30.1"`; the release build stamps the real one with `-ldflags -X main.version=...`. Check `offgrid version` on the downloaded binary says `1.0.0-beta.1`.
