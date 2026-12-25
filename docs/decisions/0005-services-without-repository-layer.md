# 0005 — Services own their SQL; no repository layer

Status: accepted

## Decision
`internal/app` holds services (auth, games, importer, play, invites, backup)
that contain their SQL directly. `internal/httpd` contains no SQL and no
business rules. There is no separate repository/DAO package and no ORM.

## Why
With one database engine, about fifteen tables and one developer, a repository
layer would be pass-through code. Keeping a rule and its query in the same
function makes transactions obvious (for example redemption, import commit).

## Trade-off
Swapping the database engine would touch every service. That is not a goal.
