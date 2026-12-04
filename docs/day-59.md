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
