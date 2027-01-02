# Eland

Eland supervises the Klipspringer instances that currently hold a Sassaby live
claim. It watches their local state snapshots on a repeating timer, wakes a live
but stalled instance through Hartebeest's established `steer` path, pauses or
resumes live steps through Hartebeest, collects each live instance's component
status through Hartebeest, Klipspringer and Blesbok, and writes its supervision
actions to the issue leaf as `@interventions`.

Eland is deliberately small. It does not author routes itself, dispatch work,
assign agents or models for route steps, scan run directories for instances, or
own the Nyala deferred-delivery queue. It stops only the steps Hartebeest runs
and the Hartebeest runs it was told to supervise. It owns one recoverable
admission queue for issue authoring and route launches, described below; it is
Eland's own state, not a Nyala work queue. An authoring ticket starts
Hartebeest's route author; an accepted route is continued as a route ticket under
the same issue.

Eland also owns the optional **assistant sessions** requested by Oribi. That is
a deliberate, narrow exception to "no Klipspringer launch": an assistant is an
observer session attached to an answerable ticket, not a route step, so Eland
owns its configuration, credentials, process, transcript and API rather than
letting the reader launch Klipspringer itself.

![A common eland young bull in Etosha National Park, Namibia](https://upload.wikimedia.org/wikipedia/commons/thumb/3/31/Taurotragus_oryx_-_young_bull_-_Etosha_2015.jpg/960px-Taurotragus_oryx_-_young_bull_-_Etosha_2015.jpg)

*A common eland (Taurotragus oryx) young bull in Etosha National Park, Namibia; the common eland is the second-largest antelope in the world, after the giant eland. Photograph: Yathin S Krishnappa, CC BY-SA 4.0, via [Wikimedia Commons](https://commons.wikimedia.org/wiki/File:Taurotragus_oryx_-_young_bull_-_Etosha_2015.jpg).*

## Inputs: the Sassaby root and the storage root

```sh
eland --sassaby-root "$HOME/sassaby/registry" --storage-root "$HOME/eland"
```

`--storage-root` is optional and defaults to `~/eland`. It names the fleet
storage tree that holds each issue's local `state/` directory:

```text
<storage-root>/<project>/<issue>/state/
    ├── liveness.json      Blesbok's current liveness snapshot
    ├── supervision.json   Klipspringer's current process snapshot
    ├── workflow.json      Hartebeest's version-2 workflow snapshot (strict v=2, state, run, stateKind, status)
    ├── lease.json         Hartebeest's route lease snapshot (state, leaseId, keys, expiry, pending blockers/ticket)
    └── …                  ready/launch/config/opencode.db
```

The Sassaby root still supplies the live claims, the ready rows and Eland's own
action log:

```text
<sassaby-root>/_live/
    └── <project>-<8 digits>              worker claim
    └── <project>-<8 digits>-observer-…   observer claim
             │
             └── symlink → <sassaby-root>/<project>/<dd>/<dd>/<dd>/<dd>/<project>-<8 digits>
                              │
                              ├── @session       identity, readyFile and optional storage refs
                              ├── @liveness      legacy liveness rows (old leaves only)
                              ├── @supervision   legacy process rows (old leaves only)
                              ├── @interventions Eland's action log
                              ├── @attempts      Eland's current-attempt projection
                              ├── @issue         Eland's issue title and description metadata
                              ├── @control       Klipspringer pause/resume control rows
                              ├── @state         Hartebeest route transition history
                              └── @pointer       umbrella coverage pointer when applicable
```

For each entry in `_live`, Eland:

1. resolves the symlink to the issue leaf;
2. selects the newest `@session` ready row whose `liveKey` equals the link name;
3. resolves the local state directory from `@session.storage.stateDir` when that
   ready row has one, otherwise from
   `<storage-root>/<project>/<issue>/state`;
4. reads `liveness.json` and `supervision.json` into the existing liveness and
   supervision row shapes;
5. decides whether the instance is healthy, paused, stalled, dead, or unobservable;
6. for a `stalled` instance that is not freshly reported dead, runs:

   ```sh
   hartebeest steer --ready-file <@session.readyFile> --text "<wake>"
   ```

7. appends an `@interventions` row to the same leaf.

The monitor performs no run-tree scan, process-tree search, or ready-file
discovery; it discovers Klipspringer instances only from `_live`. (Hartebeest
adoption separately scans `/proc`.) The leaf is self-sufficient because the
`@session` ready row records the absolute `readyFile` the launcher supplied.

## Pending-launch queue

`--launch-queue` enables Eland's admission queue for Hartebeest launches and
resumes. The queue is **in-memory** while Eland runs and **recovered from
Sassaby** on startup: every change is appended to the collection

```text
<sassaby-root>/_index/@pendingLeases
```

and a restart replays the newest row per ticket. There is no local queue
document, and this is not the Nyala work queue.

The collection is a **live** admission table. When a ticket becomes
`status: terminal`, Eland moves that ticket's full transition history to

```text
<storageRoot>/<project>/<issue>/logs/leases.jsonl
```

and deletes the ticket's rows from `@pendingLeases` through the Sassaby control
socket. An unfinished ticket (`queued`, `running` or `suspended`) that has not
been settled or superseded remains active and visible; it is not silently
deleted. Transfers are retried until they succeed, and a restart recovers only
the live rows (settled history is already in the issue log).

The transfer needs the mount's control socket. When Eland starts the mount it
passes `--control-socket`, defaulting to
`<storageRoot>/.sassaby/control.sock`; an externally managed mount must set
`mount.controlSocket` explicitly. Without a socket the queue still runs and
terminal rows stay in the live table, with a logged warning.

A ticket is durable:

```json
{
  "version": 2,
  "ticket": 1842,
  "idempotencyKey": "run:/home/.../logs/20261218T044304Z-184db1b7c2b27d55:resume:4",
  "kind": "run",
  "path": "/home/.../8591/logs/20261218T170123Z-bd83f75761db498f",
  "issue": "ayode-institute/codermerlin.academy-backend#8591",
  "priority": 0,
  "requiredResources": ["build:global"],
  "status": "queued",
  "action": "enqueue",
  "requestedAt": "2026-12-18T18:00:00Z",
  "attempts": 0,
  "blockers": []
}
```

An **authoring ticket** uses the same envelope with `"kind": "author"` and an
`author` object:

```json
{
  "version": 2,
  "ticket": 1843,
  "idempotencyKey": "author:/home/.../checkout:prompt:...",
  "kind": "author",
  "path": "/home/.../checkout",
  "issue": "ayode-institute/example-repository#42",
  "author": {
    "issue": "ayode-institute/example-repository#42",
    "title": "Example issue title",
    "description": "Example issue description",
    "promptFile": "/home/.../prompt.md",
    "cwd": "/home/.../checkout",
    "config": ".agents/hartebeest.json",
    "machine": ".agents/state-machines/repository-change.json",
    "stateRoot": "/home/.../state",
    "providerId": "modelrouter",
    "report": "/home/.../model-validation.json",
    "maxDuration": "2h"
  },
  "status": "queued",
  "action": "enqueue",
  "requestedAt": "2026-12-21T00:00:00Z",
  "attempts": 0,
  "blockers": []
}
```

The scheduler launches `hartebeest plan` for this ticket and marks it
`status: running`. An accepted route closes the authoring ticket with
`outcome: delivered` and creates a `route` ticket for the same route in one
transition, so the ordinary route path continues without a second admission
request. A refused route suspends the ticket with `reason: decision` and creates
no route ticket. The optional issue `title` and `description` are carried on the
authoring ticket, copied to the accepted route ticket, and written once to the
issue leaf's `@issue` collection for readers.

### Status, state and terminality

A ticket has one `status`: `queued`, `running`, `suspended` or `terminal`.
`queued`, `running` and `suspended` are unfinished; only `terminal` ends a
ticket. `state` names the machine state the ticket is in, and `stateKind` is the
machine's declared kind of that state: `work`, `holding` or `terminal`. The two
are independent of `status`: a question refusal can leave a ticket suspended at
a state whose `stateKind` is `terminal`, and it is still suspended and
resumable. Eland classifies by `status`; it never infers terminality from a
state name or a state kind.

A suspension is a nested object, never a state:

```json
{
  "status": "suspended",
  "state": "closed",
  "stateKind": "terminal",
  "suspension": {
    "reason": "question",
    "since": "2026-12-18T18:00:00Z",
    "question": "Deliver with the failing check?",
    "finding": "the acceptance check failed",
    "decisionRef": "/home/.../state/question.json"
  }
}
```

The reasons are `question`, `decision`, `failure`, `lease`, `dependency`,
`completion`, `idle-timeout` and `max-duration`. A lease suspension carries
`lease.pending`, `lease.heldBy`, `lease.expiresAt` and `lease.retryCount`; a
dependency suspension carries `dependency.dependsOn` and
`dependency.wakeWhen`. A `question`, `decision` or `completion` suspension
waits for an authorised decision; a `failure` suspension waits for an operator
unless its Hartebeest stop is a transient infrastructure failure, which the
daemon watchdog may auto-resume; `idle-timeout` and `max-duration` are
structured watchdog stops (semantic progress timeout / route hard deadline)
that remain suspended until an operator acts; a `lease` or `dependency`
suspension is resumed by the queue when the condition clears.

### Daemon-owned transient recovery

The launch scheduler runs the recovery watchdog inside the Eland daemon, on its
normal launch interval; it does not depend on an operator client or session. For
a suspended run/route ticket with `reason: failure`, the watchdog reads the newest
significant Hartebeest journal row for the run. When the stop classification is
`infrastructure` and the ticket has a bounded auto-resume budget for that
`state/step` anchor, the watchdog requeues the same ticket in place as a resume
(no decision file) and records `action: auto-resume`, `autoResumeAttempts` and
`autoResumeAnchor`. A work-classified stop, missing journal, authoring ticket,
or an ordinary operator decision is never auto-resumed.

The default budget is three automatic resumes per state/step with backoff base
`--auto-resume-backoff` (default 15 s), multiplied by four per attempt (15 s,
60 s, 240 s). When the budget is spent the ticket stays suspended and one
`action: auto-resume-exhausted` row records the exhaustion; a manual resume
starts a fresh budget. The queue rows and MCP status are authoritative. An
operator monitor may observe them, and the daemon may send best-effort
notifications to an optional monitor client when it is running, but no client
availability is required for recovery or durable state.

A terminal is a nested object too:

```json
{
  "status": "terminal",
  "state": "closed",
  "stateKind": "terminal",
  "terminal": {
    "outcome": "cancelled",
    "delivered": false,
    "authorizedBy": "human:operator",
    "reason": "the scope was withdrawn",
    "decidedAt": "2026-12-18T20:00:00Z"
  }
}
```

The outcomes are `delivered`, `superseded`, `withdrawn`, `duplicate`,
`not-reproducible`, `rejected` and `cancelled`. Only `delivered` means the goal
was achieved; every other outcome requires an authorised `human:` or `policy:`
decision. A ticket cancelled before it ever entered a route records
`state: closed`, `stateKind: terminal` and `outcome: cancelled`. There is no
`completed` or `abandoned` ticket state.

Admission is issue-scoped: while one ticket for an issue is unfinished, a
request through another path returns that ticket rather than adding a second
one. An explicit `newAttempt` (or `reopen`) supersedes the unfinished ticket in
the same transition, appending a terminal row with `outcome: superseded`. An
issue whose leaf records a terminal status is not launchable without that
explicit re-open.

### The current-attempt projection

The admission log answers "what is the queue doing?" across every issue. A
reader that holds one issue's leaf — Oribi, or `oribi show` — also needs to know
which ticket is that issue's *current attempt*, and that is a different question
from "what was the last step the issue completed". Eland publishes the answer as

```text
<sassaby-root>/<project>/<dd>/<dd>/<dd>/<dd>/<project>-<8 digits>/@attempts
```

Issue `title` and `description` are issue-level metadata rather than attempt
state, so Eland keeps them in a separate leaf collection:

```text
<sassaby-root>/<project>/<dd>/<dd>/<dd>/<dd>/<project>-<8 digits>/@issue
```

Each `@issue` row carries `version`, `issue`, optional `title` and
`description`, and `ts`; the newest row wins. Eland writes it when supplied
metadata changes and the leaf exists, including after an authoring ticket is
accepted as a route.

The attempt projection is an append-only collection on the leaf:

```text
<sassaby-root>/<project>/<dd>/<dd>/<dd>/<dd>/<project>-<8 digits>/@attempts
```

Each row is a full snapshot of the issue's current attempt, and the newest row
wins:

```json
{
  "version": 2,
  "issue": "ayode-institute/example-repository#42",
  "ticket": 1843,
  "kind": "run",
  "status": "running",
  "state": "implemented",
  "stateKind": "work",
  "requestedAt": "2026-12-21T00:00:00Z",
  "ts": "2026-12-21T00:02:31Z"
}
```

Eland writes a row on enqueue and on every transition of the current ticket:
claim, start, state change, suspension, terminal, cancellation, and the
acceptance that turns an authoring ticket into a route ticket. A suspension row
carries the same nested `suspension`, and a terminal row the same nested
`terminal`, so a reader can display why the attempt stopped without reading the
full queue row. A transition that does not change the ticket, kind, status,
state or nested record writes nothing. When an explicit new attempt supersedes
an old ticket, the new ticket is the projection from that moment; the superseded
ticket's row remains as history. A covered issue writes the projection on its
umbrella's leaf, because that is the leaf a reader follows `@pointer` to.

The projection is deliberately separate from the leaf's `@state` history: a
reader uses `@attempts` for the current attempt and `@state` for the last
completed step, so a new ticket is never masked by the previous attempt's
terminal record.

Issue identity is canonical: `IssueID` compares owner, registry project and
number, while the canonical display spelling is taken from the leaf's writer
records (dots in a repository name are reduced to hyphens only for the leaf
path, never for identity). Admission normalizes a project-equivalent issue
spelling to that canonical spelling before writing a queue row, attempt
projection or issue metadata. The reader resolves one canonical current state
from the leaf snapshot, the newest active queue ticket and the current attempt
by their writer timestamps (attempt > queue > snapshot only on a tie); the
losing snapshot is retained only as `previousWorkflow` history and can never
drive status, questions or decision actions. There is no second legacy
precedence path. It is a convenience for readers, not the durable queue:
`_index/@pendingLeases` remains the recoverable admission log. A leaf that does
not exist yet is skipped without a projection attempt or log line, and is
written on a later pass once the launcher creates it; any other failed
projection write is logged, and the next transition retries it. A restart
re-projects every recovered ticket whose leaf exists on its first pass. A
registry that is not a Sassaby mount has no append selector, so the `@attempts`
and `@issue` projections are disabled there rather than writing literal
`@attempts[_count]` or `@issue[_count]` files nothing would read; Eland says so
in its log.

### Per-project board handlers

`projects` in the registry configuration lists checkout roots whose
`.agents/board/` the host may run. When `queue.ensure` is true, Eland composes
each root's enabled `transition-handlers.json` into
`<storageRoot>/.build/queue-handlers.json` and starts Nyala with that one
registry. The worker is also given the Sassaby control socket resolved by
`RegistryControlSocket` (`mount.controlSocket`, or
`<storageRoot>/.sassaby/control.sock` when `mount.ensure` is true) through
`--sassaby-socket`, because Nyala's transactional queue writes require it; a
`queue.ensure` configuration with no resolvable socket is refused. A project
whose `transition-map.json` sets `enabled: false` is skipped; duplicate kinds
are refused; a relative handler `program` resolves against the project root.
The project's `enqueue-transition.sh` is the per-route hook; the route's frozen
announcement selects it.

An entry admitted with `dependsOn` is suspended with `reason: dependency` and is
not started. It carries the dependency reference and the terminal condition that
wakes it (`wakeWhen`, default `terminal`, or one terminal outcome). Before
suspending on a canonical-issue dependency that has no active or runnable
producer ticket (no queue ticket and no recorded workflow snapshot), Eland
auto-enqueues a producer authoring ticket from the request's
`dependency_producer` template (or a route/run producer for an absolute path
dependency). If no template is supplied for a missing issue producer, admission
is refused with a named missing-producer error instead of parking forever. The
scheduler evaluates the dependency on each scan and on terminal transitions,
never continuously: a dependency that reaches a terminal the wait accepts
requeues the entry; one that closes with a different outcome suspends the entry
with `reason: decision` and names both outcomes. A dependency with no recorded
workflow record stays parked; Eland never infers a status it did not read.
`depend_queue_entry` attaches the same dependency wait to an existing unfinished
ticket without changing its ticket identity or state. A queued or suspended
ticket becomes dependency-suspended; a ticket with a live Hartebeest process
must be stopped first, and a dead recorded PID is cleared. An optional
`dependency_producer` authoring template is persisted on the waiting ticket and
reused after restart. On every scan the scheduler reconciles dependency-suspended
tickets: when a canonical issue has no queue ticket and no recorded workflow
snapshot, Eland auto-enqueues a missing producer from that persisted template if
one exists; otherwise it records `missingProducer: true` and
`missingProducerReason` on the dependency suspension without inventing route
configuration or changing the wait. The flag clears on a later pass once a
producer queue ticket or workflow snapshot appears. When the dependency
reaches its wake condition the scheduler requeues the ticket, and a route or run
resumes from its journal on the normal claim path.

A lease suspension is resumed by the queue once its pending keys are free, as
long as no live Hartebeest process owns the ticket.

When Hartebeest reports a
Kudu queue ticket, the suspension and lease-pending view also carry its
`ticketId`, FIFO `position`, `waitersAhead` count and `ticketExpiresAt`; readers
show those recorded fields alongside blockers and never infer a missing one. A question, decision,
failure or completion suspension waits for an authorised decision and is never
claimed, never auto-closed.

Every managed or adopted Hartebeest run records the resolved versions of its
Hartebeest binary and the `--blesbok`/`--klipspringer` binaries it was launched
with (read from `debug/buildinfo` on the executable paths in its command line).
`list_state` exposes them as `runtimeVersions`, and the scheduler copies the
same object onto the ticket row; a live or adopted run updates its ticket when
the versions become known or differ. A ticket may be relaunched in place on the
current binaries through `migrate_queue_entry` when it is suspended on
`failure`, `idle-timeout` or `max-duration`, or when its recorded Hartebeest
process has already exited at a step boundary. Migration never signals a live
process and preserves the ticket identity, run directory, journal, frozen
machine digest, decisions and evidence; it requeues the ticket so the scheduler
resumes the existing route/run, records `runtimeMigration` (with the previous
versions), and clears the old `runtimeVersions` until the new attempt reports
them. Authoring tickets, queued tickets, live processes, pending decision
escalations, and tickets parked on a lease or dependency are refused.

Legacy orphan cleanup uses `cleanup_orphans` to find Klipspringer `run` trees
whose launcher parent is gone (reparented to PID 1), verifying the ready file's
recorded supervisor identity when a ready file exists and otherwise the identity
captured from `/proc`. The first pass is read-only (`apply: false`); applying
re-verifies the recorded identity, dead-parent state and exact `--run-config`
path before SIGTERM to the supervisor root, which contains its owned guardian
and child tree. `force: true` escalates to SIGKILL only for identities that
still match; a recycled PID or replacement process is left untouched.

`cancel_queue_entry` requires `actor` (`human:<identity>` or `policy:<name>`)
and `reason`; without them the cancel is refused. Cancellation writes
`status: terminal` with `outcome: cancelled` and the authorised decision; an
agent proposes a cancellation through a `decision` suspension instead. Eland
reads the writer's version-2 `state/workflow.json` when a run exits and records
the queue entry from that record. A missing or unreadable record suspends the
ticket with `reason: failure`; it never marks it done. A terminal route settles
the issue's other unfinished tickets in the same transition with
`outcome: superseded`. Settlement appends new rows; it never rewrites the log.

The scheduler starts the **highest-priority eligible** entry, oldest first among
equal priorities, not simply the head: an entry waiting on `build:global` does
not idle an unrelated route whose stack lease is free. An authoring ticket
requires no build or stack lease. A route
uses the spans that open at its entry state; a run uses the writer's current
`lease.json` snapshot when it exists, otherwise the union of its non-merge
spans. `merge:development` is never reserved by admission. Kudu
remains authoritative and the queue is advisory: a client outside Eland can take
a resource after the check, and Hartebeest's lease-pending retry is the backstop.

An explicit new attempt admitted under a new request key supersedes the issue's
unfinished tickets. The scheduler recognizes the current attempt by the later
of the ticket's request time and its latest claim or requeue time. A Hartebeest
process that started before that boundary is neither adopted as the ticket's
run nor read as its result. Claiming refreshes the boundary, as do a decision
resume, a lease re-acquire, a dependency wake and a start-failure retry, so a
previous exit cannot settle the requeued ticket. A workflow snapshot belongs
only to the ticket whose run wrote it: authoring tickets never read a route
workflow snapshot from the issue leaf, and a route/run snapshot whose run
identity differs from the ticket's run directory, or whose timestamp or
suspension predates the attempt boundary, is ignored as history. A missing or
stale snapshot leaves a live ticket running; on exit it suspends with
`reason: failure` rather than inheriting a superseded route's suspension. A
recovered ticket still adopts or settles against its own run; an adopted run
carries no start time, and an old row without `lastAttemptAt` keeps its
request-time boundary.

An authorised decision is carried by `decision_file` (absolute) on a resume. An
`enqueue_run` request naming it (or a queued `start_instance`) resumes the
suspended ticket in place, and the scheduler passes it to `hartebeest resume
--decision-file`; a direct `start_instance` for a run passes it straight through.
The caller need not repeat the original `operation` suffix: after exact-key
matching, a decision request without an explicit new attempt resumes the newest
suspended ticket of the same kind and path, restricted to the same issue when
both name one. The row keeps its original idempotency key and decision reference
so a restart loses neither. As with exact-key resume, this selection can resume
a dependency or lease suspension as well as a decision suspension.

A question suspension is answered through `answer_queue_entry`, not by hand. The
tool reads the versioned `escalation.json` at the suspension's `decisionRef`,
takes the question and `correlationId` from that record, writes the decision
Hartebeest accepts under the issue's `decisions/` directory, and requeues the
ticket with that file. The record is written atomically and the ticket row keeps
its path. A supplied correlation that differs from the escalation is refused, as
is an answer to a lease, dependency, completion or failure suspension; only a
human decision (`question`, or a `decision` that names an escalation) is
answerable. `answer` and `revise` need the answer, `repair` needs a reason, and
`disposition` needs a non-delivery outcome plus `authorized_by`, `reason` and
`decided_at`.

A bare decision suspension (no `decisionRef` escalation) is acted on through
`decide_queue_entry`, never by hand. `accept` records an `authorize` decision for
`route-cycle-budget`; `abandon` records an authorised non-delivery `disposition`;
`cut` writes the new route instructions into the issue's `prompts/` directory,
derives the authoring inputs from the current run's `planning.json`, and admits
a new authoring ticket with `newAttempt`, superseding the current ticket. All
three require `authorized_by` (`human:<identity>` or `policy:<name>`), `reason`
and an optional `decided_at`.

```sh
eland --launch-queue \
  --lease-store-root "$HOME/sassaby/registry/fleet" \
  --launch-interval 10s
```

`--launch-interval` (default 10s) controls the Kudu/queue pass.
`--launch-max-attempts` (default 5) and `--launch-retry-backoff` (default 30s)
bound start retries. A denied launch is retried; a start that spends its attempt
budget is suspended with `reason: failure`. A live Hartebeest process is never
started twice: on restart the recorded pid is checked and a live process is
adopted rather than relaunched.

## Server limits

`--server-limits` names an optional host limits file, defaulting to
`$HOME/.config/server-limits.json` (exception to the XDG config convention: it
uses `os.UserHomeDir()` only and ignores `$XDG_CONFIG_HOME`). An absent file (or an empty flag) disables
all limits and preserves the default unbounded behaviour. A present file is
validated strictly (`version` must be 1, unknown fields and trailing content are
refused except legacy `goCheck` and `shell` objects, which are accepted raw and
ignored, sizes must be positive byte sizes such as `5G` or `512MB`, and numeric
caps must be positive); a malformed existing file fails closed and Eland
refuses to start rather than running without the configured limits.
`host.cgroup` also accepts `cpuQuotaPercent`/`tasksMax`, but only its three
memory limits are applied to the host slice.

```json
{
  "version": 1,
  "host": {
    "cgroup": {"memoryHigh": "40G", "memoryMax": "48G", "memorySwapMax": "8G"},
    "minAvailableMemory": "12G"
  },
  "workloadCGroups": {
    "default": {"memoryHigh": "5G", "memoryMax": "7G", "memorySwapMax": "1G", "cpuQuotaPercent": 400, "tasksMax": 512},
    "builder": {"memoryHigh": "8G", "memoryMax": "12G", "memorySwapMax": "2G", "cpuQuotaPercent": 400, "tasksMax": 512}
  },
  "concurrency": {
    "maxActiveRoutes": 8,
    "limitGroups": {
      "compute": {"maxActive": 4},
      "standard": {"maxActive": 8}
    }
  }
}
```

When `workloadCGroups` profiles are configured, every Hartebeest `plan`, `run`
and `resume` launch is wrapped as a transient user scope:

```sh
systemd-run --user --scope --quiet --unit=eland-hartebeest-<...> \
  --property=MemoryHigh=<...> --property=MemoryMax=<...> \
  --property=MemorySwapMax=<...> --property=CPUQuota=<N>% --property=TasksMax=<N> \
  -- <hartebeest-binary> <existing arguments...>
```

`systemd-run --scope` executes the command in place, so the tracked Hartebeest
PID remains the actual process and stdout/stderr, working directory, environment
and arguments are preserved. The unit name is sanitized and made unique per
launch. If step limits are configured but `systemd-run` cannot be found or
started, the launch is refused with a clear error instead of silently bypassing
the limits. The profile is selected by the machine state's declared
`workloadCGroup` (read from the current workflow snapshot or, before a snapshot
exists, from the accepted route step); plan launches use the `default` profile.
The profile keys are opaque names defined by `workloadCGroups`; state names are
never prefix-matched. A launch whose declared profile is not configured fails
closed and is refused.

When `host.cgroup` has memory limits (`memoryHigh`, `memoryMax`, `memorySwapMax`),
Eland applies them automatically at startup without a wrapper script. Eland
re-execs itself via `systemd-run --user --scope --slice=eland.slice` with those
memory properties, preserving its PID and working directory, then applies the same
limits to the shared user slice with `systemctl --user set-property eland.slice`
and places every per-route Hartebeest scope in `--slice=eland.slice`. The slice
limit therefore aggregates the Eland daemon and every route/step scope while each
route retains its own selected `workloadCGroups` profile limits. A runtime-owned
`ELAND_HOST_SCOPE_ACTIVE=1` marker prevents recursive re-exec. If `host.cgroup`
is configured but `systemd-run` or slice configuration is unavailable, Eland
fails startup closed. No startup wrapper script is required.

`get_server_limits` also reports live `cgroupUsage` sampled from cgroup v2:
`memory.current`/`memory.peak`, `memory.swap.current`/`memory.swap.peak`,
`pids.current`/`pids.peak` and `cpu.stat` `usage_usec` for the host `eland.slice`
and for each workload profile aggregate. High-water marks combine kernel peak
files where they represent the sampled group (the host slice and single-scope
profiles) with the highest observed aggregate sample for multi-scope profiles;
CPU peak is the highest observed CPU percent rate since sampling began.
Active scopes under the slice are matched to a configured profile by their
`memory.high`, `memory.max`, `memory.swap.max`, `cpu.max` quota and `pids.max`
limits; scopes matching multiple profiles are assigned to the most specific
profile with lexical tie-breaking. CPU percent is the percent of one core
derived from successive samples (absent until two samples exist), and an
unavailable sampler states its reason instead of reporting zero.

The launch scheduler enforces `concurrency.maxActiveRoutes` by counting running
tickets (running status or a live PID) before claiming the next queued entry.
It also enforces each configured `concurrency.limitGroups.<name>.maxActive` by
counting active tickets whose state declares that `concurrencyLimitGroup`. Over-cap
work stays queued rather than being suspended, with a visible `deferredReason`
on its queue row, and is claimed automatically on the next reconciliation once
capacity frees. A declared group missing from the configuration is deferred fail
closed with a visible `deferredReason`.

While host `MemAvailable` (read from `/proc/meminfo`) is below
`host.minAvailableMemory`, new tickets are not claimed: they stay queued with a
visible `deferredReason` and are claimed automatically once memory recovers. An
unreadable or malformed meminfo reading also defers admission rather than
bypassing the threshold. Memory pressure admission uses `MemAvailable` only and
does not depend on global memory PSI.

## Event notifications

When the launch queue is enabled, Eland writes best-effort JSON event packets
under `<storage-root>/daemon-notification/<event-id>.json` (or the directory
named by `--notification-dir`) on meaningful queue transitions:

- `issue.completed` when a route/run ticket reaches terminal status (author
  tickets and superseded settlements are excluded);
- `issue.human_attention` for `question`, `decision` and `completion`
  suspensions;
- `issue.agent_attention` for `failure` suspensions;
- `issue.blocked` for `lease` and `dependency` suspensions;
- `issue.resumed` when a suspended ticket is requeued or resumed;
- a suspension whose `since` predates the current ticket attempt is inherited
  history and emits no notification;
- `dispatcher.session_designated` as a bootstrap event when a new session is
  designated (or an explicit `force_bootstrap` is requested), pointing the
  session at its dispatcher role instructions.

Packets are written temp-file-to-rename with mode `0600` under a `0700`
directory. This is not a Sassaby collection and not a durable history: repeated
lease renewals and position-only refreshes write nothing, and `eland-notify`
deletes a packet after successful delivery.

The dispatcher role is an operator-owned package under
`~/.config/eland/agent-dispatcher/` (resolved through `os.UserConfigDir()`):

```text
~/.config/eland/agent-dispatcher/
  config.json
  instructions.md
```

`config.json` declares the explicit marker rather than relying on the directory
or role name:

```json
{
  "version": 1,
  "role": "agent-dispatcher",
  "specialAgent": "dispatcher",
  "instructions": "instructions.md"
}
```

`instructions.md` is the single instruction document for the reactive
dispatcher session; it does not use the state-machine `preconditions.md`,
`postconditions.md`, `invariants.md` or entry/exit schema set. The designation
tool validates the package before writing anything; the instruction path must
be a clean relative path to a non-empty regular file inside the role directory.

A human designates the OpenCode session through the Eland MCP tool
`designate_opencode_session`, which writes
`~/.config/eland/opencode/config.json` atomically:

```json
{
  "version": 1,
  "enabled": true,
  "sessionId": "ses_…",
  "serverUrl": "http://127.0.0.1:49374",
  "passwordFile": "/home/operator/.config/opencode/service.json",
  "updatedAt": "2026-12-29T16:00:00Z"
}
```

On the first designation or a changed session id (or enabled state), the
designation tool clears pending packets for the old session, updates
`updatedAt`, and publishes one `dispatcher.session_designated` bootstrap event
with `occurredAt` not earlier than the new designation. Re-designating the same
session preserves `updatedAt`, leaves pending packets in place, and emits no
new bootstrap unless `force_bootstrap` is true. The bootstrap event carries the
role name, `specialAgent` marker, and absolute `instructionsPath` (plus refs)
so the session can read its instructions without depending on a repository
checkout.

`eland-notify` watches the notification directory, loads that config (and
reloads when it changes), sends each JSON packet to the OpenCode session's
`POST /api/session/{sessionId}/synthetic` endpoint using Basic auth from
`passwordFile`, removes the packet after a 2xx response, drops packets older
than the designation or `--max-age` (default 1h), and retries transient
failures without blocking the daemon. When the launch queue and notification
directory are enabled, the Eland daemon starts `eland-notify` itself (default
sibling `eland-notify` beside the `eland` binary, override with
`--notify-binary`), records its pid under `<storage-root>/notify/`, adopts an
already-running relay, and reasserts it on every monitor scan. Eland strips
inherited `OPENCODE_*` environment markers from its process and never uses
`OPENCODE_SESSION_ID` to choose the recipient.

The relay can also be run standalone for diagnosis:

```sh
./bin/eland-notify \
  --notification-dir "$HOME/eland/daemon-notification" \
  --config "$HOME/.config/eland/opencode/config.json"
```

## Scheduled jobs

Eland can run operator-defined jobs on a crontab schedule. The configuration
lives at `~/.config/eland/jobs/config.json` (honoring `$XDG_CONFIG_HOME`), and
may be overridden with `--jobs-config`; an empty path disables scheduled jobs.
An absent file means zero jobs.

```json
{
  "version": 1,
  "jobs": {
    "logPath": "/home/operator/eland/logs/jobs.jsonl",
    "jobs": [
      {
        "name": "example job",
        "schedule": "*/5 * * * *",
        "executable": "/home/operator/bin/example-job.sh",
        "arguments": ["--at", "${utcTimestamp}"],
        "logPath": "/home/operator/eland/logs/example-${utcTimestamp}.log"
      }
    ]
  }
}
```

The `jobs` node is an object with a required `logPath` and a `jobs` array that
may contain any number of entries, including none:

- `jobs.logPath` — a clean absolute path to a JSONL lifecycle log. Eland appends
  one JSON row when each job starts and one when it completes; completion rows
  include `exitCode` (and `pid`, plus `error` when non-zero). Each row also
  carries `event` (`started` or `completed`), `time`, `jobId`, `executionId`,
  `schedule`, `executable`, `arguments`, the expanded job `logPath`, and the
  execution's `stdoutPath` and `stderrPath` sidecars.
- `jobs.jobs[].name` — the human-readable job name shown by readers such as
  Oribi; required and trimmed;
- `jobs.jobs[].schedule` — a standard five-field crontab expression
  (`minute hour day-of-month month day-of-week`), supporting `*`, comma lists,
  inclusive ranges, steps and month/weekday names;
- `jobs.jobs[].executable` — a clean absolute path to an executable regular
  file (a leading `~/` is expanded). A missing or non-executable target is
  refused and never launched;
- `jobs.jobs[].arguments` — an array of literal arguments passed to the
  executable (optional/empty allowed);
- `jobs.jobs[].logPath` — a clean absolute path where the job's stdout and
  stderr are both appended (a leading `~/` is expanded; missing parent
  directories are created). The same invocation also writes separate
  `<logPath>.stdout` and `<logPath>.stderr` sidecar files so one execution's
  streams can be reviewed independently.

Both `jobs.jobs[].logPath` and every entry in `jobs.jobs[].arguments` accept the
`${utcTimestamp}` placeholder. It is resolved at invocation time (not at config
load time) as RFC 3339 in UTC with exactly six digits of microsecond precision,
for example `2026-12-29T20:35:01.123456Z`.

The daemon reads the file at startup and watches it while running. When the
file changes it re-reads it and replaces the job set, so additions, edits and
removals take effect without a restart; removing the file leaves zero jobs. A
malformed file is refused and logged while the last valid job set stays active.
A matching job fires at most once per minute. Schedules are matched in the
daemon's local time. Job start, completion and exit errors are also recorded in
the Eland daemon log; `--once` runs do not start scheduled jobs.

The MCP tool `get_scheduled_jobs` queries the configured jobs with each job's
`id`, `index` (zero-based; the `job` selector accepts a 1-based index, so use
`id`, executable path, or `index+1`), `name` (required in config),
`schedule`, `executable`, `arguments`, `logPath` template,
`mostRecentRun`, `nextScheduledRun` (UTC RFC3339; matching uses daemon local
time) and `mostRecentExitCode`; it returns the
executions list newest first and pages it with `limit` (default 20, maximum
200) and `offset`, optionally narrowed by `job` (id, 1-based index or executable
path). When jobs are disabled it returns `enabled: false` with empty arrays.
`get_scheduled_job_logs` takes `job` and `execution` and returns that execution's
`jobIndex` (zero-based), `stdout` and `stderr` (or `combined` for an older
execution without sidecar files), plus ids/timestamps/running/exit/error/log
paths; when jobs are disabled it returns an error `scheduled jobs are not
enabled`.

## Local state and fallback

New leaves publish `state/liveness.json`, `state/supervision.json`,
`state/workflow.json` and `state/lease.json`, each a single JSON object replaced
atomically (the workflow snapshot is version 2 and decoded strictly). Eland
prefers those local files for the
verdict and wake decision. When a local file is absent, Eland falls back to the
newest legacy `@liveness` or `@supervision` Sassaby row for that `instance`, so
old leaves keep working unchanged. A ready row without a `storage` block is not
an error; the state directory is derived from `--storage-root` and the canonical
issue.

```json
{
  "storage": {
    "root": "/home/user/eland",
    "stateDir": "/home/user/eland/<project>/<issue>/state"
  }
}
```

The local file's `instance` must match the `@session` instance when it names one;
a snapshot for another instance is ignored and the legacy row is used instead.
When both the local file and the legacy row are missing, the instance is
**unobservable**, never dead.

`@state` belongs to Hartebeest: it is the route transition history. Eland does
not write it. Within an issue leaf, Eland writes `@interventions`, `@attempts`
and `@issue`; its admission queue is the separate `_index/@pendingLeases`
collection, and terminal ticket history is transferred to `logs/leases.jsonl`.

## Health rule

Eland classifies an instance from Hartebeest's semantic progress snapshot
(`state/progress.json`) when fresh, falling back to liveness when it is absent:

- A fresh progress record with an open tool inside its `toolTimeoutMs` budget
  → **healthy** even while the model stream is silent and `lastProgressAt` is
  old; a tool past its budget → **stalled**.
- With no open tool, semantic progress (`changed artifacts`, completed tool
  calls, completed turns, transitions) older than `--progress-stale-after`
  (default 20 minutes) → **stalled**, even while liveness heartbeats/stream
  frames continue.
- A `maxDurationAt` deadline already reached → **stalled** as a route
  `max-duration` stop, even while otherwise healthy.
- `liveness.json.verdict == "paused"` → **paused**; a deliberate pause holds the
  instance and never triggers a wake.
- `liveness.json.verdict == "dead"` (or legacy `stalled`) → **dead** /
  **stalled**.
- A fresh `supervision.json.alive == false` → **dead**, even if the liveness
  snapshot says otherwise.
- Without a progress record, a working liveness row older than
  `--progress-stale-after` → **stalled**; a missing record, stale record, or
  unknown verdict → **unobservable**.

A snapshot is stale after `--stale-after` (default 40 s, four 10-second
publications). Supervision is the independent death gate; liveness is the stuck
signal. `alive:true` alone does not prove the agent is working.

A dead instance is logged but never woken. An unobservable instance is logged
once and left alone; Eland does not guess or restart it.

## Hard watchdog rule

When a launch queue is available Eland attaches a watchdog:

- Soft threshold: `stalled` still wakes through `hartebeest steer` on the
  `--wake-cooldown` cadence.
- Hard threshold: semantic idle beyond `--stop-stale-after` (default 30 minutes)
  or an open tool beyond its tool budget writes `<state-dir>/watchdog.json`,
  stops the live step (`hartebeest stop --ready-file`), and suspends the active
  queue ticket with reason `idle-timeout` and the semantic detail/`progressSeq`.
- Route deadline: the ticket's `startedAt + maxDuration` is a hard deadline;
  reaching it stops and suspends with reason `max-duration` even while the step
  is healthy and making progress.
- Every escalation appends a `watchdog-suspended` or `watchdog-stop-failed`
  `@interventions` row carrying the progress kind/detail, open tool age,
  `progressSeq`, stop outcome and suspended ticket.

## Wake rule

- Wake only on `stalled`; a fresh supervision row with `alive:false` makes the
  instance dead and suppresses the wake.
- Use Hartebeest's `steer` with `delivery: steer`; do not interrupt by default.
- One wake per stuck episode, then `--wake-cooldown` (default 10 minutes) before
  another wake while the instance remains stalled.
- A wake refusal is recorded and consumes the cooldown; Eland does not retry on
  every tick.
- A verdict that becomes healthy after `stalled`, `paused` or `unobservable`
  records `recovered`; no successful wake is required. Restart restore carries
  only `wake-issued`/`wake-refused`/`recovered`/`dead`/`unobservable`, not
  `paused` (a live-process transition).

The default wake text is a short progress prompt naming the step and idle time.
`--wake-text` replaces it with literal text.

## `@interventions`

Eland owns one new collection in each issue leaf:

```text
<leaf>/@interventions
```

Rows are appended through Sassaby's `[_count]` selector. There is no plain-file
fallback and no record segments.

```json
{
  "v": 1,
  "ts": "2026-12-07T22:45:00.000Z",
  "issue": "ayode-institute/codermerlin.academy-backend#4979",
  "run": "builder/20261207/224500.000000-1234-eland",
  "host": "builder",
  "step": "planning-3",
  "instance": "034659s212925Z-513796",
  "agent": "agent-planning",
  "action": "wake-issued",
  "verdict": "stalled",
  "idleMs": 1260000,
  "lastProgressAt": "2026-12-07T22:24:00.000Z",
  "targetRun": "builder/20261207/034659s212925Z-513796-agent-planning",
  "targetHost": "builder",
  "targetPid": 513796,
  "targetSessionId": "ses_…",
  "outcome": "issued",
  "message": "Klipspringer for issue ayode-institute/codermerlin.academy-backend#4979 stuck at planning-3 (idle 21m0s); issued wake",
  "wakeText": "You appear stalled at step planning-3 …",
  "source": "@liveness+@supervision"
}
```

- `run` / `host` name the **Eland** writer, following the fleet row-header rule.
- `targetRun` / `targetHost` name the observed Klipspringer instance.
- `action` is one of `wake-issued`, `wake-refused`, `recovered`, `dead`,
  `unobservable`, `start-issued`, `start-failed`, `stop-issued`,
  `stop-succeeded`, `stop-failed`, `pause-issued`, `pause-succeeded`,
  `pause-failed`, `resume-issued`, `resume-succeeded`, `resume-failed`,
  `adopted`, `lease-released`, `lease-held`,
  `lease-release-timeout`, `lease-release-bypassed`,
  `lease-release-unverified`, `auto-resume-issued`, `auto-resume-exhausted`,
  `assistant-start`, `assistant-send`, `assistant-select`, `assistant-stop`.
- `outcome` is `issued` or `refused` for wake actions.
- `source` names the evidence family: `@liveness+@supervision` for monitor
  actions, `mcp` for MCP-issued actions, `startup` for adopted rows, and
  `launch-queue` for automatic resume rows. `list_state`
  separately reports whether the current read came from `local` files, `legacy`
  Sassaby rows, or `mixed`.
- Only actions and transitions are logged; a healthy instance produces no row.

## Assistant sessions

When `--assistant-config` names an enabled configuration, Eland exposes an
assistant session API for Oribi. Oribi supplies only the ticket identity; Eland
resolves the open, answerable escalation from its own queue row and versioned
escalation record, derives the requesting step's launch context from that step's
`launch.json`, applies the configured role, model, access and limits, and starts
a Klipspringer **observer** session.

The configuration lives at `~/.config/eland/assistant.json` (honoring
`$XDG_CONFIG_HOME`; `--assistant-config` overrides it). It has the same shape as
the former Oribi assistant configuration:

```json
{
  "version": 1,
  "assistant": {
    "enabled": true,
    "role": "oribi-assistant",
    "model": "example/assistant-model",
    "effort": "high",
    "agents": "/home/operator/.config/eland/assistant/agents.json",
    "report": "/home/operator/.config/eland/assistant/model-validation-report.json",
    "roleDocument": "/home/operator/.config/eland/assistant/role.md",
    "access": "mirror",
    "turnTimeout": "10m",
    "maxTurns": 24,
    "klipspringer": "/home/operator/projects/klipspringer/bin/klipspringer"
  }
}
```

The role document defaults to `assistant/role.md` beside the configuration. The
routing document must contain the configured role and resolve to the configured
model and effort; the validation report must be a live report with no
diagnostics and non-empty models/providers (it is not checked for role/model/
effort). Eland refuses the launch otherwise. Assistant config defaults `role`
to `oribi-assistant`, `access` to `mirror` (`read-only` is refused),
`turnTimeout` to `10m`, and `maxTurns` to `24`; `agents` and `report` must be
present together and the role document must be readable. The launch queue must be
enabled so Eland can resolve the ticket. Assistant sessions are stored under
`<storage-root>/assistant/<session-id>/` with `conversation.jsonl`, and each
action is recorded as an `assistant-*` row in the issue's `@interventions`.

## MCP server

The monitor runs in the same process as a loopback MCP server:

```text
POST http://127.0.0.1:18090/mcp
```

It speaks MCP protocol `2025-06-18` over HTTP JSON-RPC, with `initialize`,
`notifications/initialized`, `ping`, `tools/list` and `tools/call`. The listener
binds loopback only; there is no authentication, matching the dispatcher's local
MCP surface. A non-empty `Origin` must be `localhost` or a loopback IP, otherwise
the server returns 403 `forbidden origin`. Every request except `initialize`
requires the `MCP-Protocol-Version: 2025-06-18` header (missing or wrong returns a
JSON-RPC error); responses always carry that header. Request bodies are capped at
4 MiB; non-POST `/mcp` and non-GET `/` return 405. `--listen ""` disables MCP and
leaves the monitor-only process.

`GET /` returns a small index JSON object with `name`, `version`,
`mode: "mcp-http"`, `endpoint: "/mcp"`, `transport: "http"`, `sassabyRoot` and
`storageRoot`.

### Tools

| Tool | Arguments | Result |
|---|---|---|
| `list_state` | none | Full monitor state: daemon configuration including storage root, last scan, every Klipspringer `_live` instance with its state dir/source and fresh component status collected through Hartebeest, and every Hartebeest run Eland started or adopted (`adopted: true`) with its resolved `runtimeVersions` (`hartebeest`, `blesbok`, `klipspringer`); a managed exited run is retired only once a ticket settles from it, so a resumed ticket's stale exit remains until its next successful start replaces it; includes the launch-queue status when `--launch-queue` is enabled |
| `list_instances` | none | Wrapper object `{"instances":[...]}` with each running Klipspringer row (`liveKey`, `issue`, `step`, `instance`, `agent`, `targetPid`/`supervisorPid`, verdict including `paused`, leaf, `readyFile`, `stateDir`/`stateSource`, `paused`, Sassaby `controlState`/`controlPendingOn`, route `routeState`/`routeOutcome`, plus `targetRun`, `targetHost`, `state`, `sessionId`, `model`, `idleMs`, `lastProgressAt`, `livenessTs`, `supervisionTs`, `lastAction`, `lastActionAt`, `lastOutcome`, `lastMessage`, `cooldownRemainingMs`, fresh nested `status` collected through Hartebeest, and `statusError`) |
| `start_instance` | `run` or `route`; optional `log_path`, `queue`, `issue`, `priority`, `requiredResources`, `operation`, `dependsOn`, `wakeWhen`, `dependency_producer`, `decision_file`, `newAttempt`, `reopen`, `provider_id`, `report`, `max_duration` | Starts one **Hartebeest** run (or resumes it with `decision_file`), or enqueues it when `queue` is true |
| `get_server_limits` | none | Current server limits: `present`/`enabled`, `configPath`, `version`, `host` object (`cgroup`: `memoryHigh`, `memoryMax`, `memorySwapMax`, `cpuQuotaPercent`, `tasksMax`; `minAvailableMemory`), `workloadCGroups` as an array of `{name, memoryHigh, memoryMax, memorySwapMax, cpuQuotaPercent, tasksMax}` sorted by name, `concurrency` object (`maxActiveRoutes` and `limitGroups` as an array of `{name, maxActive}` sorted by name), `hostSlice` (`eland.slice` when host memory limits are configured, else empty), `hostScopeActive` and live `cgroupUsage` (`available`, `reason`, `readAt`, host and per-profile memory/swap/CPU/tasks current and peak counters plus CPU percent/peak); read-only and always schema-validated through `view_schemas` |
| `list_queue` | none | Top-level `version`/`storeRoot`/`lastScanAt`/`lastError` plus every ticket with `status` (`queued`, `running`, `suspended`, `terminal`), machine `state` and `stateKind`, nested `suspension` or `terminal`, `runtimeVersions` (resolved `hartebeest`/`blesbok`/`klipspringer` versions of the current or last attempt), optional `runtimeMigration` (`authorizedBy`, `reason`, `at`, `from`), optional `dependencyProducer` template, issue, required resources, blockers, position, attempts, `deferredReason`, `autoResumeAttempts`, `autoResumeAnchor`, `reopened`, `lastAttemptAt`, `nextAttemptAt`, `lastError`, `action`, `pid`, `logPath`, `decisionFile` and timestamps; a dependency suspension carries `dependsOn`, `wakeWhen`, and `missingProducer`/`missingProducerReason` when reconciliation finds no reachable producer; unfinished entries come first and terminal rows stay visible |
| `list_queues` | none | Wrapper `enabled`, `storeRoot`, `readAt`, `error`, `queues`: Nyala work queues plus dead-letter queues (a dead-letter entry is included only when its count is > 0), each with depth, inflight, `leasesExpiring` count, dead-letter count, availability and oldest enqueue time; the Eland launch queue remains through `list_queue` |
| `get_queue_messages` | `queue` | Wrapper `queue` summary, `readAt`, `messages`: each message has `index`, `seq`, `id`, `kind`, `state`, `attempts`, `maxAttempts`, `enqueuedAt`, optional `lease` (`id`, `seq`, `owner`, `leaseUntil`), `reason`, `at`, `error` and the stored `message` JSON |

When `--launch-queue` is disabled, `list_queue`, enqueue/answer/decide/depend/cancel tools return the error `launch queue is disabled`; when assistant sessions are disabled, `assistant_*` tools return `assistant is disabled`.
| `enqueue_run` | `run`; optional `issue`, `priority`, `requiredResources`, `log_path`, `operation`, `dependsOn`, `wakeWhen`, `dependency_producer`, `decision_file`, `newAttempt`, `reopen`, `provider_id`, `report`, `max_duration` | Enqueues a run resume, or resumes a suspended ticket in place with `decision_file`; a duplicate unfinished request for the issue returns the existing ticket, and an explicit new attempt supersedes it |
| `enqueue_route` | `route`; optional `issue`, `priority`, `requiredResources`, `log_path`, `operation`, `dependsOn`, `wakeWhen`, `dependency_producer`, `decision_file`, `newAttempt`, `reopen`, `provider_id`, `report`, `max_duration` | Enqueues a new accepted route, or resumes it with `decision_file`; a duplicate unfinished request for the issue returns the existing ticket, and an explicit new attempt supersedes it |
| `enqueue_issue` | `issue`, `prompt_file`, `cwd`, `config`, `machine`, `state_root`; optional `title`, `description`, `context_file`, `surface_manifest`, `provider_id`, `report`, `max_duration`, `priority`, `log_path`, `operation`, `dependsOn`, `wakeWhen`, `dependency_producer`, `newAttempt`, `reopen` | Admits one issue for route authoring; on an accepted route it creates the route ticket for the same issue, and on a refusal it suspends the authoring ticket with `reason: decision`. Optional `title` and `description` are recorded on the authoring ticket as issue metadata |
| `answer_queue_entry` | `ticket`, `decision` (`answer`, `revise`, `repair`, `disposition`); optional `answer`, `outcome`, `authorized_by`, `reason`, `decided_at`, `correlation_id` | Answers a suspended human escalation: reads `escalation.json` at `decisionRef`, binds the question and correlation, writes the decision Hartebeest accepts, and requeues the ticket with that decision file; `decided_at` defaults to now; any recorded PID blocks the tool (even if the process is not running) |
| `decide_queue_entry` | `ticket`, `action` (`accept`, `cut`, `abandon`), `authorized_by`, `reason`; optional `decided_at`, `outcome`, `instructions` | Acts on a bare decision suspension (no escalation record): `accept` writes an `authorize` decision waiving `route-cycle-budget` for the current suspension and resumes; `abandon` writes an authorised `disposition` decision with a non-delivery outcome and resumes (requires non-delivery `outcome`); `cut` writes a new route-authoring prompt from the current planning record, supersedes the ticket and enqueues route authoring (requires non-empty `instructions`); any recorded PID blocks it |
| `depend_queue_entry` | `ticket`, `dependsOn`; optional `wakeWhen`, `dependency_producer` | Attaches a dependency wait to an existing unfinished ticket, preserving its ticket identity and state; optional `dependency_producer` persists an authoring template for a missing canonical-issue producer and reconciliation auto-enqueues it; without a template a missing producer is recorded visibly as `dependency.missingProducer` with its reason; any recorded PID blocks it (a dead recorded PID is cleared); a self-referential/same-issue/path dependency is refused; clears `decisionFile` and auto-resume budget; a live Hartebeest process must be stopped first, and the ticket requeues when the dependency reaches the wake condition |
| `migrate_queue_entry` | `ticket`, `authorized_by`, `reason`; optional `decided_at` | Relaunches an existing unfinished route/run ticket in place on the current Hartebeest/Blesbok/Klipspringer binaries. Only a suspended failure/idle-timeout/max-duration ticket, or a ticket whose recorded Hartebeest process is already gone, can migrate; a live process is refused and never killed. The ticket identity, run directory, journal, machine digest, decisions and evidence are preserved, and the scheduler resumes the existing journal. Records `runtimeMigration` with the authorised actor, reason, instant and previous `runtimeVersions`; clears the old `runtimeVersions` until the relaunched Hartebeest reports the current set |
| `cleanup_orphans` | optional `apply`, `force`, `pids` | Default `apply: false` lists legacy orphaned Klipspringer run trees whose Hartebeest parent is gone (reparented to PPID 1) and whose ready-file supervisor identity (when present) matches the live `/proc` identity; with `apply: true` it sends SIGTERM to the verified supervisor root so its owned tree tears down, and `force: true` escalates to SIGKILL only for still-verified identities after the stop timeout. Re-verifies identity, dead-parent state and `--run-config` before every signal, so a recycled PID or live replacement is never signalled |
| `cancel_queue_entry` | `ticket`, `actor`, `reason` | Makes one entry terminal with `outcome: cancelled` and an authorized decision; any recorded PID blocks it (stopped first, even if not running) |
| `assistant_start` | `ticket`; optional `correlation_id`, `issue` | Starts or reopens an Eland-owned assistant session for an open answerable ticket; Eland resolves the question, launch context and configuration |
| `assistant_send` | `session_id`, `text` | Sends one operator message to an assistant session, enforcing the configured turn limit |
| `assistant_status` | `session_id` | Returns the session state, pending/error text, conversation messages and proposed options |
| `assistant_select` | `session_id`, `label`, `answer` | Records the option the operator chose before answer submission |
| `assistant_stop` | `session_id` | Stops one assistant session and its Klipspringer observer process |
| `pause_instances` | `live_keys`, `instances`, or `all` | Asks Hartebeest to pause the step at its next response/tool boundary; processes are not frozen; explicit targets and `all` are mutually exclusive and one is required |
| `resume_instances` | `live_keys`, `instances`, or `all` | Asks Hartebeest to release the step's pause gate and resume liveness; explicit targets and `all` are mutually exclusive and one is required |
| `stop_instances` | `live_keys`, `instances`, or `all`; optional `force` | Asks Hartebeest to stop the step, then reports whether the route's lease was released (explicit targets and `all` mutually exclusive; one required); suppresses the instance for timeout+5s only when the process outcome is neither `refused`, `not-found`, nor `error` |
| `stop_runs` | `runs` or `all`; optional `force` | Stops Hartebeest runs by SIGINT, then reports whether the lease was released |
| `designate_opencode_session` | `session_id`, `server_url`; optional `password_file`, `enabled`, `updated_by`, `force_bootstrap` | Validates the dispatcher role in `~/.config/eland/agent-dispatcher`, writes/updates `~/.config/eland/opencode/config.json`, clears old-session packets and emits `dispatcher.session_designated` when the designated session changes (or `force_bootstrap` is set, and only when `enabled` is true); a needed bootstrap requires launch queue enabled and non-empty notification directory; config includes optional `updatedBy` |

`start_instance` takes exactly one of:

- `run`: an absolute Hartebeest run directory, launched as `hartebeest resume --run ... --accept evidence`, with `--decision-file` when the request carries an authorised decision;
- `route`: an absolute accepted route file, launched as `hartebeest run --route ... --accept evidence`, also with `--decision-file` when supplied.

Route authoring is admitted through `enqueue_issue`; `start_instance` does not
start a plan directly.

Eland uses only the configured `--hartebeest` binary for route runs. It does not
name Klipspringer or the programs Hartebeest hands to it for route steps: that
selection belongs to Hartebeest's runtime policy (`~/.config/hartebeest/runtime.json`).
Eland does not construct a Klipspringer run-config, wake an instance itself, or
signal one for route steps: Hartebeest owns the route, starts the Klipspringer
step, and performs the steer and stop. The one exception is the Eland-owned
assistant observer session, which Eland starts and stops through its own
`assistant_*` tools. The command's stdout/stderr go to `log_path`, or by default to
`<run>/eland-hartebeest.log`, `<route>.eland.log`, `<cwd>/.eland-plan.log` for a
plan, or `<storage-root>/<project>/<issue>/logs/author-<ticket>.log` for a queued
authoring launch. Eland waits a
short startup grace, then returns the Hartebeest pid, mode, run/route, log path,
start time, and the leaf/issue when the run record names them. The Hartebeest
process survives an Eland exit.

`pause_instances` and `resume_instances` resolve targets through the same
`_live` view and ready-file path as `stop_instances`, then run
`hartebeest pause --ready-file <path>` or `hartebeest resume --ready-file
<path>`. Hartebeest reaches Klipspringer, which posts the launcher-authenticated
Blesbok liveness control and publishes or clears the boundary gate. Eland logs
`pause-issued`/`resume-issued` and the matching `-succeeded`/`-failed` row; a
`refused` outcome never suppresses the instance. Pausing is cooperative and
does not freeze a process.

`list_state` and `list_instances` collect fresh status for each live instance by
running `hartebeest status --ready-file <path> --json`. Hartebeest combines its
route journal position with `klipspringer status --ready-file <path>`, which
reports process liveness, the pause gate, unclosed tool calls from the tool
lifecycle feed, and Blesbok's authenticated `GET /v1/agent/status` snapshot
including `activeRequests`. The nested `status` field carries that report;
fresh `paused`, route position, state/verdict and liveness fields update the
instance row, while a refusal is shown as `statusError` without hiding the
monitor's last-known snapshot.

The current control status comes only from the issue leaf's Sassaby `@control`
collection written by Klipspringer; Eland never derives it from the flat audit
file. The newest row for the instance is authoritative:

- `running`: no pause request is active.
- `pause-requested`: pause accepted, still waiting on a model request/tool or
  an unconfirmed observation; `controlPendingOn` names `modelRequest` and/or
  `tool`.
- `pause-effective`: pause confirmed quiescent.
- `resume-requested`: resume accepted and waiting for the gate/liveness hold to
  clear before the observer writes `running`.

Eland reads `@control` during monitor scans and refreshes the current row when
collecting instance status. Klipspringer's flat `control-events.jsonl` is an
audit trail only; no fallback status path exists, and a Sassaby failure halts
the control operation or observer rather than silently continuing.

`stop_instances` resolves each target through its `@session` ready row to the
ready file and asks Hartebeest to stop it; Hartebeest verifies the process is a
Klipspringer `run` and signals it. Eland logs `stop-issued` and
`stop-succeeded`/`stop-failed`, and suppresses the instance from the monitor
until the stop timeout plus five seconds.

`stop_runs` does the same for managed Hartebeest processes: it verifies the pid
is a Hartebeest `run`/`resume`/`plan`, sends SIGINT, waits, and optionally
SIGKILLs. Hartebeest handles SIGINT and SIGTERM as a normal stop, releases its
lease and journals `lease-release` before exiting. An exited run still answers
`not-running` before retirement; after settlement retires it, naming that run
reports the existing `no managed Hartebeest run` error.

Both stop paths check the consequence against the writer's `state/lease.json`
and Kudu when the run held a lease. A process that stopped with the lease still
held is reported as `lease-release-timeout`; a forced SIGKILL is
`lease-release-bypassed` with the TTL expiry; a Kudu query that cannot answer is
`lease-release-unverified`; a process that is still running keeps `lease-held`.
The structured result carries the lease id, resources, expiry and error, and the
intervention log records the same outcome. A plain `stopped` is never returned
for a stale lease.

Start, pause/resume and stop actions are appended to the same `@interventions`
collection as automatic wakes, with `source: "mcp"`.

At startup Eland adopts running Hartebeest `run`/`resume`/`plan` processes whose
run leaf is under `--sassaby-root`. It finds a `run`/`resume` from `--run`, or
from the journal lock the process holds for a route-started run, and a `plan`
A `plan` is recognized from `--cwd` plus `--planning-issue` (and requires its
`--registry-root` or `--sassaby-root` to match the configured registry root).
Adoption records an `adopted` row in
`@interventions` and brings the process under `list_state` and `stop_runs`
without starting a duplicate writer. `list_state` marks an adopted run with
`adopted: yes` and records its resolved `runtimeVersions` from the process
command line, so version skew between adopted and newly launched routes is
visible in both `list_state` and `list_queue`.

## View MCP surface and `eland verify`

Eland is the human-facing read API for the fleet registry and storage tree. The
MCP server exposes versioned domain read models as MCP tools returning
JSON `structuredContent`, with `view_schemas` serving the JSON Schemas that Oribi
validates against. The tools cover the live fleet view, one issue's full view,
liveness checks, current and historical questions, agent/run indexes,
interventions, per-row records/logs/history/journal/analysis/graph, the
suspended answer context, scheduled jobs with their execution logs, and
read-only queue/dead-letter inspection. `remove_terminal_link` is the only registry mutation
exposed to Oribi; it removes a terminal acknowledgement link (`_succeeded` or
`_closed`) and, when that link is absent for a terminal leaf, clears the leaf's
stale `_attention` or `_waiting` link. Legacy verify flags are retired: `eland
verify --sassaby-root DIR [--storage-root DIR] [--json]` is the storage-v2
verification command. It exits `0` pass, `1` findings, `2` usage/indeterminate;
`--json` emits `root`, `readAt`, `leaves`, `worst`, `anyFinding` and `findings`.

### View and scheduled-job tools

| Tool | Arguments | Result |
|---|---|---|
| `view_schemas` | none | Versioned JSON Schema documents (`version` and `schemas`) for the view, scheduled-job and queue read-model tools only |
| `get_live_view` | none | Classified fleet live view: `root`, `readAt`, `document` counts (`links`, `succeeded`, `closed`, `suspended`, `attention`, `waiting`, `stale`, `instances`, `queueError`), board `rows` with capitalized keys (`Key`, `Verdict`, `Title`, `Description`, `RouteProgress`, `RouteProgressCounts`, `RouteProgressAgents` — nullable arrays), and current `questions` |
| `get_models_view` | none | Models currently in use: provider, creator, model, model id, effort, per-token input/cached/output/reasoning prices, measured token usage and tool calls, `costUSD`, `costEstimated`, `instances`, `usageKnown`, `selectionReason`, issues, and alternatives |
| `get_issue_view` | `issue` | One issue's latest leaf document: `found`, `root`, `readAt`, `issue`, `leaf`, decision, sessions, route state, telemetry, interventions, escalation and arbiter record |
| `check_issue` | `issue` | Liveness decision and exit-code classification for one issue: `found`, `verdict`, `refusal`, `summary` |
| `get_questions` | none | Current escalations, questions and responses derived from the live view and queue |
| `get_question_history` | none | Full question/escalation/decision history derived from the storage tree |
| `list_agents` | none | Instance index rows (`root`, `readAt`, `index`, `rows`) |
| `list_runs` | none | Run index rows (`root`, `readAt`, `index`, `rows`) |
| `list_interventions` | `issue`; optional `limit` | Intervention rows for one issue (`root`, `readAt`, `issue`, `leaf`, `count` = returned rows after limit, `recorded`, `newest` computed over the whole collection, `rows`) |
| `get_issue_record` | `key`; optional `issue` | Selected board row's record view with capitalized `Whole`, `Collections`, `HistoryLogs`, `History`, rendered record lines, `Workflow`, `RoleDescriptions` and `Suspension` |
| `get_log` | `key`, `collection`; optional `issue` | Bounded `lines` for one collection or MCP detail node of a selected board row |
| `get_history_stat` | `key`, `instance`; optional `issue` | Measured metrics with capitalized keys `Start`, `End`, `Running`, `Wall`, `CostUSD`, `CostEstimated`, `InputTokens`, `CachedTokens`, `OutputTokens`, `ReasoningTokens`, `ToolCalls`, `Err` |
| `get_journal_entry` | `key`, `instance`, `call_id`; optional `issue` | Rendered journal `lines` for one tool call of a selected history instance |
| `get_issue_analysis` | `key`; optional `issue` | Progress analysis `Text`/`Adverse` lines for a selected board row |
| `get_issue_graph` | `key`; optional `issue`, `width` | Owning-agent graph `Text`/`Adverse` lines for a selected board row |
| `get_mcp_servers` | `key`, `step`; optional `issue` | The MCP `servers` declarations for one step of a selected issue |
| `get_answer_context` | `ticket` or `issue` (at least one; `ticket` takes precedence without cross-checking a supplied `issue`) | The suspended queue `entry`, its `escalation` record and `reference` for answering a human decision |
| `remove_terminal_link` | `bucket` (`succeeded`, `closed`, `_succeeded`, `_closed`), `key` | Removes the terminal acknowledgement link (or clears a stale `_attention`/`_waiting` link when that terminal link is absent); returns `removed`, `bucket`, `key` |
| `get_scheduled_jobs` | optional `job` (id, 1-based index or executable path; returned `jobs[].index` is zero-based), `limit` (1–200, default 20), `offset` (default 0) | Scheduled jobs configuration and newest-first execution pages: `enabled`, `configPath`, `eventLogPath`, `readAt`, selected `job`, `jobs`, `executions`, `offset`, `limit`, `total`, `hasMore`; disabled returns `enabled:false` with empty arrays |
| `get_scheduled_job_logs` | `job`, `execution` | `stdout`, `stderr` and legacy `combined` logs for one execution of one scheduled job, plus `jobId`, zero-based `jobIndex`, `executionId`, timestamps, running state, exit code, error and log paths; returns `scheduled jobs are not enabled` when disabled |

## Flags

| Flag | Default | Meaning |
|---|---|---|
| `--sassaby-root` | required unless `registryDirectory` is set in `registry.json` | Sassaby mount root containing `_live` |
| `--registry-config` | `~/.config/eland/registry.json` (honors `$XDG_CONFIG_HOME`) | registry mount configuration path |
| `--storage-root` | `~/eland` | clean absolute storage root holding `<project>/<issue>/state`; empty disables the derived path but keeps `@session.storage.stateDir` |
| `--notification-dir` | `<storage-root>/daemon-notification` | directory for transient JSON notification packets; requires a clean absolute path; empty storage-root disables it |
| `--notify-binary` | sibling `eland-notify` beside the `eland` binary, else `eland-notify` on PATH | executable the daemon starts and reasserts for notification delivery |
| `--notify-config` | `~/.config/eland/opencode/config.json` | designation config passed to the supervised `eland-notify` relay |
| `--listen` | `127.0.0.1:18090` | MCP HTTP listener; empty disables MCP |
| `--interval` | `30s` | scan cadence |
| `--stale-after` | `40s` | age after which a liveness/supervision row is unobservable |
| `--progress-stale-after` | `20m` | age of semantic `lastProgressAt` after which a working instance is classified stalled |
| `--stop-stale-after` | `30m` | hard semantic-idle threshold after which the monitor stops the live step and suspends its ticket |
| `--wake-cooldown` | `10m` | minimum interval between wakes or hard-enforcement attempts for one stuck instance |
| `--command-timeout` | `15s` | timeout for one Hartebeest `steer`, pause/resume or status command |
| `--hartebeest` | `hartebeest` | Hartebeest executable used for plan, run, resume, steer, pause/resume, status and stop |
| `--assistant-config` | `~/.config/eland/assistant.json` | optional assistant session configuration; empty disables assistant sessions |
| `--jobs-config` | `~/.config/eland/jobs/config.json` (honors `$XDG_CONFIG_HOME`) | scheduled jobs configuration path; empty disables scheduled jobs |
| `--server-limits` | `$HOME/.config/server-limits.json` | optional server-limits configuration path (automatic host slice scope, per-route cgroup scopes, concurrency caps and host memory-pressure admission); absent or empty disables limits |
| `--wake-text` | built-in prompt | literal wake text |
| `--start-grace` | `2s` | how long `start_instance` waits before reporting the Hartebeest process started |
| `--stop-timeout` | `30s` | how long a stop waits after SIGINT |
| `--launch-queue` | `false` | enable the recoverable pending-launch queue (refuses startup when `--storage-root` is empty) |
| `--launch-interval` | `10s` | how often the queue checks Kudu and starts an eligible entry |
| `--launch-max-attempts` | `5` | attempts before a queued launch is suspended with `reason: failure` |
| `--launch-retry-backoff` | `30s` | base backoff after a refused queued launch |
| `--auto-resume-attempts` | `3` | maximum automatic resumes of a transient infrastructure stop at one state/step; `0` disables the watchdog |
| `--auto-resume-backoff` | `15s` | base backoff before an automatic resume; each attempt multiplies it by 4 |
| `--lease-store-root` | `<sassaby-root>/fleet` | mounted Kudu lease store used by admission and stop verification |
| `--once` | `false` | scan once and exit; does not serve MCP, does not start `eland-notify` or load assistant sessions; with launch queue enabled it reconciles the queue and transfers terminal tickets |

## Configuration files

Eland reads configuration files from the operator's config directory; every
other input is a flag. Eland-owned configuration lives under
`$XDG_CONFIG_HOME/eland/` (default `~/.config/eland/`), except
`~/.config/server-limits.json` which uses `$HOME` only; Hartebeest's local
configuration and runtime policy live under `$XDG_CONFIG_HOME/hartebeest/`
(default `~/.config/hartebeest/`). `registry.json` may be replaced with
`--registry-config` and the assistant configuration with `--assistant-config`.
`--launch-queue` requires a non-empty `--storage-root`; enabled assistant
sessions also require non-empty `--storage-root`. `eland-notify` additionally
supports `--interval` (default 250ms), `--once`, and `--max-age` (default 1h;
`0` keeps packets until designation changes). `make build` produces both
`bin/eland` and `bin/eland-notify`.

| File | Read by | Purpose |
|---|---|---|
| `~/.config/eland/registry.json` | Eland | the Sassaby registry: `version` (must be 1), `registryDirectory`, optional `storageRoot` and `projects[]`, an optional `mount` block (`ensure`, `sassaby`, `sourceDirectory`, `controlSocket`, `maxPadding`, `maxBytes`, `waitSeconds`, `logPath`) and an optional `queue` block (`ensure`, `binary`, `storeRoot`, `concurrency`, `pidFile`, `logPath`, `waitMillis`). With `mount.ensure`, `sourceDirectory` is required and Eland starts the mount and waits for the kernel to report `fuse.sassaby`; without it, a non-mounted root is reported and Eland continues only when the operator manages the mount elsewhere. `queue.ensure` requires at least one project handler, non-empty `storageRoot`, a Sassaby-mounted `storeRoot`, and a Sassaby control socket (`mount.controlSocket`, or derived when `mount.ensure` is true), which Eland passes to the Nyala worker as `--sassaby-socket`. |
| `~/.config/eland/assistant.json` | Eland | optional assistant sessions: `version` (must be 1) and an `assistant` object (`enabled`, `role`, `model`, `effort`, `agents`, `report`, `roleDocument`, `access`, `turnTimeout`, `maxTurns`, `klipspringer`). Disabled when absent; invalid or read-only configuration is refused. |
| `~/.config/eland/agent-dispatcher/config.json` | Eland designation | operator-owned dispatcher role package: `version` (1), `role`, explicit `specialAgent` (`dispatcher`), and relative `instructions` path. The referenced document must be a non-empty regular file inside `~/.config/eland/agent-dispatcher/`. |
| `~/.config/eland/jobs/config.json` | Eland | scheduled jobs: `version` (must be 1) and a `jobs` object with a `logPath` for the JSONL start/completion lifecycle log (completion rows include `exitCode`; leading `~/` is expanded) and a `jobs` array (possibly empty) of entries with a required `name`, crontab-format `schedule`, executable `executable` path, `arguments` array, and job `logPath` for stdout and stderr (leading `~/` expanded); `${utcTimestamp}` is interpolated at invocation time in job `logPath` and `arguments`. Missing means zero jobs; changes are watched and re-read without restarting the daemon. |
| `~/.config/server-limits.json` | Eland | optional server limits: `version` (must be 1), `host` (`cgroup` with `memoryHigh`, `memoryMax`, `memorySwapMax`; `minAvailableMemory`), `workloadCGroups` (named profile keys, each with those memory limits plus `cpuQuotaPercent` and `tasksMax`) and `concurrency` (`maxActiveRoutes` and `limitGroups` mapping named groups to `maxActive`). Absent disables limits; a malformed existing file refuses daemon startup. `host.cgroup` memory limits are applied automatically at startup. See "Server limits". |
| `~/.config/eland/opencode/config.json` | `eland-notify` and Eland designation | designated OpenCode notification session: `version` (1), `enabled`, `sessionId`, loopback `serverUrl`, `passwordFile`, `updatedAt` and optional `updatedBy`; written by the `designate_opencode_session` MCP tool and read by Eland before updating it. |
| `~/.config/hartebeest/runtime.json` | Hartebeest | the local runtime policy: `tmpRoot`, a `binaries` block (`klipspringer`, `blesbok`, `opencode`) and ordered `childEnvironment` entries. Optional; absent means the built-in defaults. |

`runtime.json` belongs to this host and is never committed to a repository:

```json
{
  "version": 1,
  "tmpRoot": "/var/tmp/eland",
  "childEnvironment": [
    {"name": "GOCACHE", "mode": "replace", "value": "{{home}}/.cache/go-build"}
  ]
}
```

`registry.json` is the host's registry declaration; `--sassaby-root` still wins
when given. `runtime.json` is the host's runtime policy: `tmpRoot` names the
filesystem a run's scratch directory is created on (default `/dev/shm`),
`binaries` names the Klipspringer that performs the step and the `blesbok` and
`opencode` programs Hartebeest hands to it, and `childEnvironment` is applied in
order; modes are `replace`,
`prepend`, `append`, `unset` and `pass`; tokens are `{{home}}`,
`{{projectDirectory}}` and `{{scratchDirectory}}`. Runtime-owned names
(`OPENCODE_*`, `CMA_*`, the AWS credential keys, loader hooks) are refused.

## Build and check

```sh
make check     # gofmt, vet, tests, build
make build     # bin/eland
```

## Limits

- An instance with no `readyFile` in `@session` is logged as `wake-refused`; it
  cannot be steered from the registry alone.
- `start_instance` starts Hartebeest, not Klipspringer. Hartebeest must own a
  route the configured binary can resume or execute, or an authoring request
  admitted through `enqueue_issue`; a bare issue/leaf/step is not a Hartebeest
  launch.
- A stale supervision snapshot is not evidence of death; Eland falls back to a
  fresh liveness verdict and otherwise reports unobservable.
- Local snapshots are read from one issue `state/` directory; a snapshot whose
  `instance` names another instance is ignored and the legacy row is used.
- Eland does not remove stale `_live` links; Blesbok owns the claim.
- Eland does not author a route itself or invent a route-step Klipspringer launch.
  An authoring ticket starts Hartebeest's route author; an accepted route continues
  as a route ticket. Eland wakes or stops the processes it was told to supervise,
  starts Hartebeest runs, and owns the separate assistant observer sessions.
- A leaf with worker and observer instances is handled by `liveKey` and
  `instance`; the newest row in a shared collection is never assumed to belong
  to the instance being judged.

## About ĀYŌDÈ

ĀYŌDÈ is a public benefit corporation dedicated to advancing youth through
opportunities in digital education. As part of that public mission, we develop our
internal tooling in the open and release it under the [MIT License](LICENSE), so
that what we build for our own programs can be inspected, reused and improved by
anyone.

This project is one of the components we have chosen to release; our educational
platform and client applications are proprietary. Learn more at
[ayode.institute](https://ayode.institute).
