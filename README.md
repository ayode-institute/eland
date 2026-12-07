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

## Flags

| Flag | Default | Meaning |
|---|---|---|
| `--sassaby-root` | required | Sassaby mount root containing `_live` |
| `--interval` | `30s` | scan cadence |
| `--stale-after` | `40s` | age after which a liveness/supervision row is unobservable |
| `--wake-cooldown` | `10m` | minimum interval between wakes for one stuck instance |
| `--command-timeout` | `15s` | timeout for one `klipspringer steer` |
| `--klipspringer` | `klipspringer` | Klipspringer executable |
| `--wake-text` | built-in prompt | literal wake text |
| `--once` | `false` | scan once and exit |

## Build and check

```sh
make check     # gofmt, vet, tests, build
make build     # bin/eland
```

## Limits

- An instance with no `readyFile` in `@session` is logged as `wake-refused`; it
  cannot be steered from the registry alone.
- A stale `@supervision` row is not evidence of death; Eland falls back to a
  fresh `@liveness` verdict and otherwise reports unobservable.
- Eland does not remove stale `_live` links; Blesbok owns the claim.
- Eland does not restart, kill, or re-plan an instance. Its only action is a
  steer.
- A leaf with worker and observer instances is handled by `liveKey` and
  `instance`; the newest row in a shared collection is never assumed to belong
  to the instance being judged.
