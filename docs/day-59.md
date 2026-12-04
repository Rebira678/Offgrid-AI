# Day 59: Fix-only day, freeze, release candidate

**Roadmap:** fix soak findings; write upgrade path and known issues; freeze schemas for the beta; re-run race, fuzzers and benchmarks; review for accidental API changes.

## What changed

Fixes only, plus the freeze. No new features.

- **Schema freeze** (`TestFrozenMigrationsAreUnchanged`, `TestMigrationsAreNumberedWithoutGaps`): a hash per shipped migration.
- **Wire freeze** (`TestWireFormatIsFrozen`): protocol numbers, paths and every JSON field of every wire struct. Needed because the server rejects unknown fields, so even adding a field breaks older peers.
- **API freeze** (`TestAPIIsFrozenForTheBeta`): operations, stability and schema properties; growth is allowed, removal or demotion fails.
- Each was mutation-tested: editing a shipped migration, adding a wire field, changing `MinProtocol`, renaming a `/v1` path all fail the right test.
- **One real bug found by re-running the benchmarks:** `BenchmarkDeleteTask` and `BenchmarkRemoveNote` left their store open, so the benchmark binary's goroutine-leak check failed. A test helper bug, not a product one. Fixed with a cleanup.
- Docs: [freeze](freeze.md), [upgrading](upgrading.md), [known issues](known-issues.md).

## Evidence

- All six fuzz targets passed again (30 s each for five of them; the rules fuzzer ran in the Day 58 pass).
- Every benchmark runs once without failure.
- Full suite, race detector, lint and wasm: see the run at the end of this day's message.

## Soak findings

None to fix: the real soak has not been run, so there are no findings. The rehearsal's three bugs were fixed on Day 58.

## Release candidate

The RC is this tree plus the go-sqlite3 bump (your command). Tag it `v1.0.0-rc.1` once the full suite passes on the bumped build and the soak is running or has passed. A soak failure means rc.2, not beta.

## Your part

1. Apply `go get github.com/mattn/go-sqlite3@v1.14.49 && go mod tidy`, run `go test -race ./...`, commit.
2. Check the soak result. If it is not finished, do not tag the beta: Day 60's release waits for it.
3. Add real findings and open bugs to `known-issues.md`.
4. Tag `v1.0.0-rc.1`, let the release pipeline run, and run `scripts/verify-release.sh` on what it made. That is the first test of the pipeline; expect to fix something.
