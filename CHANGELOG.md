# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [2.2.0] - 2026-12-11

### Added
- **Demo seeds for every engine**: new MySQL/MariaDB-compatible shop seed, single-statement ClickHouse seed (loaded through `xmdb exec --sql`, since `--seed` cannot work without a ClickHouse restore command), and real KV/document backup blobs for Redis, Valkey and MongoDB. `examples/seed/README.md` documents each dataset, the exact load command, and the format/caveats: KV seeds are gzipped xmdb dump JSON, MongoDB seeds are gzipped `mongodump` archives (the bundled one carries the database name `xmdb-demo`), and directory seeds remain SQL-only. `make demo` creates all seven demo instances; `make demo-down` removes them.
- **Interactive Data Grid**: opening a SQL table now renders a real grid — sticky header and separator, a frozen row-number column, and columns sized to their widest value (capped, with `…`) instead of a flat 28-character cut. Whole columns scroll horizontally in a window with `‹N`/`›N` markers for off-screen columns and an edge peek of the next one; a cell cursor (`↑↓←→`/`hjkl`, PgUp/PgDn two rows) scrolls rows and columns into view. `0` returns to the first column, `f` opens a column visibility picker (persisted per table), `-`/`+` change the page size.
- **Row Editor**: `Enter`/`e` open the focused row for editing — typed fields (NULL toggle `Ctrl+N`, multi-line editing `Ctrl+X`, whole-statement preview `Ctrl+O`) with a live SQL preview (`Ctrl+S` saves). `n` inserts a row, `p` duplicates the focused one, `d` deletes after confirmation. Writes go through a per-engine dialect: bound parameters for PostgreSQL/MySQL/MariaDB, inline literals where the driver needs them (ClickHouse), and key-based `WHERE` addressing (PK, else unique columns, else all columns).
- **Grid actions**: `c` copies a cell or a whole row, `g` jumps to a table referenced by a foreign key, `E` exports the visible rows (filter and sort included) to CSV/JSON. `i` edits the active cell in place: typing replaces its value, `Tab` accepts it and moves to the next cell, `Enter` writes every touched cell with one statement, `Ctrl+N` toggles NULL and `Esc` cancels. Generated, hidden and read-only columns and multi-line values stay in the full-row Row Editor (`Enter`/`e`).
- **Value hygiene in the grid**: line breaks, tabs and control characters render as visible symbols or escapes (`⏎`, `⇥`, `\x…`), invisible format characters are neutralized, binary values show as `<binary N>`, oversized JSON as a size marker, and empty strings / literal `NULL` text are quoted so they cannot be mistaken for SQL NULL.

### Fixed
- **Toolchain docs & CI**: README and the CI/release workflows now use Go 1.26, matching the `go 1.26.0` directive in `go.mod` instead of the stale 1.25 references.
- **Non-SQL navigation**: Redis/Valkey/MongoDB overviews inherited the SQL diagram flag (on by default), so arrow keys and the mouse wheel were consumed by ERD handling and the list cursor did not move until `v` toggled the flag off. The diagram flag now only drives keyboard and mouse handling on SQL engines; `v`, `f` and the zoom/pan keys are inert elsewhere. Detail panes also keep their scroll position across the periodic refresh instead of jumping back to the top.
- **Data grid horizontal navigation**: moving the cell cursor left now brings skipped columns back into view. The window-scroll helper only advanced forward, so after scrolling right the selected cell went off-screen as the cursor walked back; `0` also resets the cell cursor instead of only the column window.
- **ClickHouse**: sorting a table used PostgreSQL identifier quoting for the `ORDER BY` column; table, column and sort quoting now share one `gridDialect` per engine.

## [2.1.2] - 2026-12-02

### Changed
- **TUI pane navigation is number-based**: `1` focuses the Sidebar and `2` the Right pane, from either side; Right-pane tabs cycle with `Tab`/`Shift+Tab` only. The old `h`/`l` and Left/Right-arrow pane switching, the `]`/`[` tab aliases, and the `1-4` jump-to-tab shortcuts are removed — arrows are now reserved for moving around (ERD grid selection, list cursors, scrolling). `Esc` still returns to the Sidebar, and `0` keeps its zoom/scroll reset roles.
- **TUI chrome matches the new scheme**: tab labels drop their stale `[1]`-`[4]` digits, the Sidebar title carries a `1` keycap, the tab bar a `2` keycap (tab clicks skip it), and footer context labels show the pane number (`[1 Sidebar]`, `[2 Info]`, …).

### Fixed
- **ERD diagram**: the viewport no longer snaps back to the selected table on its own. Auto-follow used to run inside the render, so every 5-second periodic refresh yanked the view back while you were panning freely with Shift+Arrows, mouse drag, or wheel. Following is now explicit: manual pan silences it (status line shows "free pan — 0: recenter"), and any cursor movement, table click, or `0` re-enables it.
- **ERD diagram**: cursor movement now matches the drawn grid. The grid lays tables out by relation order (`orderTablesForERD`), but Up/Down used to step the alphabetical list, so the selection jumped to visually unrelated cards. Navigation resolves through the same grid geometry the layout draws: Up/Down (`↑↓`/`k j`) move a full row keeping the column, Left/Right arrows move one column, PgUp/PgDn two rows; the ragged last row clamps instead of wrapping. Selection now also centers the view on the chosen card (edge-aligned when the card is larger than the pane).

