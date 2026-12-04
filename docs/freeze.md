# The beta freeze

From the beta tag on, three things are promised and three tests hold them. A change that breaks one fails the build.

| Promise | What is pinned | Test | What is allowed |
|---|---|---|---|
| A database written by any beta or later build opens in every later build. | A hash of every shipped migration (version, name, SQL). | `TestFrozenMigrationsAreUnchanged` in `internal/store/sqlstore` | Adding a migration. It then needs its own golden database (`golden_test.go` fails without one). |
| Two devices on different builds still sync, or one is told clearly to upgrade. | The sync protocol numbers, the header, the paths, and every JSON field of every wire struct. | `TestWireFormatIsFrozen` in `internal/syncer` | Nothing silently. The server rejects unknown request fields, so adding a field breaks older peers. A change moves `ProtocolVersion`, and the frozen file is rewritten on purpose. |
| A script written against `/v1` keeps working. | Every operation, its stability, and every schema property in `openapi.json`. | `TestAPIIsFrozenForTheBeta` in `internal/api` | Growth only: new operations, new properties. Removing or demoting one fails. |

## Changing a frozen thing on purpose

Run the test with `FREEZE_UPDATE=1` to rewrite its file under `testdata/freeze/`, and explain the reason in the change. After the beta tag the answer to "can I edit a shipped migration" is no; write a new one. For the wire format the answer is a new `ProtocolVersion`, a `MinProtocol` decision, and a note in [upgrading](upgrading.md).

## What the freeze does not cover

- **The derived view.** The tasks table is rebuilt from ops, so its shape may change with a `projectionVersion` bump. That is not a promise broken: the data that matters is the log.
- **`/v0` routes** (webhooks, CSV import) and CLI output text. The `/v1` rules are in [api/versioning.md](api/versioning.md).
- **What the pinned hashes cannot see.** They detect a change to the migration text, not a change in what the program writes into the tables. The golden databases and the integrity check cover that, within the limit stated in [ADR 020](adr/020-operations-backup-restore-upgrade-safety.md).
- **Honesty about the first run.** The freeze files were generated from the tree on Day 59. They pin what the beta is, not what anyone reviewed as right.
