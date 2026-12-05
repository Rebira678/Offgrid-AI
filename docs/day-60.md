# Day 60: The beta release

**Roadmap:** release v1.0.0-beta; start the pilot with at least one real user on their own devices; a public write-up with measured numbers and limits; plan the next 30 days from what the pilot says.

## What is in this day's change

- `scripts/beta-gate.sh`: a go/no-go check run before tagging. It refuses unless: the tag is `vX.Y.Z-beta.N` and unused; go-sqlite3 is v1.14.49 or newer; a soak verdict file says `SOAK PASSED` with no failing line; the soak report has no blanks and states zero open data-loss bugs; the changelog has an entry; no `{{PLACEHOLDER}}` is left in the write-up, plan, known issues or changelog; the working tree is clean. Tested with a passing repository and eleven refusals, mutation-tested, and shown to refuse the real repository today.
- `CHANGELOG.md`, [the public write-up](public-beta-writeup.md) (measured numbers with date and hardware, and the list of what was not done), [pilot feedback form](pilot/feedback.md), [next-30-days](next-30-days.md) as a template.

