<!--
© 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
SPDX-License-Identifier: MIT

Licensed under the MIT License. See LICENSE in the repository root.
https://ayode.institute
-->

# This repository

Eland supervises the Klipspringer instances that hold a Sassaby live claim. It
watches their local state snapshots, wakes a live but stalled instance through
Hartebeest's `steer`, and writes every action to the issue leaf as
`@interventions`. It also owns one recoverable admission queue for issue
authoring and route launches, and the daemon-owned watchdog that recovers
transient infrastructure stops in place.

Eland is deliberately small. It does not author routes itself, dispatch work,
assign agents or models, restart or kill processes, scan run directories, or own
the Nyala deferred-delivery queue. An authoring ticket starts Hartebeest's route
author; the accepted route continues as a route ticket under the same issue.

## Layout

| Path | What lives there |
|---|---|
| `cmd/eland` | the command surface and host startup |
| `internal/eland` | the monitor, registry reader, launch queue, Hartebeest controller and MCP surface |
| `internal/eland/queue.go` | the recoverable launch queue and its persisted rows |
| `internal/eland/monitor.go` | liveness and supervision decisions |
| `internal/eland/hartebeest.go` | Hartebeest plan, run, resume, stop and adoption |
| `internal/eland/auto_resume.go` | the daemon watchdog for bounded recovery of transient infrastructure stops |
| `bin/` | built binaries (ignored) |

## Commands

| Command | What it proves |
|---|---|
| `make check` | `gofmt`, `go vet ./...`, the test suite and the build |
| `make test` | the test suite alone |
| `make build` | the binary builds at `bin/eland` |
| `make fmt` | the Go source is formatted |

## Environment

Go 1.27. Tests use no network, no paid inference and no credentials. A test that
needs a registry or a mount constructs a temporary fixture.

## Invariants

- The registry is the only source of a live claim; Eland never guesses an
  instance is alive from a process tree or a run-directory scan.
- A decision names the row it came from; absence is reported, never read as a
  zero.
- Eland takes no action it did not record as an `@interventions` row.
- Eland does not author routes itself, dispatch work, assign agents or models,
  or own the Nyala deferred-delivery queue. An authoring ticket starts Hartebeest's
  route author; an accepted route continues as a route ticket under the same issue.
- A refusal is a first-class result: name the input that was refused.
- Eland stays generic to every antelope consumer: no consumer-specific
  repository, path, issue, machine-state or evidence names in code, tests,
  fixtures or docs; project context comes through configuration and request data.
- Watchdogs and recovery run in the Eland daemon, headless and independent of any
  operator OpenCode client. An OpenCode monitor client may receive optional
  best-effort notifications while running, but never drives or gates recovery.

## Code search

`.puku.json` configures the curated documentation and source paths used by
puku's semantic and hybrid search. When puku is available, use
`puku query callers|affected|symbol|references|explain` for code-graph
questions and `puku query lexical|exact|semantic|hybrid` for text evidence; the
index must exist (`puku index build` or `puku index refresh`). Puku is a static
index: verify cited files and never treat an unavailable or stale index as
coverage.
