# Eland

Eland supervises the Klipspringer instances that currently hold a Sassaby live
claim. It watches their local state snapshots on a repeating timer, wakes a live
but stalled instance through Hartebeest's established `steer` path, and
writes its supervision actions to the issue leaf as `@interventions`.

Eland is deliberately small. It does not author routes itself, dispatch work,
assign agents or models, scan run directories for instances, or own the Nyala
deferred-delivery queue. It stops only the steps Hartebeest runs and the Hartebeest runs
it was told to supervise. It owns one recoverable admission queue for issue
authoring and route launches, described below; it is Eland's own state, not a
Nyala work queue. An authoring ticket starts Hartebeest's route author; an
accepted route is continued as a route ticket under the same issue.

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
    └── supervision.json   Klipspringer's current process snapshot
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
                              └── @attempts      Eland's current-attempt projection
```

For each entry in `_live`, Eland:

1. resolves the symlink to the issue leaf;
2. selects the newest `@session` ready row whose `liveKey` equals the link name;
3. resolves the local state directory from `@session.storage.stateDir` when that
   ready row has one, otherwise from
   `<storage-root>/<project>/<issue>/state`;
4. reads `liveness.json` and `supervision.json` into the existing liveness and
   supervision row shapes;
5. decides whether the instance is healthy, stalled, dead, or unobservable;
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

The collection is a **live** admission table. When a ticket reaches
`completed` or `abandoned`, Eland moves that ticket's full transition history to

```text
<storageRoot>/<project>/<issue>/logs/leases.jsonl
```

and deletes the ticket's rows from `@pendingLeases` through the Sassaby control
socket. A failed ticket that has not been settled or superseded remains active
and visible; it is not silently deleted. Transfers are retried until they
succeed, and a restart recovers only the live rows (settled history is already
in the issue log).

The transfer needs the mount's control socket. When Eland starts the mount it
passes `--control-socket`, defaulting to
`<storageRoot>/.sassaby/control.sock`; an externally managed mount must set
`mount.controlSocket` explicitly. Without a socket the queue still runs and
terminal rows stay in the live table, with a logged warning.

A ticket is durable:

```json
{
  "version": 1,
  "ticket": 1842,
  "idempotencyKey": "run:/home/.../logs/20261218T044304Z-184db1b7c2b27d55:resume:4",
  "kind": "run",
  "path": "/home/.../8591/logs/20261218T170123Z-bd83f75761db498f",
  "issue": "ayode-institute/codermerlin.academy-backend#8591",
  "priority": 0,
  "requiredResources": ["build:global"],
  "state": "queued",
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
  "version": 1,
  "ticket": 1843,
  "idempotencyKey": "author:/home/.../checkout:prompt:...",
  "kind": "author",
  "path": "/home/.../checkout",
  "issue": "ayode-institute/example-repository#42",
  "author": {
    "issue": "ayode-institute/example-repository#42",
    "promptFile": "/home/.../prompt.md",
    "cwd": "/home/.../checkout",
    "config": "agents/hartebeest.json",
    "machine": "agents/state-machine.json",
    "stateRoot": "/home/.../state",
    "providerId": "modelrouter",
    "report": "/home/.../model-validation.json",
    "maxDuration": "2h"
  },
  "state": "queued",
  "action": "enqueue",
  "requestedAt": "2026-12-21T00:00:00Z",
  "attempts": 0,
  "blockers": []
}
```

The scheduler launches `hartebeest plan` for this ticket and marks it `active`
(phase `starting`, then `running`). An accepted route completes the authoring
ticket and creates a `route` ticket for the same route in one transition, so the
ordinary route path continues without a second admission request. A refused route
moves the ticket to `needs-human` with the refusal reason and creates no route
ticket.

States are the canonical workflow set: `queued`, `active`,
`waiting-for-lease`, `waiting-for-dependency`, `needs-human`, `failed`,
`completed` and `abandoned`. `active` carries an internal `phase` of `starting`
or `running`. `completed` and `abandoned` are terminal: the ticket is reported
by the in-process queue for the current session, and its history is transferred
to the issue log before removal. After a restart, the per-issue log is the
audit record. Admission is issue-scoped:
while one ticket for an issue is active, a request through another path returns
that ticket rather than adding a second active one. An explicit `newAttempt` (or
`reopen`) supersedes the active ticket in the same transition, appending the
settlement row. An issue whose leaf records `completed` or `abandoned` is not
launchable without that explicit re-open.

### The current-attempt projection

The admission log answers "what is the queue doing?" across every issue. A
reader that holds one issue's leaf — Oribi, or `oribi show` — also needs to know
which ticket is that issue's *current attempt*, and that is a different question
from "what was the last step the issue completed". Eland publishes the answer as
an append-only projection on the leaf:

```text
<sassaby-root>/<project>/<dd>/<dd>/<dd>/<dd>/<project>-<8 digits>/@attempts
```

Each row is a full snapshot of the issue's current attempt, and the newest row
wins:

```json
{
  "version": 1,
  "issue": "ayode-institute/example-repository#42",
  "ticket": 1843,
  "kind": "author",
  "state": "active",
  "phase": "running",
  "requestedAt": "2026-12-21T00:00:00Z",
  "ts": "2026-12-21T00:02:31Z"
}
```

Eland writes a row on enqueue and on every transition of the current ticket:
claim, start, lease wait, dependency wait, needs-human, failure, completion,
cancellation, and the acceptance that turns an authoring ticket into a route
ticket. A transition that does not change the ticket, kind, state or phase
writes nothing. When an explicit new attempt supersedes an old ticket, the new
ticket is the projection from that moment; the superseded ticket's row remains as
history. A covered issue writes the projection on its umbrella's leaf, because
that is the leaf a reader follows `@pointer` to.

The projection is deliberately separate from the leaf's `@state` history: a
reader uses `@attempts` for the current attempt and `@state` for the last
completed step, so a new ticket is never masked by the previous attempt's
terminal record. It is a convenience for readers, not the durable queue:
`_index/@pendingLeases` remains the recoverable admission log, a failed
projection write is logged, and the next transition retries it. A restart
re-projects every recovered ticket on its first pass. A registry that is not a
Sassaby mount has no append selector, so the projection is disabled there rather
than writing a literal `@attempts[_count]` file nothing would read; Eland says so
in its log.

### Per-project board handlers

`projects` in the registry configuration lists checkout roots whose
`.agents/board/` the host may run. When `queue.ensure` is true, Eland composes
each root's enabled `transition-handlers.json` into
`<storageRoot>/.build/queue-handlers.json` and starts Nyala with that one
registry. A project whose `transition-map.json` sets `enabled: false` is skipped;
duplicate kinds are refused; a relative handler `program` resolves against the
project root. The project's `enqueue-transition.sh` is the per-route hook; the
route's frozen announcement selects it.

An entry admitted with `dependsOn` is `waiting-for-dependency` and is not
started. It carries the dependency reference, the terminal state that wakes it
(`wakeWhen`, normally `completed`) and `parkedAt`. The scheduler evaluates the
dependency on each scan and on terminal transitions, never continuously: a
completed dependency requeues the entry, an abandoned one moves it to
`needs-human` with the dependency reason, and a failed one moves it to `failed`.
A dependency with no recorded workflow state stays parked; Eland never infers a
state it did not read.

Readers accept the old tokens for one release and expose the mapped token as
`legacyState`; writers emit only the canonical values:

| Legacy | Canonical |
|---|---|
| `pending` | `queued` |
| `starting` | `active` (`phase=starting`) |
| `running` | `active` (`phase=running`) |
| `lease-pending` | `waiting-for-lease` |
| `lease pending` | `waiting-for-lease` |
| `done` | `completed` |
| `cancelled` | `abandoned` (flagged if no authorized actor) |

`waiting-for-lease` carries `pendingLease`, `heldBy`, `expiresAt` and
`retryCount`; `waiting-for-dependency` carries `dependsOn`, `wakeWhen` and
`parkedAt`; `needs-human` carries `question` and `finding`. These are attributes,
never states. A gate failure is `gateResult=failed` on `active` or `needs-human`,
never `gate-failed`.

`cancel_queue_entry` requires `actor` (`human:<identity>` or `policy:<name>`)
and `reason`; without them the cancel is refused. An agent proposal to abandon
writes `needs-human`; it cannot write `abandoned`. Eland also reads the writer's
`state/workflow.json` when a run exits and settles the queue entry from that
record before falling back to the lease snapshot. A terminal route settles the
issue's other active tickets in the same transition: `completed` when the route
completed, `abandoned` with the decision's actor and reason otherwise. Settlement
appends new rows; it never rewrites the log.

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
active tickets. A Hartebeest process that belonged to the superseded attempt
shares the run directory but started before the new ticket was requested, so it
is neither adopted as that ticket's run nor read as its result: the scheduler
launches the new attempt. A recovered ticket still adopts or settles against its
own run; an adopted run carries no start time, and a missing fact never excludes
it.

```sh
eland --launch-queue \
  --lease-store-root "$HOME/sassaby/registry/fleet" \
  --launch-interval 10s
