# Eland

Eland supervises the Klipspringer instances that currently hold a Sassaby live
claim. It watches their per-agent records on a repeating timer, wakes a live but
stalled instance through the established `klipspringer steer` path, and writes
every action it takes to the issue leaf as `@interventions`.

Eland is deliberately small. It does not dispatch work, own a queue or database,
assign trains or stacks, restart or kill processes, or scan run directories.

## The only input: the Sassaby root

```sh
eland --sassaby-root "$HOME/sassaby/registry"
```

Everything else comes from the registry:

```text
<sassaby-root>/_live/
    └── <project>-<8 digits>              worker claim
    └── <project>-<8 digits>-observer-…   observer claim
             │
             └── symlink → <sassaby-root>/<project>/<dd>/<dd>/<dd>/<dd>/<project>-<8 digits>
                              │
                              ├── @session       identity + readyFile control handle
                              ├── @liveness      working | stalled | dead, idleMs, progressSeq
                              ├── @supervision   independent process-table alive/dead
                              └── @interventions Eland's action log
```

For each entry in `_live`, Eland:

1. resolves the symlink to the issue leaf;
2. selects the newest `@session` ready row whose `liveKey` equals the link name;
3. selects the newest `@liveness` and `@supervision` row for that `instance`;
4. decides whether the instance is healthy, stalled, dead, or unobservable;
5. for a stalled, alive instance, runs:

   ```sh
   klipspringer steer --ready-file <@session.readyFile> --text "<wake>"
   ```

6. appends an `@interventions` row to the same leaf.

No run-tree scan, process-tree search, or ready-file discovery is performed. The
leaf is self-sufficient because the `@session` ready row records the absolute
`readyFile` the launcher supplied.

## Health rule

Eland trusts the established records rather than inventing a second timeout:

- `@liveness.verdict == "working"` → **healthy**.
- `@liveness.verdict == "stalled"` → **stalled**.
- `@liveness.verdict == "dead"` → **dead**.
- A fresh `@supervision.alive == false` → **dead**, even if the liveness row says
  otherwise.
- A missing `@liveness` row, a stale row, or an unknown verdict → **unobservable**.

A row is stale after `--stale-after` (default 40 s, four 10-second publications).
`@supervision` is the independent death gate; `@liveness` is the stuck signal.
`alive:true` alone does not prove the agent is working.

A dead instance is logged but never woken. An unobservable instance is logged
once and left alone; Eland does not guess or restart it.

## Wake rule

- Wake only on `stalled` and `alive`.
- Use `klipspringer steer` with `delivery: steer`; do not interrupt by default.
- One wake per stuck episode, then `--wake-cooldown` (default 10 minutes) before
  another wake while the instance remains stalled.
- A wake refusal is recorded and consumes the cooldown; Eland does not retry on
  every tick.
- A successful wake that is followed by a working verdict records `recovered`.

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
  `unobservable`.
- `outcome` is `issued` or `refused` for wake actions.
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

`GET /` returns a small index naming the server, version, endpoint and Sassaby
root.

### Tools

| Tool | Arguments | Result |
|---|---|---|
| `list_state` | none | Full monitor state: daemon configuration, last scan, every active or managed instance, verdict, idle time, last action, wake cooldown |
| `list_instances` | none | Lightweight running list: `live_key`, issue, step, instance, agent, pid, verdict, leaf, ready file, managed flag. `pid` is the Klipspringer supervisor; `agentPid` is the OpenCode process. |
| `start_instance` | `run_config`, optional `log_path` | Starts one Klipspringer run from an absolute version 1 run-config envelope and waits for readiness |
| `stop_instances` | `live_keys`, `instances`, or `all`; optional `force` | SIGINT to each Klipspringer supervisor, then optional SIGKILL after the stop timeout |

`start_instance` validates only what Eland depends on:

- `run_config` is a regular absolute file;
- the envelope is version 1 with `options` and `parameters` objects;
- `sassaby-root` equals Eland's root;
- `registry-leaf`, `issue-ref`, `step` and `ready-file` are present;
- `registry-leaf` is inside the Sassaby root and `issue-ref` is canonical.

It removes a stale ready file, starts the fixed `--klipspringer` binary with
`run --run-config`, and waits up to `--start-timeout` for the ready document. On
success it returns the pid, ready file, leaf, issue, step, instance/agent when
known, log path and start time. The child is not tied to the MCP request; it
keeps running if Eland exits.

`stop_instances` resolves each target through its `@session` ready row to the
ready file, reads the Klipspringer supervisor pid from it, verifies the pid's
command line is a Klipspringer `run`, and sends SIGINT. A successful stop appends
`stop-issued` and `stop-succeeded`; a failure appends `stop-failed`. The instance
is suppressed from the monitor until the stop timeout, so it cannot be woken
while it is shutting down. `force` sends SIGKILL only after SIGINT has failed to
stop it within `--stop-timeout`.

Start and stop actions are appended to the same `@interventions` collection as
automatic wakes, with `source: "mcp"`. On wake rows `targetPid` is the observed
agent; on start/stop rows it is the Klipspringer supervisor.

## Flags

| Flag | Default | Meaning |
|---|---|---|
| `--sassaby-root` | required | Sassaby mount root containing `_live` |
| `--listen` | `127.0.0.1:18090` | MCP HTTP listener; empty disables MCP |
| `--interval` | `30s` | scan cadence |
| `--stale-after` | `40s` | age after which a liveness/supervision row is unobservable |
| `--wake-cooldown` | `10m` | minimum interval between wakes for one stuck instance |
| `--command-timeout` | `15s` | timeout for one `klipspringer steer` |
| `--klipspringer` | `klipspringer` | Klipspringer executable |
| `--wake-text` | built-in prompt | literal wake text |
| `--start-timeout` | `30s` | how long `start_instance` waits for the ready file |
| `--stop-timeout` | `30s` | how long `stop_instances` waits after SIGINT |
| `--once` | `false` | scan once and exit; does not serve MCP |

## Build and check

```sh
make check     # gofmt, vet, tests, build
make build     # bin/eland
```

## Limits

- An instance with no `readyFile` in `@session` is logged as `wake-refused`; it
  cannot be steered from the registry alone.
- `start_instance` accepts only a run-config envelope, not individual
  issue/leaf/step arguments. The envelope must be a version 1 document with the
  agent-log fields (`registry-leaf`, `issue-ref`, `step`, `ready-file`). The old
  envelopes frozen before those fields existed cannot be started.
- A stale `@supervision` row is not evidence of death; Eland falls back to a
  fresh `@liveness` verdict and otherwise reports unobservable.
- Eland does not remove stale `_live` links; Blesbok owns the claim.
- Eland does not restart, kill, or re-plan an instance. Its only action is a
  steer.
- A leaf with worker and observer instances is handled by `liveKey` and
  `instance`; the newest row in a shared collection is never assumed to belong
  to the instance being judged.
