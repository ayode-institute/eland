<!--
© 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
SPDX-License-Identifier: MIT

Licensed under the MIT License. See LICENSE in the repository root.
https://ayode.institute
-->

# eland contributor instructions

Read `README.md`. Eland supervises the Klipspringer instances that hold a Sassaby
live claim. It is deliberately small: it does not author routes itself, dispatch
work, assign agents or models for route steps, restart or kill route processes,
scan run directories, or own the Nyala deferred-delivery queue. It owns the
monitor, one recoverable admission queue for issue authoring and route launches,
and the optional assistant session API for Oribi. An authoring ticket starts
Hartebeest's route author; the accepted route continues as a route ticket under
the same issue. Assistant sessions are observer sessions, not route steps; Eland
owns their configuration, credentials, process, transcript and MCP tools.

## Evidence and refusal

- The registry is the only source of a live claim. Never infer liveness from a
  process tree or a run-directory scan.
- Every conclusion names the row that recorded it. Absence is reported, never
  read as a zero.
- Every action is recorded as an `@interventions` row on the issue leaf.
- A refusal is a first-class result: name the input that was refused and the
  condition it did not meet. Never repair an input silently.

## Every change is measured

`make check` must be green: gofmt, `go vet ./...`, the full test suite and the
build. A test uses no network, no paid inference and no credentials. A new
invariant or conclusion needs a test that fails without it.

## Code retrieval

`.puku.json` selects the curated documentation and source paths for puku. When
puku is available, build or refresh the index (`puku index build` or
`puku index refresh`) and use its code-graph and search commands (`puku query
callers|affected|symbol|references|explain`, `lexical|exact|semantic|hybrid`)
to inspect callers and documentation. Verify cited files before relying on an
answer; puku is a static index, not proof of behaviour.

## Workflow

Every change travels the same five steps: plan, plan review, implement, review,
merge. The normative description is [.agents/workflow.md](.agents/workflow.md);
the state machine is [.agents/machine.json](.agents/machine.json); this
repository's layout, commands and prerequisites are
[.agents/repository.md](.agents/repository.md).

Optional board automation is project-owned under
[.agents/board/](.agents/board/); it is disabled unless `transition-map.json`
sets `enabled: true`.

- A plan names its files, its proof and its non-goals. A plan that cannot name
  its proof is refused.
- `make check` green is the floor, not the proof: a behaviour change needs a test
  that fails without it.
- A review verdict is `approve`, `request_changes` or `blocked`, bound to a
  commit. A green check proves no behaviour.
- Only a reviewed, approved commit is merged to `main`. Never force-push `main`.
- The only terminal state is `closed`; `disposition` is the holding state. `merged` is a
  step, never a terminal. The `route-planner` role is repository-owned and never
  acts in a step.

## Identity

`git` and `gh` act as the operator who invoked them. Never commit or write a
username, token, email, account identifier or private citation into the
repository, a commit message, or a pull request.

## Reading order

1. `README.md`.
2. `.agents/repository.md` — this repository's layout, commands and
   prerequisites.
3. `.agents/workflow.md`, then `.agents/machine.json`, then the role you are
   acting in.
