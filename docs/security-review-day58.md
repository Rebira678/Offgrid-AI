# Security review, Day 58

A pass before the first pilot user: fuzzing, dependencies, secrets, build toolchain. It states what was run, what it found, and what it could not check. It is not an outside audit; none has happened.

## Fuzzing

Each of the six fuzz targets ran for 40 seconds on a 2-vCPU container. None crashed or hung.

| Target | What it feeds | Result |
|---|---|---|
| `FuzzParseKeyFile` | key files read from disk | pass, 40 s |
| `FuzzDeviceID` | device ID strings | pass, 40 s, about 35,000 executions a second |
| `FuzzSyncRequestBody` | the body of a sync request | pass, 40 s, 518,000 executions |
| `FuzzSyncAuth` | the sync authentication header | pass, 40 s |
| `FuzzRules` | plain-language requests to the rules | pass, 40 s |
| `FuzzApplyRemoteOp` | an op arriving from another device | pass, 40 s, about 19,000 executions (each one opens a store, so it is slow) |

Forty seconds finds shallow bugs only. The scheduled `fuzz.yml` workflow runs them longer; run each for an hour before the first pilot (`go test -run '^$' -fuzz FuzzApplyRemoteOp -fuzztime 1h ./internal/store/sqlstore`) and keep any corpus files it writes under `testdata/fuzz`.

## Dependencies

| Module | Version | Licence | Used for |
|---|---|---|---|
| `github.com/mattn/go-sqlite3` | v1.14.22 | MIT | the database (cgo; it carries its own copy of SQLite) |
| `pgregory.net/rapid` | v1.2.0 | MPL-2.0 | tests only, not in the program |

Nothing else. The program has one runtime dependency besides the Go standard library, so the supply-chain surface is small. `go mod verify` passes in CI.

### Finding 1: the bundled SQLite is old

go-sqlite3 v1.14.22 carries **SQLite 3.45.1**. Releases of SQLite since then fixed a number of security issues; `https://www2.sqlite.org/cves.html`, read today, lists, among others, fixes in 3.49.1, 3.50.2, 3.50.3, 3.52.0, 3.53.2 and 3.54.0. What those need from an attacker is the question that matters here:

- **Attacker-supplied SQL.** The program builds no SQL from text a person types: every statement is a fixed string with parameters (a search for string-built SQL in the non-test code found none). Not reachable through normal use.
- **FTS5, the zip and session extensions.** Not compiled in: the build uses no build tags. Not reachable.
- **A malicious database file or WAL file.** Reachable in one way: if you open a database or restore a backup that someone else handed you. Offgrid reads its own database, and sync exchanges ops (rows), never database files. So the exposure is `offgrid backup restore` and any support case where someone opens a file you did not make. Do not restore a backup you did not make yourself.

**Action:** upgrade to go-sqlite3 v1.14.49, which carries SQLite 3.53.4. I tried it in an isolated copy: it builds and **all 47 packages pass `go test -short`**, including the golden databases for every schema version, so existing databases open and migrate. It does not carry 3.54.0, so the issues fixed there (several need a malicious file or SQL) remain until go-sqlite3 ships it. To apply:

```bash
go get github.com/mattn/go-sqlite3@v1.14.49 && go mod tidy
go test ./... && scripts/repro-check.sh
```

I did not ship `go.mod` and `go.sum` (the project rule), so this is for you to apply. Do it first thing on Day 59, because every fix after it should be tested against the version that ships. The `-race` run, the 72-hour soak and the repro check should all be done on the upgraded build.

### Finding 2: releases were set to build with an end-of-life Go

`go.mod` says `go 1.22`, and the release workflow built with `go-version-file: go.mod`, i.e. the last Go 1.22, which no longer gets security fixes. **Fixed in this day's changes:** the release workflow and the repro job now pin Go 1.24.7, the version every test here ran on, and a test fails if they differ or fall below 1.24. CI still tests on 1.22 and `stable`, which is correct for the promise `go.mod` makes. Keep the pinned version current as Go releases patches (a Go standard-library fix only reaches users when you rebuild with it).

### `govulncheck`

Not run here: its vulnerability database is not reachable from the sandbox. The `govulncheck.yml` workflow runs it in CI. **Read its latest run before tagging**, and treat a finding in code the program actually calls as a blocker.

## Secrets

A scan of the repository for private-key blocks and common token formats (GitHub, AWS, Slack) found none. Test keys are generated at run time. This is a pattern scan, not proof: run a dedicated scanner over the history (for example `gitleaks`) before the repository is made public.

## Other checks that exist (earlier days)

Mutual TLS with membership checks, signed ops with a hash chain, an op-size and request-size limit, the support bundle that contains no text, labels that cannot carry task text, an update check that only tells, signed and pinned releases. Each has tests; see the [threat model](threat-model.md).

## Not checked

- No outside review, no penetration test, no fuzzing beyond 40 seconds per target.
- The phone app's browser-side code was tested with a scripted browser, not audited.
- `govulncheck`, a history-wide secret scan, and the first signed release have not run.
- Physical access to a device: a copied database or device key is readable by whoever has it. Disk encryption is the user's job (see the [security model](site/security.md)).
