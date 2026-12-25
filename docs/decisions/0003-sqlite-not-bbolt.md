# 0003 — SQLite (WAL), not bbolt

Status: accepted

## Context
The brief asks for SQLite and for a critique of bbolt as an alternative.

## Comparison
| Need | SQLite | bbolt |
|---|---|---|
| Library search, sort, filters, "recently played", per-profile aggregates | Queries and indexes | Hand-built secondary indexes kept consistent by application code |
| Atomic redemption (`uses < max_uses`) | One `UPDATE … RETURNING` | Possible (single writer) but hand-coded |
| Schema evolution | SQL migrations | Custom rewrite code per change |
| Consistent online backup | `VACUUM INTO` | `Tx.WriteTo` (comparable) |
| Inspecting data when something goes wrong | Any SQLite tool | Custom tooling |
| Concurrency | Many readers + one writer (WAL) | Many readers + one writer |
| Dependency weight | Larger (pure-Go port, ≈ 10 MB of binary) | Tiny |

## Decision
SQLite. FlyArcade's data is relational (games ↔ versions ↔ sessions ↔ profiles
↔ saves ↔ invitations) and the UI needs ad-hoc ordering and filtering. bbolt
would move a query engine's worth of index maintenance into application code.

## Details
WAL, `synchronous=NORMAL`, `busy_timeout=5000`, foreign keys on, `IMMEDIATE`
write transactions, flexible fields as JSON text, migrations by
`PRAGMA user_version` with a snapshot before each upgrade.