```

`--launch-interval` (default 10s) controls the Kudu/queue pass.
`--launch-max-attempts` (default 5) and `--launch-retry-backoff` (default 30s)
bound start retries. A denied launch is retried; an entry that stopped on a
lease denial is re-queued as `waiting-for-lease`, not failed. A live Hartebeest
process is never started twice: on restart the recorded pid is checked and a
live process is adopted rather than relaunched.

## Local state and fallback

New leaves publish `state/liveness.json` and `state/supervision.json`, each a
single JSON object replaced atomically. Eland prefers those local files for the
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
not write it. Within an issue leaf, Eland writes only `@interventions`; its
admission queue is the separate `_index/@pendingLeases` collection, and terminal
ticket history is transferred to `logs/leases.jsonl`.

## Health rule

Eland trusts the established records rather than inventing a second timeout:

- `liveness.json.verdict` (or legacy `@liveness.verdict`) `== "working"` →
  **healthy**.
- `liveness.json.verdict == "stalled"` → **stalled**.
- `liveness.json.verdict == "dead"` → **dead**.
- A fresh `supervision.json.alive == false` → **dead**, even if the liveness
  snapshot says otherwise.
- A missing liveness record, a stale record, or an unknown verdict →
  **unobservable**.

A snapshot is stale after `--stale-after` (default 40 s, four 10-second
publications). Supervision is the independent death gate; liveness is the stuck
signal. `alive:true` alone does not prove the agent is working.

A dead instance is logged but never woken. An unobservable instance is logged
once and left alone; Eland does not guess or restart it.

## Wake rule

- Wake only on `stalled`; a fresh supervision row with `alive:false` makes the
  instance dead and suppresses the wake.
- Use Hartebeest's `steer` with `delivery: steer`; do not interrupt by default.
- One wake per stuck episode, then `--wake-cooldown` (default 10 minutes) before
  another wake while the instance remains stalled.
- A wake refusal is recorded and consumes the cooldown; Eland does not retry on
  every tick.
- A verdict that becomes healthy after `stalled` or `unobservable` records
  `recovered`; no successful wake is required.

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
  `stop-succeeded`, `stop-failed`, `adopted`, `lease-released`, `lease-held`,
  `lease-release-timeout`, `lease-release-bypassed`,
  `lease-release-unverified`.
- `outcome` is `issued` or `refused` for wake actions.
- `source` names the evidence family (`@liveness+@supervision`); `list_state`
  separately reports whether the current read came from `local` files, `legacy`
  Sassaby rows, or `mixed`.
- Only actions and transitions are logged; a healthy instance produces no row.

## MCP server

The monitor runs in the same process as a loopback MCP server:

```text
POST http://127.0.0.1:18090/mcp
```

It speaks MCP protocol `2025-06-18` over HTTP JSON-RPC, with `initialize`,
`notifications/initialized`, `ping`, `tools/list` and `tools/call`. The listener
binds loopback only; there is no authentication, matching the dispatcher's local
MCP surface. `--listen ""` disables MCP and leaves the monitor-only process.

`GET /` returns a small index naming the server, version, endpoint, Sassaby root
and storage root.

### Tools

| Tool | Arguments | Result |
|---|---|---|
| `list_state` | none | Full monitor state: daemon configuration including storage root, last scan, every Klipspringer `_live` instance with its state dir/source, and every Hartebeest run Eland started or adopted (`adopted: true`); includes the launch-queue status when `--launch-queue` is enabled |
| `list_instances` | none | Lightweight running Klipspringer list: `liveKey`, issue, step, instance, agent, `targetPid`/`supervisorPid`, verdict, leaf, `readyFile`, `stateDir`/`stateSource` |
| `start_instance` | `run` or `route`; optional `log_path`, `queue`, `issue`, `priority`, `requiredResources`, `operation`, `dependsOn`, `wakeWhen`, `newAttempt`, `reopen`, `provider_id`, `report`, `max_duration` | Starts one **Hartebeest** run, or enqueues it when `queue` is true |
| `list_queue` | none | Every ticket with canonical workflow state, phase, issue, required resources, blockers, position, attempts and workflow attributes; active entries come first and settled rows stay visible; `legacyState` names a mapped old token |
| `enqueue_run` | `run`; optional `issue`, `priority`, `requiredResources`, `log_path`, `operation`, `dependsOn`, `wakeWhen`, `newAttempt`, `reopen`, `provider_id`, `report`, `max_duration` | Enqueues a run resume; a duplicate active request for the issue returns the existing ticket, and an explicit new attempt supersedes it |
| `enqueue_route` | `route`; optional `issue`, `priority`, `requiredResources`, `log_path`, `operation`, `dependsOn`, `wakeWhen`, `newAttempt`, `reopen`, `provider_id`, `report`, `max_duration` | Enqueues a new accepted route; a duplicate active request for the issue returns the existing ticket, and an explicit new attempt supersedes it |
| `enqueue_issue` | `issue`, `prompt_file`, `cwd`, `config`, `machine`, `state_root`; optional `context_file`, `surface_manifest`, `provider_id`, `report`, `max_duration`, `priority`, `log_path`, `operation`, `dependsOn`, `wakeWhen`, `newAttempt`, `reopen` | Admits one issue for route authoring; on an accepted route it creates the route ticket for the same issue, and on a refusal it moves the authoring ticket to `needs-human` |
| `cancel_queue_entry` | `ticket`, `actor`, `reason` | Abandons one entry with an authorized decision; a live Hartebeest process must be stopped first |
| `stop_instances` | `live_keys`, `instances`, or `all`; optional `force` | Asks Hartebeest to stop the step, then reports whether the route's lease was released |
| `stop_runs` | `runs` or `all`; optional `force` | Stops Hartebeest runs by SIGINT, then reports whether the lease was released |

`start_instance` takes exactly one of:

- `run`: an absolute Hartebeest run directory, launched as `hartebeest resume --run ... --accept evidence`;
- `route`: an absolute accepted route file, launched as `hartebeest run --route ... --accept evidence`.

Route authoring is admitted through `enqueue_issue`; `start_instance` does not
start a plan directly.

Eland uses only the configured `--hartebeest` binary. It does not name
Klipspringer or the programs Hartebeest hands to it: that selection belongs to
Hartebeest's runtime policy (`~/.config/eland/runtime.json`). Eland does not
construct a Klipspringer run-config, wake an instance itself, or signal one:
Hartebeest owns the route, starts the Klipspringer step, and performs the steer
and stop. The command's stdout/stderr go to `log_path`, or to
`<run>/eland-hartebeest.log` / `<route>.eland.log` by default. Eland waits a
short startup grace, then returns the Hartebeest pid, mode, run/route, log path,
start time, and the leaf/issue when the run record names them. The Hartebeest
process survives an Eland exit.

`stop_instances` resolves each target through its `@session` ready row to the
ready file and asks Hartebeest to stop it; Hartebeest verifies the process is a
Klipspringer `run` and signals it. Eland logs `stop-issued` and
`stop-succeeded`/`stop-failed`, and suppresses the instance from the monitor
until the stop timeout plus five seconds.

`stop_runs` does the same for managed Hartebeest processes: it verifies the pid
is a Hartebeest `run`/`resume`/`plan`, sends SIGINT, waits, and optionally
SIGKILLs. Hartebeest handles SIGINT and SIGTERM as a normal stop, releases its
lease and journals `lease-release` before exiting.

Both stop paths check the consequence against the writer's `state/lease.json`
and Kudu when the run held a lease. A process that stopped with the lease still
held is reported as `lease-release-timeout`; a forced SIGKILL is
`lease-release-bypassed` with the TTL expiry; a Kudu query that cannot answer is
`lease-release-unverified`; a process that is still running keeps `lease-held`.
The structured result carries the lease id, resources, expiry and error, and the
intervention log records the same outcome. A plain `stopped` is never returned
for a stale lease.

Start and stop actions are appended to the same `@interventions` collection as
automatic wakes, with `source: "mcp"`.

At startup Eland adopts running Hartebeest `run`/`resume`/`plan` processes whose
run leaf is under `--sassaby-root`. It finds a `run`/`resume` from `--run`, or
from the journal lock the process holds for a route-started run, and a `plan`
from `--cwd` plus `--planning-issue`. Adoption records an `adopted` row in
`@interventions` and brings the process under `list_state` and `stop_runs`
without starting a duplicate writer. `list_state` marks an adopted run with
`adopted: yes`.

## Flags

| Flag | Default | Meaning |
|---|---|---|
| `--sassaby-root` | required unless `registryDirectory` is set in `registry.json` | Sassaby mount root containing `_live` |
| `--registry-config` | `~/.config/eland/registry.json` (honors `$XDG_CONFIG_HOME`) | registry mount configuration path |
| `--storage-root` | `~/eland` | clean absolute storage root holding `<project>/<issue>/state`; empty disables the derived path but keeps `@session.storage.stateDir` |
| `--listen` | `127.0.0.1:18090` | MCP HTTP listener; empty disables MCP |
| `--interval` | `30s` | scan cadence |
| `--stale-after` | `40s` | age after which a liveness/supervision row is unobservable |
| `--wake-cooldown` | `10m` | minimum interval between wakes for one stuck instance |
| `--command-timeout` | `15s` | timeout for one Hartebeest `steer` |
| `--hartebeest` | `hartebeest` | Hartebeest executable used for plan, run, resume, steer and stop |
| `--wake-text` | built-in prompt | literal wake text |
| `--start-grace` | `2s` | how long `start_instance` waits before reporting the Hartebeest process started |
| `--stop-timeout` | `30s` | how long a stop waits after SIGINT |
| `--launch-queue` | `false` | enable the recoverable pending-launch queue |
| `--launch-interval` | `10s` | how often the queue checks Kudu and starts an eligible entry |
| `--launch-max-attempts` | `5` | attempts before a queued launch is marked failed |
| `--launch-retry-backoff` | `30s` | base backoff after a failed queued launch |
| `--lease-store-root` | `<sassaby-root>/fleet` | mounted Kudu lease store used by admission and stop verification |
| `--once` | `false` | scan once and exit; does not serve MCP |

## Configuration files

Eland reads one file from the operator's config directory; every other input is a
flag. `registry.json` may be replaced with `--registry-config`.

| File | Read by | Purpose |
|---|---|---|
| `~/.config/eland/registry.json` | Eland | the Sassaby registry: `version` (must be 1), `registryDirectory`, optional `storageRoot` and `projects[]`, an optional `mount` block (`ensure`, `sassaby`, `sourceDirectory`, `controlSocket`, `maxPadding`, `maxBytes`, `waitSeconds`, `logPath`) and an optional `queue` block (`ensure`, `binary`, `storeRoot`, `concurrency`, `pidFile`, `logPath`, `waitMillis`). With `mount.ensure`, Eland starts the mount and waits for the kernel to report `fuse.sassaby`; without it, a non-mounted root is reported and Eland continues only when the operator manages the mount elsewhere. `queue.ensure` requires at least one project handler. |
| `~/.config/eland/runtime.json` | Hartebeest, from the same operator directory | the local runtime policy: `tmpRoot`, a `binaries` block (`klipspringer`, `blesbok`, `opencode`) and ordered `childEnvironment` entries. Optional; absent means the built-in defaults. |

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
- Eland does not author a route itself or invent a Klipspringer launch. An
  authoring ticket starts Hartebeest's route author; an accepted route continues
  as a route ticket. Eland wakes or stops the processes it was told to supervise,
  and starts Hartebeest runs.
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