## [2.1.1] - 2026-12-02

### Fixed
- **ERD diagram**: zooming no longer reflows the whole layout — the grid now depends only on the table count, so `+`/`-` scale boxes and gaps while every table keeps its neighbors and position.
- **ERD diagram**: column types are no longer cut at fixed slices (`timesta…`); name/type widths are measured per table and the type gets the room it needs (`character varying(255)` renders in full at detail zoom). Same treatment for the per-table detail diagram.
- **ERD diagram**: Shift+Arrows pan-down now actually works at detail zoom. Card heights never scaled with zoom, so the canvas was almost always vertically smaller than the pane and the pan clamp zeroed every vertical move; detail zoom now grows cards vertically, pan bounds use the exact rendered window size, and when the diagram genuinely fits, the status line says "diagram fits the pane — zoom in (+) to pan".

## [2.1.0] - 2026-12-01

### Security
- **Project manifest hardening** (`xmdb.yaml`): instance names must match the database-name charset, `env_file` must stay relative and inside the project directory, and env keys reject execution-sensitive names (`PATH`, `LD_*`, `BASH_ENV`, `XMDB_*`, …), so a cloned manifest cannot override the host child environment of `xmdb run` or append credentials to arbitrary host files.
- **Project ownership binding**: `xmdb up` / `down` / `env` refuse instances whose recorded owner differs from the acting manifest, so a foreign manifest can no longer stop, remove, reseed, or export the credentials of an unrelated database; `xmdb down --remove` now enumerates the target instances before confirming.
- **RESP parser bounds**: server-supplied bulk/array lengths, nesting depth, and inline line length are bounded, so a hostile Redis/Valkey container reply returns an error instead of panicking.
- Related hardening: `formatEnvValue` escapes `$` and backticks, `SeedDatabase` keeps the pre-restore safety snapshot, and the TUI doctor quick-fix requires a second key press.

### Added
- **MongoDB direct driver**: the data explorer and query views use the MongoDB Go driver instead of shelling out to `mongosh`.
- **CLI/TUI progress bars**: step-by-step progress with per-layer pull bars, pane loading states, and an activity log; `--verbose` shows Docker layers and restore/seed output.
- Selectable group list in the edit-database modal, Quick Create, and a polished, responsive dashboard layout.
- golangci-lint (`.golangci.yml`, `make lint`) and a lint step in CI, replacing the previous vet-only setup. The initial pass cleaned up 219 findings: dead code removed, deprecated APIs replaced (`viewport.LineUp/LineDown` → `ScrollUp/ScrollDown`, `client.IsErrNotFound` → `cerrdefs.IsNotFound`), error wrapping fixed (`%w`), and unchecked `StopContainer`/dump errors now surfaced or explicitly drained.
- Tests for the Docker layer (`internal/container`), previously untested: a fake Docker Engine API over `httptest` drives the real SDK client through endpoint probing order, inspect/status ref selection, volume lookup paths, prefix listing, stdcopy log demux, the CPU/memory stats formulas, and the full hijacked exec streaming path.
- Service-layer tests for backup, clone, provision, restore, and seed behind a fake Docker Engine API, including the concurrent dump→restore pipe flow of streaming clones.
- **ClickHouse provider**: lifecycle, native-protocol readiness, interactive `clickhouse-client` shell, SQL exec/table inspection via `clickhouse-go/v2`, and URL-escaped connection strings. Ships without snapshot/backup for now (no portable dump command in the image) — callers get a clear "does not support" error.
- Refactored MariaDB into a shared MySQL family provider and guarded every per-engine difference (binary names, env prefix, defaults) with `TestMySQLFamilyParameterization` (-192 duplicated lines).
- Split the 643-line `handleNormalKey` and 388-line `updatePowerModalKey` into small per-mode/per-tab handlers (largest new function: 95 lines).
- Typed CLI exit codes: 2 = not found, 3 = conflict, 4 = no daemon, 5 = invalid input. Errors are wrapped with sentinel categories from `internal/apperrors`, so `errors.Is` works across the chain.
- CI runs build/vet/tests on Go 1.25.x and 1.27.x (lint/format once). GoReleaser now also generates Homebrew cask and Scoop manifests; publishing is opt-in via tap tokens.
- Roadmap section in the README.

