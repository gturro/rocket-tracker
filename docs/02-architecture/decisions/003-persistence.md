# ADR-003: Application data persistence

## Status

Accepted for the initial self-hosted prototype.

## Context

The scope calls for storing launch information, basic historical launch
records, and relevant status information. The repository contains an initial
SQL migration and a Compose data-volume mapping, but these artifacts do not
establish a selected database or a working application persistence
implementation. Mosquitto's own broker persistence is separate from application
data storage.

## Decision

Use SQLite with the existing pure-Go SQLite driver. Store application data in
a local database file, with foreign keys enabled and versioned SQL migrations.
The `backend/internal/database/` package opens and migrates a caller-supplied
path; SQL repositories are in `backend/internal/repository/`. The HTTP server
and ingestion process share that database through the Compose data mount.

## Alternatives

PostgreSQL would support a separate shared database service and more concurrent
writers, but adds deployment and operational complexity for this prototype.

## Consequences

- A single file and the already-declared driver keep local deployment simple.
- SQLite serializes writes; multi-process access, storage placement, backups,
  restore testing, and future concurrency requirements need operational review.
- Data retention and backup policies remain future work; broker persistence is
  not application persistence.