### Fixed
- `xmdb create` and `xmdb clone` with flags panicked before doing anything (`unable to redefine 'v' shorthand`): the root command's new `--verbose -v` alias collided with the documented `-v` shorthand for `--version` on those commands. Root keeps the long form only, plus a regression test that runs cobra's command-resolution path.
- `xmdb create <bad-name>` now validates the name (and clone's target) **before** pulling images — invalid names fail fast with exit code 5 instead of a cryptic container-create error after a full pull.
- **ClickHouse**: readiness now ensures the app database exists. The official image's entrypoint expands `CLICKHOUSE_DB` unquoted, so xmdb names with dashes never got created and `create` hung at readiness. `table describe`, the TUI schema/ERD loader, and the explorer column list use `system.columns` for ClickHouse (with backslash-escaped literals), and names in queries are escaped correctly.
- `xmdb version` now reports the real build version: goreleaser/Docker builds keep their stamped version, `go install` builds read the module version from the Go build info, and plain source builds fall back to a VCS pseudo-version (commit hash + dirty state) or `dev` instead of a hardcoded `1.0.0`.

## [2.0.0] - 2026-11-24

### Added
- **Live Container Metrics (Info Tab)**: non-blocking CPU %, Memory usage/limit bars, uptime, active connections (PostgreSQL/MySQL/MariaDB/Redis/Valkey), and snapshot counts auto-refreshed on the dashboard.
- **Read-First Data Explorer**: pagination (`,`/`.`, 50 rows/page with total row count), quick `WHERE` / MongoDB JSON filter (`W`), column sort cycling (`o`), and a **Row / JSON Inspector Modal** (`Enter` on any row, with auto-pretty-printed JSON/JSONB and `c` copy).
- **Query Editor Upgrade**: persistent saved queries & snippets (`~/.xmdb/queries.json`, `Ctrl+S` save / `Ctrl+O` picker), lightweight SQL syntax highlighting preview, and one-key `EXPLAIN` / `EXPLAIN (ANALYZE, BUFFERS)` (`E`).
- **TUI Management Modals & Command Palette**:
  - **Snapshots Modal (`S`)**: create, rollback, delete, and clone-from-snapshot inside the dashboard.
  - **Doctor Overlay (`D`)**: inspect runtime, orphan resources, stale states, and port conflicts with one-key quick-fix (`F`).
  - **Edit DB Modal (`E`)**: rename database and/or move group directly in TUI.
  - **Command Palette (`Ctrl+P`)**: searchable action menu for every dashboard workflow.

## [1.7.0] - 2026-11-24

### Added
- **Multi-Model Database Providers**: added full support for **MariaDB** (`mariadb`), **Redis** (`redis`), **Valkey** (`valkey`), and **MongoDB** (`mongodb`) alongside PostgreSQL and MySQL — including native protocol readiness probes, interactive shells (`mariadb`, `redis-cli`, `valkey-cli`, `mongosh`), backups/restores, online logical snapshots, and live/snapshot clones.
- **PostgreSQL Extension Presets & Custom Image Override**: `--preset pgvector|postgis|timescaledb` (and `preset:` in `xmdb.yaml` + TUI create wizard) with automatic `CREATE EXTENSION IF NOT EXISTS ...` on init and reset, plus `--image` override for any custom compatible Docker image.
- **Adaptive TUI Dashboard**:
  - Redis & Valkey display `[3] Keys` (SCAN list with type & TTL + value preview) and `[4] Console` (inline RESP command runner).
  - MongoDB displays `[3] Collections` (collection counts + JSON document preview) and `[4] Query` (inline `mongosh --eval` runner).
  - MariaDB shares full relational ERD, table inspection, and SQL query support.

## [1.6.0] - 2026-11-24

### Added
- **Managed Logical Snapshots & Rollback** (`xmdb snapshot create|list|restore|delete` / alias `snap`): online compressed snapshots stored under `~/.xmdb/snapshots/<db>/`, automatic safety snapshots before `xmdb reset` and `xmdb restore` (retaining last 5 auto-snapshots; skip with `--no-snapshot`), and `xmdb clone --from-snapshot <name-or-id>`.
- **Multi-DB Project Manifest (`xmdb.yaml`)**: `xmdb init [--from-group <group>]`, idempotent `xmdb up [--reseed] [--sync-env]`, and `xmdb down [--remove]` with `<project>_<service>` instance naming and automatic port conflict reassignment.
- **Safe `.env` Sync & Process Runner**: `xmdb env`, `xmdb env sync` (updates only `# xmdb:start ... # xmdb:end` without touching other variables), and `xmdb run [db] -- <cmd>` to inject database environment variables directly into child processes.
- **Database Organizer CLI**: `xmdb rename <old> <new>` (renames state, container, and snapshot directory) and `xmdb move <name> -g <group|global>`.

### Changed
- Refactored `internal/providers` into a capability-based architecture (`Provider`, `SQLProvider`, `SnapshotProvider`) to cleanly decouple lifecycle, SQL access, and snapshot/backup operations ahead of multi-model provider expansion.

## [1.5.0] - 2026-11-23

### Added
- `xmdb doctor` command (`--fix`, `-f`, `--json`) to diagnose container runtime health, orphan containers/volumes, stale database state files, and port conflicts.
- TUI demo video/GIF and bundled example seed data (`examples/seed`).

### Changed
- Polished TUI query editor, ERD mouse/FK interactions, group view, and tab navigation.
- Refactored database provisioning, clone, seed, backup, restore, and reset workflows into `internal/service`.
- Extracted TUI components into `internal/tui` and split `tui_dashboard.go` into focused modules.
