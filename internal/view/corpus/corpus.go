// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package corpus builds a registry tree that exercises every acceptance
// scenario the contract names.
//
// The corpus exists so the contract has one set of bytes to be judged against.
// A producer implementing its own slice of the registry can run this tree
// through `oribi verify` and see the same answers a reader sees, instead of each
// side inventing its own fixture. It is deterministic: the same call produces
// byte-identical files, so a diff in a corpus file is a contract change.
package corpus

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Project is the repository the corpus's leaves belong to.
const Project = "blesbok"

// Host is the corpus's host name.
const Host = "corpus-host"

// Run is the corpus's run key, in the shape a supervisor records:
// <host>/<date>/<HHMMSSsffffffZ>-<pid>-<role>. It names the klipspringer run
// directory, which is what @supervision.run carries.
const Run = "corpus-host/20261205/000000s000000Z-500000-implementer"

// RunID is the Hartebeest run id the corpus's `@state` rows carry.
const RunID = "20261207T051450Z-4eeba38bc902119e"

// RerunFirstRun and RerunSecondRun are the two Hartebeest runs on the rerun leaf.
// The first reaches a terminal state; the second starts at `triaged` with a
// higher global seq.
const (
	RerunFirstRun  = "20261207T060000Z-1111111111111111"
	RerunSecondRun = "20261208T070000Z-2222222222222222"
)

// Duration is the round-trip time the corpus's stalled turn has been idle,
// chosen to be exactly the contract's default window.
const StalledIdleMs = 20 * 60 * 1000

// Issues names the corpus leaves. Each one is a scenario.
var Issues = struct {
	Umbrella          int64
	Covered           int64
	ToolArgsTurn      int64
	SilentTurn        int64
	UpstreamError     int64
	CallerCancel      int64
	SupervisorGone    int64
	NoLiveness        int64
	PointerChainHead  int64
	PointerChainMid   int64
	StaleLiveClaim    int64
	Healthy           int64
	NudgeDelivered    int64
	NudgeRefused      int64
	NeverHelped       int64
	BlesbokShape      int64
	SupervisorOnly    int64
	LegacyShape       int64
	StoppedLeaf       int64
	RouteHistory      int64
	ActionHelp        int64
	ActionOnly        int64
	RerunHistory      int64
	LeasePending      int64
	LeaseHeld         int64
	LeasePendingNoKey int64
	CurrentAttempt    int64
}{
	Umbrella:          7,
	Covered:           1,
	ToolArgsTurn:      2,
	SilentTurn:        3,
	UpstreamError:     4,
	CallerCancel:      5,
	SupervisorGone:    6,
	NoLiveness:        8,
	PointerChainHead:  9,
	PointerChainMid:   10,
	StaleLiveClaim:    11,
	Healthy:           12,
	NudgeDelivered:    13,
	NudgeRefused:      14,
	NeverHelped:       15,
	BlesbokShape:      16,
	SupervisorOnly:    17,
	LegacyShape:       18,
	StoppedLeaf:       19,
	RouteHistory:      20,
	ActionHelp:        21,
	ActionOnly:        22,
	RerunHistory:      23,
	LeasePending:      24,
	LeaseHeld:         25,
	LeasePendingNoKey: 26,
	CurrentAttempt:    27,
}

// Expectation names what a correct reader must conclude about a leaf.
type Expectation string

const (
	// ExpectWorking is the refusal that must not happen: a turn writing a large
	// tool-call argument is working.
	ExpectWorking Expectation = "working"
	// ExpectStalled is a turn that emitted nothing for the window.
	ExpectStalled Expectation = "stalled"
	// ExpectDead is an instance the contract reports as dead.
	ExpectDead Expectation = "dead"
	// ExpectUnmeasured is an instance nothing measured, whose process is alive.
	ExpectUnmeasured Expectation = "unmeasured"
	// ExpectLeasePending is a route whose writer recorded a blocked lease
	// acquisition. It is a route status, not a liveness verdict.
	ExpectLeasePending Expectation = "lease-pending"
)

// Case is one corpus scenario and the conclusion it demands.
type Case struct {
	Name        string
	Description string
	Issue       int64
	Expect      Expectation
	// Reason is the decide package's reason for a dead or stalled verdict.
	Reason string
	// Outcome is the turn classification expected for the provider scenarios.
	Outcome string
	// Subject is what a stalled refusal must be about: "agent" or "attempt".
	Subject string
	// RefusalQuotes is a string the refusal must contain verbatim.
	RefusalQuotes string
}

// Cases is the scenario list. It is the corpus's own documentation and the
// table a test drives.
func Cases() []Case {
	return []Case{
		{
			Name:        "refusal-that-must-not-happen",
			Description: "a turn writing 5,579 characters of tool-call arguments is working, never stalled",
			Issue:       Issues.ToolArgsTurn,
			Expect:      ExpectWorking,
			Reason:      "verdict-working",
		},
		{
			Name:        "silent-turn",
			Description: "a turn that emitted nothing for the window is stalled, with every counter unchanged",
			Issue:       Issues.SilentTurn,
			Expect:      ExpectStalled,
			Reason:      "verdict-stalled",
			Subject:     "agent",
		},
		{
			Name:          "nudge-delivered-and-ignored",
			Description:   "a step that was helped and did not respond: the refusal is about the agent",
			Issue:         Issues.NudgeDelivered,
			Expect:        ExpectStalled,
			Reason:        "verdict-stalled",
			Subject:       "agent",
			RefusalQuotes: "delivered, so the agent was helped and did not respond",
		},
		{
			Name:          "nudge-refused",
			Description:   "a nudge that never arrived: the refusal is about the attempt and quotes its reason",
			Issue:         Issues.NudgeRefused,
			Expect:        ExpectStalled,
			Reason:        "verdict-stalled",
			Subject:       "attempt",
			RefusalQuotes: "no live instance",
		},
		{
			Name:          "never-helped",
			Description:   "nothing tried to help, so the refusal is about the agent",
			Issue:         Issues.NeverHelped,
			Expect:        ExpectStalled,
			Reason:        "verdict-stalled",
			Subject:       "agent",
			RefusalQuotes: "no intervention was attempted",
		},
		{
			Name:        "upstream-error",
			Description: "an upstream terminal error is a provider failure, never idleness",
			Issue:       Issues.UpstreamError,
			Outcome:     "provider-failure",
		},
		{
			Name:        "caller-cancellation",
			Description: "a turn with no upstream terminal frame is a caller cancellation, never a provider failure",
			Issue:       Issues.CallerCancel,
			Outcome:     "caller-cancellation",
		},
		{
			Name:        "supervisor-wins",
			Description: "a working verdict under a supervisor reporting alive:false is dead",
			Issue:       Issues.SupervisorGone,
			Expect:      ExpectDead,
			Reason:      "supervisor-not-alive",
		},
		{
			Name:        "no-liveness-record",
			Description: "a leaf with neither a local snapshot nor a legacy row is unmeasured, never dead",
			Issue:       Issues.NoLiveness,
			Expect:      ExpectUnmeasured,
			Reason:      "no-liveness-record",
		},
		{
			Name:        "stale-live-claim",
			Description: "a killed instance leaves its link; the link survives and the target reads dead",
			Issue:       Issues.StaleLiveClaim,
			Expect:      ExpectDead,
			Reason:      "verdict-dead",
		},
		{
			Name:          "gateway-shape",
			Description:   "a leaf written in the gateway's own shape: `at`, a bare issue number, collection covers, and a terminal kind",
			Issue:         Issues.BlesbokShape,
			Expect:        ExpectStalled,
			Reason:        "verdict-stalled",
			Subject:       "unknown",
			RefusalQuotes: "not recorded",
		},
		{
			Name:        "supervisor-only",
			Description: "no @liveness row, but the supervisor reports the process alive: unmeasured, never dead",
			Issue:       Issues.SupervisorOnly,
			Expect:      ExpectUnmeasured,
			Reason:      "liveness-absent-supervisor-alive",
		},
		{
			Name:        "healthy",
			Description: "a well-formed leaf passes every invariant",
			Issue:       Issues.Healthy,
			Expect:      ExpectWorking,
			Reason:      "verdict-working",
		},
		{
			Name:        "route-history",
			Description: "an append-only @state history ends in a terminal row that names the result",
			Issue:       Issues.RouteHistory,
			Expect:      ExpectWorking,
			Reason:      "verdict-working",
		},
		{
			Name:          "wake-refused-is-a-help-attempt",
			Description:   "Eland's wake-refused is a failed help attempt even when lifecycle actions follow it",
			Issue:         Issues.ActionHelp,
			Expect:        ExpectStalled,
			Reason:        "verdict-stalled",
			Subject:       "attempt",
			RefusalQuotes: "no wake target",
		},
		{
			Name:          "lifecycle-actions-are-not-help",
			Description:   "start/stop/adopt action rows are displayed but are not nudge/steer help attempts",
			Issue:         Issues.ActionOnly,
			Expect:        ExpectStalled,
			Reason:        "verdict-stalled",
			Subject:       "agent",
			RefusalQuotes: "no intervention was attempted",
		},
		{
			Name:        "rerun-after-terminal",
			Description: "a second run starts at triaged with a higher seq after the first run's terminal row",
			Issue:       Issues.RerunHistory,
			Expect:      ExpectWorking,
			Reason:      "verdict-working",
		},
		{
			Name:          "lease-pending",
			Description:   "a route waiting for a held lease states the pending key and holder, not dead or suspended",
			Issue:         Issues.LeasePending,
			Expect:        ExpectLeasePending,
			Reason:        "lease-pending-recorded",
			RefusalQuotes: "build:global",
		},
		{
			Name:          "lease-pending-without-key",
			Description:   "a pending lease with no key reports the missing key rather than a blank or an inferred value",
			Issue:         Issues.LeasePendingNoKey,
			Expect:        ExpectLeasePending,
			Reason:        "lease-pending-recorded",
			RefusalQuotes: "no pending key",
		},
	}
}

// RegistryRoot returns the registry root inside a corpus storage tree, which is
// the path `oribi --root` takes: <dir>/registry.
func RegistryRoot(dir string) string { return filepath.Join(dir, "registry") }

// Write builds the whole corpus under dir, creating it if absent. The tree is
// the storage v2 hierarchy: the registry at <dir>/registry, and per-issue local
// state at <dir>/<project>/<issue>/state.
func Write(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	registryDir := RegistryRoot(dir)
	if err := os.MkdirAll(registryDir, 0o755); err != nil {
		return err
	}
	t := &tree{files: map[string][]string{}, plainFiles: map[string]string{}, storage: dir}

	// The umbrella first: nothing launches without an issue, and a covered issue
	// answers from the umbrella's leaf.
	t.leaf(Issues.Umbrella, leaf{
		liveness: &livenessRow{
			state: "thinking", progressSeq: 88, idleMs: 1200,
			sinceStart: map[string]int64{"reasoningChars": 4096, "contentChars": 0, "toolArgChars": 0, "endedToolCalls": 2, "turns": 1},
			verdict:    "working",
		},
		session: &sessionRow{kind: "ready", covers: []string{issueString(1), issueString(2)}},
		history: 2,
	})
	t.pointer(Issues.Covered, Issues.Umbrella)

	// The refusal that must not happen. Its newest @provider row is a delta, so a
	// reader that treats the last row as a finish row misclassifies it.
	t.leaf(Issues.ToolArgsTurn, leaf{
		liveness: &livenessRow{
			state: "tool_input", progressSeq: 412, idleMs: 5000,
			sinceStart: map[string]int64{"reasoningChars": 10963, "contentChars": 0, "toolArgChars": 5579, "endedToolCalls": 6, "turns": 0},
			verdict:    "working",
		},
		session: &sessionRow{kind: "ready"},
		tools:   &toolsRow{phase: "input", tool: "bash", inputCharsSoFar: 2216},
		provider: []any{
			map[string]any{"kind": "attempt", "attempt": 6, "provider": "openrouter", "route": "openrouter/gpt-luna-high",
				"model": "openai/gpt-6-luna", "profile": "gpt-luna-high", "effort": "high",
				"reqId": "gen_01M927", "promptTokens": 97107, "maxCompletionTokens": 64000},
			map[string]any{"kind": "delta", "reqId": "gen_01M927", "windowMs": 5000, "class": "tool_args", "chars": 125,
				"cumulative": map[string]int64{"reasoning": 10963, "content": 0, "toolArgs": 125}, "firstByteMs": 320, "gapMs": 12},
			map[string]any{"kind": "delta", "reqId": "gen_01M927", "windowMs": 5000, "class": "tool_args", "chars": 402,
				"cumulative": map[string]int64{"reasoning": 10963, "content": 0, "toolArgs": 5579}, "firstByteMs": 320, "gapMs": 14},
		},
	})

	t.leaf(Issues.SilentTurn, leaf{
		liveness: &livenessRow{
			state: "thinking", progressSeq: 900, idleMs: StalledIdleMs,
			sinceStart: map[string]int64{"reasoningChars": 0, "contentChars": 0, "toolArgChars": 0, "endedToolCalls": 0, "turns": 0},
			verdict:    "stalled",
		},
		session: &sessionRow{kind: "ready"},
	})
	// The collection exists and holds no attempt: the step was never helped.
	t.empty(filepath.Join(leafRel(Issues.SilentTurn), "@interventions"))

	// The two opposite duties, both with a misleading writer summary.
	t.leaf(Issues.UpstreamError, leaf{
		liveness: &livenessRow{state: "stopping", progressSeq: 1201, idleMs: 900,
			sinceStart: map[string]int64{"reasoningChars": 10963, "contentChars": 0, "toolArgChars": 5579, "endedToolCalls": 6, "turns": 0},
			verdict:    "dead"},
		session: &sessionRow{kind: "ready"},
		provider: []any{map[string]any{"kind": "finish", "reqId": "gen_01M927", "outcome": "error",
			"finishReason": "error", "failure": "partial_stream", "durationMs": 1693000,
			"chars":   map[string]int64{"reasoning": 10963, "content": 0, "toolArgs": 5579},
			"deduped": 0,
			"terminal": map[string]string{"kind": "error", "source": "upstream",
				"frameId": "gen-1796501261-abc", "provider": "Cohere", "model": "deepseek/deepseek-v4.1-flash-1017"},
		}},
	})

	t.leaf(Issues.CallerCancel, leaf{
		liveness: &livenessRow{state: "stopping", progressSeq: 77, idleMs: 4300,
			sinceStart: map[string]int64{"reasoningChars": 512, "contentChars": 0, "toolArgChars": 0, "endedToolCalls": 1, "turns": 0},
			verdict:    "dead"},
		session: &sessionRow{kind: "ready"},
		provider: []any{map[string]any{"kind": "finish", "reqId": "gen_01M928", "outcome": "partial",
			"failure": "parent_canceled", "durationMs": 61000,
			"chars":    map[string]int64{"reasoning": 512, "content": 0, "toolArgs": 0},
			"terminal": map[string]string{"kind": "none"},
		}},
	})

	t.leaf(Issues.SupervisorGone, leaf{
		liveness: &livenessRow{state: "thinking", progressSeq: 40, idleMs: 300,
			sinceStart: map[string]int64{"reasoningChars": 100}, verdict: "working"},
		session:     &sessionRow{kind: "ready"},
		supervision: &supervisionRow{alive: false},
	})

	t.leaf(Issues.NoLiveness, leaf{
		session: &sessionRow{kind: "ready"},
		lease:   &leaseRow{state: "none"},
	})

	t.leaf(Issues.PointerChainMid, leaf{})
	t.pointer(Issues.PointerChainHead, Issues.PointerChainMid)
	t.pointer(Issues.PointerChainMid, Issues.Umbrella)

	t.leaf(Issues.StaleLiveClaim, leaf{
		liveness: &livenessRow{state: "idle", progressSeq: 310, idleMs: 3600000,
			sinceStart: map[string]int64{"reasoningChars": 2000, "endedToolCalls": 3},
			verdict:    "dead"},
		// No `stop` row: the instance was killed, so the killed-instance case is
		// exactly a dead verdict with no stop.
		session: &sessionRow{kind: "ready"},
	})

	t.leaf(Issues.Healthy, leaf{
		liveness: &livenessRow{state: "thinking", progressSeq: 512, idleMs: 2100,
			sinceStart: map[string]int64{"reasoningChars": 9000, "contentChars": 1200, "toolArgChars": 400, "endedToolCalls": 4, "turns": 2},
			verdict:    "working"},
		session:     &sessionRow{kind: "ready"},
		tools:       &toolsRow{phase: "end", tool: "read", inputCharsSoFar: 0},
		supervision: &supervisionRow{alive: true},
		summary: &summaryRow{turns: 2, modelCalls: 3, toolCalls: 4, longestTurnMs: 210000,
			longestGapMs: 9000, tokens: map[string]int64{"prompt": 120000, "completion": 9000}},
		history: 2,
		provider: []any{map[string]any{"kind": "finish", "reqId": "gen_01M930", "outcome": "success",
			"finishReason": "stop", "durationMs": 42000,
			"chars":    map[string]int64{"reasoning": 9000, "content": 1200, "toolArgs": 400},
			"terminal": map[string]string{"kind": "stop", "source": "upstream", "frameId": "gen-ok-1"},
		}},
	})

	// §1.4 and §5.5: what was done to help, and what the refusal must then say.
	stalled := func() *livenessRow {
		return &livenessRow{
			state: "thinking", progressSeq: 640, idleMs: StalledIdleMs,
			sinceStart: map[string]int64{"reasoningChars": 2048, "contentChars": 0, "toolArgChars": 0, "endedToolCalls": 1, "turns": 1},
			verdict:    "stalled",
		}
	}
	t.leaf(Issues.NudgeDelivered, leaf{
		liveness: stalled(),
		session:  &sessionRow{kind: "ready"},
		interventions: []interventionRow{
			{
				kind: "nudge", source: "harness", delivery: "steer", outcome: "delivered",
				text: "You have completed 4 turns since your last checkpoint.", textDigest: "cf2691dc3f0a41b6",
			},
			// A lifecycle action after the help row: it is displayed, but it is not
			// the newest help attempt and must not change the refusal's subject.
			{action: "stop-issued", source: "eland", outcome: "issued", reason: "operator stop"},
		},
	})
	t.leaf(Issues.NudgeRefused, leaf{
		liveness: stalled(),
		session:  &sessionRow{kind: "ready"},
		interventions: []interventionRow{
			{
				kind: "nudge", source: "harness", delivery: "steer", outcome: "refused",
				reason: "no live instance",
				text:   "Re-read the plan and checkpoint.", textDigest: "91ab02feb5c7d118",
			},
			{action: "start-issued", source: "eland", outcome: "issued"},
		},
	})
	t.leaf(Issues.NeverHelped, leaf{
		liveness: stalled(),
		session:  &sessionRow{kind: "ready"},
	})
	// The collection exists and holds no attempt: that is "nothing tried",
	// which is a different statement from a collection that does not exist.
	t.empty(filepath.Join(leafRel(Issues.NeverHelped), "@interventions"))

	// One leaf in the shape the gateway writes today: `ts`, the full identity
	// header on every row, `collections` beside an umbrella-only `covers`, and a
	// terminal whose kind IS the provider's finish reason.
	blesbokLeaf := leafRel(Issues.BlesbokShape)
	chars := map[string]int64{"reasoning": 10963, "content": 0, "toolArgs": 5579}
	// Three instances have worked this issue: two that ended and the one that is
	// running now. A leaf is per issue, not per instance, so @session is the job's
	// history — one ready row per instance, one stop row when it ended.
	blesbokSession := func(instance, step, at string, pid int) map[string]any {
		return map[string]any{
			"v": 1, "ts": at, "issue": issueString(Issues.BlesbokShape), "run": Run, "host": Host,
			"step": step, "instance": instance, "agent": "implementer",
			"kind": "ready", "pid": pid, "leaf": "/srv/registry/" + blesbokLeaf,
			"collections": []string{"provider", "liveness", "session", "summary"},
			"liveLink":    true, "liveKey": filepath.Base(blesbokLeaf),
			"instructionDigest": strings.Repeat("b", 64),
			"envNames":          []string{"OPENROUTER_API_KEY"},
			"sassabyRoot":       "/srv/sassaby",
		}
	}
	t.raw(filepath.Join(blesbokLeaf, "@session"), blesbokSession("020500s000000Z-3027500", "planned-1", stamp(0), 3027500))
	t.raw(filepath.Join(blesbokLeaf, "@session"), map[string]any{
		"v": 1, "ts": stamp(0), "issue": issueString(Issues.BlesbokShape), "run": Run, "host": Host,
		"step": "planned-1", "instance": "020500s000000Z-3027500", "agent": "implementer",
		"kind": "stop", "reason": "shutdown", "exitCode": 0, "wallMs": 600000, "logFailures": 0,
	})
	t.raw(filepath.Join(blesbokLeaf, "@session"), blesbokSession("020510s000000Z-3027510", "implemented-1", stamp(0), 3027510))
	t.raw(filepath.Join(blesbokLeaf, "@session"), map[string]any{
		"v": 1, "ts": stamp(0), "issue": issueString(Issues.BlesbokShape), "run": Run, "host": Host,
		"step": "implemented-1", "instance": "020510s000000Z-3027510", "agent": "implementer",
		"kind": "stop", "reason": "shutdown", "exitCode": 0, "wallMs": 900000, "logFailures": 0,
	})
	t.raw(filepath.Join(blesbokLeaf, "@session"), blesbokSession("020552s212925Z-3027519", "verified-1", stamp(0), 3027519))
	t.raw(filepath.Join(blesbokLeaf, "@liveness"), map[string]any{
		"v": 1, "ts": stamp(0), "srcSeq": 1204,
		"issue": issueString(Issues.BlesbokShape), "run": Run, "host": Host,
		"step": "planned-1", "instance": "020552s212925Z-3027519", "agent": "implementer",
		"pid": 3027519, "sessionId": "ses_corpus", "state": "idle", "verdict": "stalled",
		"progressSeq": 412, "lastProgressAt": stamp(0), "idleMs": StalledIdleMs,
		"sinceStart": map[string]any{
			"reasoningChars": 10963, "contentChars": 0, "toolArgChars": 5579,
			"endedToolCalls": 6, "turns": 6, "frames": 2311,
		},
		"message": map[string]any{"turns": 2, "bytes": 252445,
			"partsByType": map[string]int64{"reasoning": 11472, "tool": 126814, "text": 0}},
		"model":       map[string]string{"provider": "openrouter", "model": "openai/gpt-6-luna", "effort": "high"},
		"logFailures": 0,
	})
	t.raw(filepath.Join(blesbokLeaf, "@provider"), map[string]any{
		"v": 1, "ts": stamp(0), "srcSeq": 1877,
		"issue": issueString(Issues.BlesbokShape), "run": Run, "host": Host,
		"step": "planned-1", "instance": "020552s212925Z-3027519", "agent": "implementer",
		"kind": "finish", "reqId": "gen_01M927", "chars": chars,
		"terminal": map[string]string{"kind": "stop", "source": "upstream", "frameId": "gen-ok-1",
			"provider": "Cohere", "model": "deepseek/deepseek-v4.1-flash-1017"},
	})
	t.raw(filepath.Join(blesbokLeaf, "@summary"), map[string]any{
		"v": 1, "ts": stamp(0), "srcSeq": 1878,
		"issue": issueString(Issues.BlesbokShape), "run": Run, "host": Host,
		"step": "planned-1", "instance": "020552s212925Z-3027519", "agent": "implementer",
		"turns": 2, "modelCalls": 3, "toolCalls": 4, "longestTurnMs": 210000, "longestGapMs": 9000,
		"tokens": map[string]int64{"prompt": 97107, "completion": 1200},
	})
	// Klipspringer's witness for the same instance: the process table, which the
	// agent cannot write for itself.
	t.raw(filepath.Join(blesbokLeaf, "@supervision"), map[string]any{
		"v": 1, "ts": stamp(0), "issue": issueString(Issues.BlesbokShape), "run": Run,
		"host": Host, "agent": "implementer", "step": "planned-1",
		"instance": "020552s212925Z-3027519", "pid": 3027519, "alive": true,
		"rssBytes": 91136, "cpuTicks": 42, "lastJournalSeq": 1204,
		"lastJournalAgeMs": 800, "openFiles": 11,
	})
	t.raw(filepath.Join(blesbokLeaf, "@tools"), map[string]any{
		"v": 1, "ts": stamp(0), "srcSeq": 901,
		"issue": issueString(Issues.BlesbokShape), "run": Run, "host": Host,
		"step": "planned-1", "instance": "020552s212925Z-3027519", "agent": "implementer",
		"callId": "call_7f1f", "tool": "patch", "phase": "input",
		"inputCharsSoFar": 2216, "elapsedMs": 597000, "source": "@liveness",
	})

	// One leaf in the shape the writers used before they converged: `at` for the
	// timestamp, a bare issue number, `covers` naming collections because
	// `collections` did not exist, and a boolean `treeKilled`. Rows already on disk
	// stay readable.
	legacyLeaf := leafRel(Issues.LegacyShape)
	t.raw(filepath.Join(legacyLeaf, "@session"), map[string]any{
		"v": 1, "at": stamp(0), "srcSeq": 2,
		"kind": "ready", "issue": Issues.LegacyShape, "leaf": "/srv/registry/" + legacyLeaf,
		"covers": []string{"provider", "liveness", "session", "summary"},
		"step":   "planned-1", "instance": "020552s212925Z-3027519",
		"instructionDigest": strings.Repeat("b", 64),
		"envNames":          []string{"OPENROUTER_API_KEY"},
		"sassabyRoot":       "/srv/sassaby",
	})
	t.raw(filepath.Join(legacyLeaf, "@liveness"), map[string]any{
		"v": 1, "at": stamp(0), "srcSeq": 1203, "state": "idle", "verdict": "stalled",
		"sinceStart": map[string]any{"reasoningChars": 10000, "contentChars": 0,
			"toolArgChars": 5000, "progressSeq": 411, "frames": 2300},
		"completedTurns": 5, "idleMs": StalledIdleMs - 10000, "logFailures": 0, "liveLink": true,
	})
	t.raw(filepath.Join(legacyLeaf, "@liveness"), map[string]any{
		"v": 1, "at": stamp(10), "srcSeq": 1204, "state": "idle", "verdict": "stalled",
		"sinceStart": map[string]any{"reasoningChars": 10963, "contentChars": 0,
			"toolArgChars": 5579, "progressSeq": 412, "frames": 2311},
		"completedTurns": 6, "idleMs": StalledIdleMs, "logFailures": 0, "liveLink": true,
	})
	t.raw(filepath.Join(legacyLeaf, "@provider"), map[string]any{
		"v": 1, "at": stamp(0), "srcSeq": 1877, "kind": "finish", "reqId": "gen_01M927",
		"chars":    chars,
		"terminal": map[string]string{"kind": "stop", "source": "upstream"},
	})

	// One leaf that has stopped, with the stop row's tree kill recorded as a count.
	stoppedLeaf := leafRel(Issues.StoppedLeaf)
	t.raw(filepath.Join(stoppedLeaf, "@session"), map[string]any{
		"v": 1, "ts": stamp(0), "issue": issueString(Issues.StoppedLeaf), "run": Run, "host": Host,
		"step": "planned-1", "instance": "020552s212925Z-3027519", "agent": "implementer",
		"kind": "ready", "pid": 3027519, "collections": []string{"provider", "liveness", "session", "summary"},
		"liveLink": true, "instructionDigest": strings.Repeat("b", 64),
		"envNames": []string{}, "sassabyRoot": "/srv/sassaby",
	})
	t.raw(filepath.Join(stoppedLeaf, "@session"), map[string]any{
		"v": 1, "ts": stamp(1), "issue": issueString(Issues.StoppedLeaf), "run": Run, "host": Host,
		"step": "planned-1", "instance": "020552s212925Z-3027519", "agent": "implementer",
		"kind": "stop", "reason": "shutdown", "exitCode": 0, "wallMs": 1800000,
		"treeKilled": 2, "logFailures": 0,
	})
	t.raw(filepath.Join(stoppedLeaf, "@liveness"), map[string]any{
		"v": 1, "ts": stamp(0), "issue": issueString(Issues.StoppedLeaf), "run": Run, "host": Host,
		"step": "planned-1", "instance": "020552s212925Z-3027519", "agent": "implementer",
		"state": "stopping", "verdict": "working", "progressSeq": 90, "lastProgressAt": stamp(0),
		"sinceStart": map[string]any{"reasoningChars": 100, "contentChars": 0, "toolArgChars": 0,
			"endedToolCalls": 0, "turns": 1, "frames": 10},
		"idleMs": 0, "logFailures": 0,
	})

	// A leaf with no @liveness row whose supervisor reports the process alive: the
	// shape every launched run has today, and the one that must never read dead.
	t.raw(filepath.Join(leafRel(Issues.SupervisorOnly), "@supervision"), map[string]any{
		"v": 1, "ts": stamp(0), "agent": "implementer", "step": "",
		"instance": "020552s212925Z-3027519", "pid": 3330625, "alive": true,
		"rssBytes": 11767808, "cpuTicks": 0, "lastJournalSeq": 0,
		"lastJournalAgeMs": 0, "openFiles": 7,
	})

	// The storage v2 route history: three transitions that chain from-to, the last
	// one terminal, with the decision and the evidence that produced it.
	t.leaf(Issues.RouteHistory, leaf{
		liveness: &livenessRow{
			state: "thinking", progressSeq: 700, idleMs: 800,
			sinceStart: map[string]int64{"reasoningChars": 4000, "contentChars": 100, "endedToolCalls": 3, "turns": 1},
			verdict:    "working",
		},
		session: &sessionRow{kind: "ready"},
		states: []routeRow{
			{seq: 1, from: "planned", to: "implemented-1", outcome: "completed", durationMs: 120000},
			{seq: 2, from: "implemented-1", to: "feature-reviewed", outcome: "completed",
				decision: "request_changes", reason: "feature-review.verdict=request_changes",
				durationMs: 90000, evidence: []string{"evidence/" + RunID + "/feature-review.verdict"}},
			{seq: 3, from: "feature-reviewed", to: "done", outcome: "completed", terminal: true},
		},
		interventions: []interventionRow{
			{action: "start-issued", source: "eland", outcome: "issued"},
			{
				kind: "nudge", source: "harness", delivery: "steer", outcome: "delivered",
				text: "Checkpoint before the next turn.", textDigest: "cf2691dc3f0a41b6",
			},
			{action: "wake-issued", source: "eland", outcome: "issued"},
			{action: "adopted", source: "eland", outcome: "adopted"},
		},
	})
	// The same leaf's telemetry lives under the run's telemetry directory, not
	// in Sassaby. The reader must keep the turn, summary and tool detail from it.
	telemetryCommon := func(second int) map[string]any {
		return map[string]any{
			"v": 1, "ts": stamp(second), "issue": issueString(Issues.RouteHistory), "run": RunID,
			"host": Host, "step": "step-20", "instance": "063005s000000Z-500020",
			"agent": "implementer",
		}
	}
	t.plainLines(filepath.Join(runDirRel(Issues.RouteHistory), "telemetry", "provider.jsonl"),
		mergeRows(telemetryCommon(0), map[string]any{
			"kind": "attempt", "attempt": 1, "provider": "openrouter",
			"route": "openrouter/gpt-luna-high", "model": "openai/gpt-6-luna", "reqId": "gen_corpus_20",
		}),
		mergeRows(telemetryCommon(10), map[string]any{
			"kind": "delta", "reqId": "gen_corpus_20", "windowMs": 5000, "class": "content",
			"chars": 100, "cumulative": map[string]int64{"reasoning": 0, "content": 100, "toolArgs": 0},
		}),
		mergeRows(telemetryCommon(20), map[string]any{
			"kind": "finish", "reqId": "gen_corpus_20", "outcome": "success", "finishReason": "stop",
			"durationMs": 21000,
			"chars":      map[string]int64{"reasoning": 0, "content": 100, "toolArgs": 0},
			"terminal":   map[string]string{"kind": "stop", "source": "upstream", "frameId": "gen-corpus-20"},
		}),
	)
	t.plainLines(filepath.Join(runDirRel(Issues.RouteHistory), "telemetry", "summary.jsonl"),
		mergeRows(telemetryCommon(20), map[string]any{
			"turns": 2, "modelCalls": 3, "toolCalls": 4, "longestTurnMs": 21000, "longestGapMs": 900,
			"tokens": map[string]int64{"prompt": 1000, "completion": 100},
			"chars":  map[string]int64{"reasoning": 0, "content": 100, "toolArgs": 0},
		}),
	)
	t.plainLines(filepath.Join(runDirRel(Issues.RouteHistory), "telemetry", "tools.jsonl"),
		mergeRows(telemetryCommon(20), map[string]any{
			"callId": "call_corpus_20", "tool": "read", "phase": "end",
			"status": "ok", "durationMs": 1200, "outputBytes": 42, "exitCode": 0,
		}),
	)

	// Eland's help action that failed, with a newer lifecycle action after it:
	// the collection is mixed, and the newest HELP row is the wake-refused one.
	t.leaf(Issues.ActionHelp, leaf{
		liveness: stalled(),
		session:  &sessionRow{kind: "ready"},
		interventions: []interventionRow{
			{action: "start-issued", source: "eland", outcome: "issued"},
			{action: "wake-refused", source: "eland", outcome: "refused", reason: "no wake target"},
			{action: "adopted", source: "eland", outcome: "adopted"},
		},
	})

	// Lifecycle actions only. They are recorded and displayed, but none is a
	// nudge/steer help attempt: the collection exists and nothing tried to help.
	t.leaf(Issues.ActionOnly, leaf{
		liveness: stalled(),
		session:  &sessionRow{kind: "ready"},
		interventions: []interventionRow{
			{action: "start-issued", source: "eland", outcome: "issued"},
			{action: "adopted", source: "eland", outcome: "adopted"},
			{action: "stop-issued", source: "eland", outcome: "issued"},
		},
	})

	// One issue, two runs. The first reaches a terminal row; the second starts at
	// a different route state with a higher global seq. The history is per issue,
	// not one continuous route.
	t.leaf(Issues.RerunHistory, leaf{
		liveness: &livenessRow{
			state: "thinking", progressSeq: 900, idleMs: 400,
			sinceStart: map[string]int64{"reasoningChars": 500, "contentChars": 50, "endedToolCalls": 1, "turns": 0},
			verdict:    "working",
		},
		session: &sessionRow{kind: "ready"},
		states: []routeRow{
			{seq: 1, run: RerunFirstRun, from: "planned", to: "implemented-1", outcome: "completed"},
			{seq: 2, run: RerunFirstRun, from: "implemented-1", to: "archived", outcome: "completed", terminal: true},
			{seq: 9, run: RerunSecondRun, from: "triaged", to: "implemented-1", outcome: "completed"},
		},
	})

	// A route waiting for a held lease. There is no running instance, so the
	// liveness decision is unmeasured; the writer's lease row is what makes the
	// route's own status readable.
	t.leaf(Issues.LeasePending, leaf{
		session: &sessionRow{kind: "ready"},
		lease: &leaseRow{
			state: "lease-pending",
			pending: &leasePendingRow{
				keys: []string{"build:global", "stack:development/example/blue"},
				blockers: []leaseBlockerRow{
					{
						resource: "build:global", leaseID: "lse_other", producer: "hartebeest",
						subject: "example-org/example-project#9", run: "run-other",
						expiresAt: stamp(1800), fence: 20,
					},
					{
						resource: "stack:development/example/blue", leaseID: "lse_stack", producer: "hartebeest",
						subject: "example-org/example-project#9", run: "run-other",
						expiresAt: stamp(1800), fence: 21,
					},
				},
				ticketID: "tkt_queue", position: 1, waitersAhead: 1, ticketExpiresAt: stamp(1800),
				tickets: []leaseQueueTicketRow{{
					keys:     []string{"build:global", "stack:development/example/blue"},
					ticketID: "tkt_queue", position: 1, waitersAhead: 1, expiresAt: stamp(1800),
				}},
				attempt: 3, since: stamp(0), deadline: stamp(1800),
			},
		},
	})
	t.leaf(Issues.LeaseHeld, leaf{
		liveness: &livenessRow{
			state: "thinking", progressSeq: 12, idleMs: 500,
			sinceStart: map[string]int64{"reasoningChars": 1200, "contentChars": 0, "endedToolCalls": 1, "turns": 0},
			verdict:    "working",
		},
		session: &sessionRow{kind: "ready"},
		lease: &leaseRow{
			state: "held", leaseID: "lse_ours",
			keys:       []string{"build:global", "stack:development/example/blue"},
			acquiredAt: stamp(0), expiresAt: stamp(1800),
		},
	})
	t.leaf(Issues.LeasePendingNoKey, leaf{
		session: &sessionRow{kind: "ready"},
		lease: &leaseRow{
			state: "lease-pending",
			pending: &leasePendingRow{
				attempt: 1, since: stamp(0), deadline: stamp(1800),
			},
		},
	})

	// A new attempt on an issue whose last route stopped. The leaf's `@state` is
	// the last completed step; `@attempts` is the ticket that is running now, and
	// a reader must not let the stopped row mask it.
	t.leaf(Issues.CurrentAttempt, leaf{
		liveness: &livenessRow{
			state: "thinking", progressSeq: 950, idleMs: 300,
			sinceStart: map[string]int64{"reasoningChars": 800, "contentChars": 0, "endedToolCalls": 1, "turns": 0},
			verdict:    "working",
		},
		session: &sessionRow{kind: "ready"},
		states: []routeRow{
			{seq: 1, from: "planning", to: "planning", outcome: "stopped", reason: "the plan was refused"},
		},
		attempt: &attemptRow{
			ticket: 78, kind: "author", state: "implemented", stateKind: "work", status: "running",
			requestedAt: stamp(1800), ts: stamp(1810),
		},
	})

	// The index is written by the launcher; every instance it names is indexed.
	for _, number := range []int64{
		Issues.Umbrella, Issues.Covered, Issues.ToolArgsTurn, Issues.SilentTurn,
		Issues.UpstreamError, Issues.CallerCancel, Issues.SupervisorGone, Issues.NoLiveness,
		Issues.PointerChainHead, Issues.PointerChainMid, Issues.StaleLiveClaim, Issues.Healthy,
		Issues.NudgeDelivered, Issues.NudgeRefused, Issues.NeverHelped, Issues.BlesbokShape, Issues.SupervisorOnly, Issues.LegacyShape, Issues.StoppedLeaf,
		Issues.RouteHistory, Issues.ActionHelp, Issues.ActionOnly, Issues.RerunHistory,
		Issues.LeasePending, Issues.LeaseHeld, Issues.LeasePendingNoKey, Issues.CurrentAttempt,
	} {
		rel := leafRel(number)
		t.add(filepath.Join("_index", "@agents"), map[string]any{
			"v": 1, "run": Run, "agent": "implementer", "step": fmt.Sprintf("step-%d", number),
			"instance": fmt.Sprintf("063005s000000Z-%d", 500000+number), "leaf": rel, "host": Host, "ts": stamp(0),
		})
	}
	t.add(filepath.Join("_index", "@runs"), map[string]any{
		"v": 1, "run": Run, "host": Host, "ts": stamp(0), "leaves": allLeafRels(),
	})

	// `_live` holds every instance that is ready and has not stopped. The killed
	// instance keeps its link: that is the stale claim the next launch repairs.
	t.live(Issues.Umbrella, true)
	t.live(Issues.ToolArgsTurn, true)
	t.live(Issues.SilentTurn, true)
	t.live(Issues.SupervisorGone, true)
	t.live(Issues.NoLiveness, true)
	t.live(Issues.StaleLiveClaim, true)
	t.live(Issues.Healthy, true)
	t.live(Issues.NudgeDelivered, true)
	t.live(Issues.NudgeRefused, true)
	t.live(Issues.NeverHelped, true)
	t.live(Issues.BlesbokShape, true)
	t.live(Issues.SupervisorOnly, true)
	t.live(Issues.LegacyShape, true)
	t.live(Issues.LeasePending, true)
	t.live(Issues.LeaseHeld, true)
	t.live(Issues.LeasePendingNoKey, true)
	t.live(Issues.CurrentAttempt, true)

	return t.flush(registryDir, dir)
}

// allLeafRels lists every leaf the corpus writes, for the run index.
func allLeafRels() []string {
	return []string{
		leafRel(Issues.Umbrella), leafRel(Issues.Covered), leafRel(Issues.ToolArgsTurn),
		leafRel(Issues.SilentTurn), leafRel(Issues.UpstreamError), leafRel(Issues.CallerCancel),
		leafRel(Issues.SupervisorGone), leafRel(Issues.NoLiveness), leafRel(Issues.PointerChainHead),
		leafRel(Issues.PointerChainMid), leafRel(Issues.StaleLiveClaim), leafRel(Issues.Healthy),
		leafRel(Issues.NudgeDelivered), leafRel(Issues.NudgeRefused), leafRel(Issues.NeverHelped),
		leafRel(Issues.BlesbokShape), leafRel(Issues.SupervisorOnly),
		leafRel(Issues.LegacyShape), leafRel(Issues.StoppedLeaf), leafRel(Issues.RouteHistory),
		leafRel(Issues.ActionHelp), leafRel(Issues.ActionOnly), leafRel(Issues.RerunHistory),
		leafRel(Issues.LeasePending), leafRel(Issues.LeaseHeld), leafRel(Issues.LeasePendingNoKey),
		leafRel(Issues.CurrentAttempt),
	}
}

type livenessRow struct {
	state       string
	progressSeq uint64
	idleMs      int64
	sinceStart  map[string]int64
	verdict     string
}

type sessionRow struct {
	kind   string
	covers []string
}

type toolsRow struct {
	phase           string
	tool            string
	inputCharsSoFar int64
}

type supervisionRow struct {
	alive bool
}

type summaryRow struct {
	turns, modelCalls, toolCalls, longestTurnMs, longestGapMs int64
	tokens                                                    map[string]int64
}

// routeRow is one `@state` transition in the corpus.
type routeRow struct {
	seq        uint64
	run        string
	from, to   string
	outcome    string
	decision   string
	reason     string
	durationMs int64
	evidence   []string
	terminal   bool
}

// attemptRow is Eland's current-attempt projection for a corpus leaf. It is the
// ticket that is queued or running now, not a route transition.
type attemptRow struct {
	ticket      uint64
	kind        string
	state       string
	stateKind   string
	status      string
	requestedAt string
	ts          string
}

type leaf struct {
	liveness    *livenessRow
	session     *sessionRow
	lease       *leaseRow
	tools       *toolsRow
	supervision *supervisionRow
	summary     *summaryRow
	provider    []any
	// interventions are the attempts to correct this step, in issue order.
	interventions []interventionRow
	// states are the route transitions, oldest first. A new-contract leaf with no
	// explicit history gets one transition, so the current route state is always
	// recorded.
	states []routeRow
	// attempt is Eland's current-attempt projection: the ticket that is queued or
	// running now, separate from the route history in states.
	attempt *attemptRow
	// legacy keeps this leaf on the pre-v2 contract, local state and @state
	// absent and @liveness/@supervision written as before.
	legacy bool
	// history is the number of preceding `@liveness` rows to write, ten seconds
	// apart, so the cadence rule is exercised rather than assumed.
	history int
}

// leaseRow is the writer's route-level lease snapshot for a corpus leaf.
type leaseRow struct {
	state      string
	leaseID    string
	keys       []string
	acquiredAt string
	expiresAt  string
	pending    *leasePendingRow
}

type leasePendingRow struct {
	keys            []string
	blockers        []leaseBlockerRow
	tickets         []leaseQueueTicketRow
	ticketID        string
	position        int
	waitersAhead    int
	ticketExpiresAt string
	attempt         int
	since           string
	deadline        string
}

type leaseQueueTicketRow struct {
	keys         []string
	ticketID     string
	position     int
	waitersAhead int
	expiresAt    string
}

type leaseBlockerRow struct {
	resource  string
	leaseID   string
	producer  string
	subject   string
	run       string
	instance  string
	expiresAt string
	fence     uint64
}

// interventionRow is one attempt to correct a running step, in either the
// contract's kind vocabulary or Eland's action vocabulary.
type interventionRow struct {
	kind        string
	action      string
	source      string
	delivery    string
	outcome     string
	reason      string
	text        string
	textDigest  string
	interrupted bool
}

// tree accumulates rows per file and writes them with the store's metadata
// trailer. Plain files are the storage tree's JSON snapshots, written without a
// trailer because they are not collections.
type tree struct {
	files      map[string][]string
	plainFiles map[string]string
	storage    string
}

func issueString(number int64) string {
	return fmt.Sprintf("ayode-institute/%s#%d", Project, number)
}

// leafRel is the leaf path relative to the root, as the declared geometry
// produces it. It is duplicated here rather than imported so the corpus can be
// written by a producer that does not import this module.
func leafRel(number int64) string {
	padded := fmt.Sprintf("%08d", number)
	return strings.Join([]string{
		Project, padded[0:2], padded[2:4], padded[4:6], padded[6:8],
		Project + "-" + padded,
	}, "/")
}

// stamp renders a UTC timestamp offset seconds from the corpus epoch.
func stamp(seconds int) string {
	return fmt.Sprintf("2026-12-05T00:%02d:%02dZ", seconds/60, seconds%60)
}

func (t *tree) add(rel string, row any) {
	encoded, err := json.Marshal(row)
	if err != nil {
		panic(err)
	}
	t.files[rel] = append(t.files[rel], string(encoded))
}

// raw adds a row exactly as given, for a leaf that must be written in a
// producer's own shape rather than the contract's.
func (t *tree) raw(rel string, row any) { t.add(rel, row) }

// plain records a storage-tree JSON snapshot, written without a metadata
// trailer because it is a replaced file, not an append-only collection.
func (t *tree) plain(rel string, row any) {
	encoded, err := json.Marshal(row)
	if err != nil {
		panic(err)
	}
	t.plainFiles[rel] = string(encoded) + "\n"
}

// plainLines records a JSONL file of rows, written without a metadata trailer.
func (t *tree) plainLines(rel string, rows ...any) {
	var out strings.Builder
	for _, row := range rows {
		encoded, err := json.Marshal(row)
		if err != nil {
			panic(err)
		}
		out.Write(encoded)
		out.WriteByte('\n')
	}
	t.plainFiles[rel] = out.String()
}

// empty creates a collection that exists and holds no row. That is a different
// statement from a collection that does not exist, and the reader must be able
// to tell them apart.
func (t *tree) empty(rel string) {
	if _, present := t.files[rel]; !present {
		t.files[rel] = nil
	}
}

func (t *tree) pointer(covered, umbrella int64) {
	t.add(filepath.Join(leafRel(covered), "@pointer"), map[string]any{
		"v": 1, "issue": issueString(covered), "umbrella": issueString(umbrella), "leaf": leafRel(umbrella),
	})
}

// mergeRows overlays extra on base and returns base.
func mergeRows(base map[string]any, extra map[string]any) map[string]any {
	for key, value := range extra {
		base[key] = value
	}
	return base
}

// storageRefs is the `@session.storage` object a new-contract ready row carries.
func (t *tree) storageRefs(number int64) map[string]any {
	issueDir := filepath.Join(t.storage, Project, strconv.FormatInt(number, 10))
	runDir := filepath.Join(issueDir, "logs", RunID)
	return map[string]any{
		"root":        t.storage,
		"issueDir":    issueDir,
		"runDir":      runDir,
		"logDir":      runDir,
		"plansDir":    filepath.Join(issueDir, "plans", RunID),
		"evidenceDir": filepath.Join(issueDir, "evidence", RunID),
		"stateDir":    filepath.Join(issueDir, "state"),
	}
}

// stateDirRel is the issue's local state directory, relative to the storage
// root.
func stateDirRel(number int64) string {
	return filepath.Join(Project, strconv.FormatInt(number, 10), "state")
}

// runDirRel is the issue's run directory, relative to the storage root.
func runDirRel(number int64) string {
	return filepath.Join(Project, strconv.FormatInt(number, 10), "logs", RunID)
}

func (t *tree) leaf(number int64, rows leaf) {
	rel := leafRel(number)
	common := func(step string) map[string]any {
		return map[string]any{
			"v": 1, "srcSeq": 1, "ts": stamp(0), "issue": issueString(number), "run": Run,
			"host": Host, "step": step, "instance": fmt.Sprintf("063005s000000Z-%d", 500000+number),
			"agent": "implementer",
		}
	}
	merge := mergeRows
	step := fmt.Sprintf("step-%d", number)

	// A leaf is on the v2 contract when it has a run to describe and carries no
	// telemetry collection: liveness and supervision are local snapshots, route
	// history is @state, and provider/tools/summary belong under the storage tree.
	// A leaf with any of those collections stays legacy so the suite keeps
	// exercising the fallback the reader must still serve.
	newContract := !rows.legacy && t.storage != "" && (rows.liveness != nil || rows.session != nil) &&
		rows.tools == nil && rows.summary == nil && len(rows.provider) == 0

	livenessObject := func(sequence uint64, second int, idle int64) map[string]any {
		return merge(common(step), map[string]any{
			"ts": stamp(second), "pid": 500000 + number, "sessionId": "ses_corpus",
			"state": rows.liveness.state, "progressSeq": sequence,
			"lastProgressAt": stamp(second), "idleMs": idle,
			"sinceStart":  rows.liveness.sinceStart,
			"message":     map[string]any{"turns": 1, "bytes": 1000, "partsByType": map[string]int64{"reasoning": 1}},
			"model":       map[string]string{"provider": "openrouter", "model": "openai/gpt-6-luna", "effort": "high"},
			"logFailures": 0, "verdict": rows.liveness.verdict,
		})
	}
	supervisionObject := func(alive bool) map[string]any {
		return map[string]any{
			"v": 1, "ts": stamp(0), "issue": issueString(number), "run": Run,
			"host": Host, "agent": "implementer", "step": step,
			"instance": fmt.Sprintf("063005s000000Z-%d", 500000+number),
			"pid":      500000 + number, "alive": alive,
			"rssBytes": 91136, "cpuTicks": 42, "lastJournalSeq": 1204,
			"lastJournalAgeMs": 800, "openFiles": 11,
		}
	}

	if rows.liveness != nil {
		if newContract {
			// One local snapshot, replaced atomically by the writer. It carries the
			// same shape as the @liveness row it replaces.
			t.plain(filepath.Join(stateDirRel(number), "liveness.json"),
				livenessObject(rows.liveness.progressSeq, rows.history*10, rows.liveness.idleMs))
		} else {
			emit := func(sequence uint64, second int, idle int64) {
				t.add(filepath.Join(rel, "@liveness"), livenessObject(sequence, second, idle))
			}
			// Preceding rows ten seconds apart, so the cadence rule is measured
			// against real rows rather than declared satisfied.
			for i := 0; i < rows.history; i++ {
				emit(rows.liveness.progressSeq-uint64(rows.history-i), i*10, 0)
			}
			emit(rows.liveness.progressSeq, rows.history*10, rows.liveness.idleMs)
		}
	}
	if rows.session != nil {
		storage := map[string]any(nil)
		if newContract {
			storage = t.storageRefs(number)
		}
		// A leaf is per issue, so a second instance on the same step appends its own
		// ready row: the collection is the job's history, not only its present. One
		// earlier instance that ended, then the current one.
		if rows.liveness != nil {
			earlier := fmt.Sprintf("063005s000000Z-%d", 400000+number)
			ready := map[string]any{"kind": "ready", "instance": earlier, "pid": 400000 + number}
			if storage != nil {
				ready["storage"] = storage
			}
			t.add(filepath.Join(rel, "@session"), merge(common(step), ready))
			t.add(filepath.Join(rel, "@session"), merge(common(step), map[string]any{
				"kind": "stop", "instance": earlier, "reason": "shutdown",
				"exitCode": 0, "wallMs": 600000, "logFailures": 0,
			}))
		}
		session := map[string]any{"kind": rows.session.kind}
		if len(rows.session.covers) > 0 {
			session["covers"] = rows.session.covers
		}
		if storage != nil {
			session["storage"] = storage
		}
		t.add(filepath.Join(rel, "@session"), merge(common(step), session))
	}
	if rows.tools != nil {
		t.add(filepath.Join(rel, "@tools"), merge(common(step), map[string]any{
			"tool": rows.tools.tool, "callId": "call_corpus", "phase": rows.tools.phase,
			"inputCharsSoFar": rows.tools.inputCharsSoFar,
		}))
	}
	// A launched instance always has a supervisor witness, so a leaf with a
	// liveness row gets one too. @supervision carries none of the common identity
	// fields; it states the process, and the agent cannot write it for itself.
	if rows.supervision != nil || rows.liveness != nil {
		alive := true
		if rows.supervision != nil {
			alive = rows.supervision.alive
		}
		if newContract {
			t.plain(filepath.Join(stateDirRel(number), "supervision.json"), supervisionObject(alive))
		} else {
			t.raw(filepath.Join(rel, "@supervision"), supervisionObject(alive))
		}
	}
	if rows.lease != nil && newContract {
		record := map[string]any{
			"v": 1, "ts": stamp(0), "issue": issueString(number), "run": Run,
			"step": step, "instance": fmt.Sprintf("063005s000000Z-%d", 500000+number),
			"state": rows.lease.state,
		}
		if rows.lease.leaseID != "" {
			record["leaseId"] = rows.lease.leaseID
		}
		if len(rows.lease.keys) > 0 {
			record["keys"] = rows.lease.keys
		}
		if rows.lease.acquiredAt != "" {
			record["acquiredAt"] = rows.lease.acquiredAt
		}
		if rows.lease.expiresAt != "" {
			record["expiresAt"] = rows.lease.expiresAt
		}
		if rows.lease.pending != nil {
			pending := map[string]any{
				"keys":    rows.lease.pending.keys,
				"attempt": rows.lease.pending.attempt,
			}
			if rows.lease.pending.since != "" {
				pending["since"] = rows.lease.pending.since
			}
			if rows.lease.pending.deadline != "" {
				pending["deadline"] = rows.lease.pending.deadline
			}
			if rows.lease.pending.ticketID != "" {
				pending["ticketId"] = rows.lease.pending.ticketID
			}
			if rows.lease.pending.position != 0 {
				pending["position"] = rows.lease.pending.position
			}
			if rows.lease.pending.waitersAhead != 0 {
				pending["waitersAhead"] = rows.lease.pending.waitersAhead
			}
			if rows.lease.pending.ticketExpiresAt != "" {
				pending["ticketExpiresAt"] = rows.lease.pending.ticketExpiresAt
			}
			if len(rows.lease.pending.tickets) > 0 {
				tickets := make([]map[string]any, 0, len(rows.lease.pending.tickets))
				for _, ticket := range rows.lease.pending.tickets {
					entry := map[string]any{"keys": ticket.keys, "ticketId": ticket.ticketID}
					if ticket.position != 0 {
						entry["position"] = ticket.position
					}
					if ticket.waitersAhead != 0 {
						entry["waitersAhead"] = ticket.waitersAhead
					}
					if ticket.expiresAt != "" {
						entry["expiresAt"] = ticket.expiresAt
					}
					tickets = append(tickets, entry)
				}
				pending["tickets"] = tickets
			}
			if len(rows.lease.pending.blockers) > 0 {
				blockers := make([]map[string]any, 0, len(rows.lease.pending.blockers))
				for _, blocker := range rows.lease.pending.blockers {
					entry := map[string]any{
						"resource": blocker.resource, "leaseId": blocker.leaseID,
						"producer": blocker.producer, "expiresAt": blocker.expiresAt,
					}
					if blocker.subject != "" {
						entry["subject"] = blocker.subject
					}
					if blocker.run != "" {
						entry["run"] = blocker.run
					}
					if blocker.instance != "" {
						entry["instance"] = blocker.instance
					}
					if blocker.fence != 0 {
						entry["fence"] = blocker.fence
					}
					blockers = append(blockers, entry)
				}
				pending["blockers"] = blockers
			}
			record["pending"] = pending
		}
		t.plain(filepath.Join(stateDirRel(number), "lease.json"), record)
	}
	if rows.summary != nil {
		t.add(filepath.Join(rel, "@summary"), merge(common(step), map[string]any{
			"turns": rows.summary.turns, "modelCalls": rows.summary.modelCalls, "toolCalls": rows.summary.toolCalls,
			"longestTurnMs": rows.summary.longestTurnMs, "longestGapMs": rows.summary.longestGapMs,
			"tokens": rows.summary.tokens,
		}))
	}
	for _, row := range rows.provider {
		t.add(filepath.Join(rel, "@provider"), merge(common(step), row.(map[string]any)))
	}
	if newContract {
		states := rows.states
		if len(states) == 0 {
			states = []routeRow{{seq: 1, from: "planned", to: step, outcome: "completed"}}
		}
		for _, route := range states {
			runID := route.run
			if runID == "" {
				runID = RunID
			}
			state := merge(common(step), map[string]any{
				"run": runID, "seq": route.seq,
				"agentRun": fmt.Sprintf("%s/20261208/063005s000000Z-%d-implementer", Host, 500000+number),
				"from":     route.from, "to": route.to, "outcome": route.outcome,
				"terminal": route.terminal,
			})
			if route.decision != "" {
				state["decision"] = route.decision
			}
			if route.reason != "" {
				state["reason"] = route.reason
			}
			if route.durationMs != 0 {
				state["durationMs"] = route.durationMs
			}
			if len(route.evidence) > 0 {
				state["evidence"] = route.evidence
			}
			t.add(filepath.Join(rel, "@state"), state)
		}
	}
	if rows.attempt != nil {
		attempt := map[string]any{
			"version": 2, "issue": issueString(number), "ticket": rows.attempt.ticket,
			"kind": rows.attempt.kind, "state": rows.attempt.state,
			"stateKind": rows.attempt.stateKind, "status": rows.attempt.status,
			"requestedAt": rows.attempt.requestedAt, "ts": rows.attempt.ts,
		}
		t.add(filepath.Join(rel, "@attempts"), attempt)
	}
	for _, attempt := range rows.interventions {
		intervention := map[string]any{
			"source": attempt.source, "outcome": attempt.outcome,
			"interrupted": attempt.interrupted,
		}
		if attempt.kind != "" {
			intervention["kind"] = attempt.kind
		}
		if attempt.action != "" {
			intervention["action"] = attempt.action
		}
		if attempt.delivery != "" {
			intervention["delivery"] = attempt.delivery
		}
		if attempt.reason != "" {
			intervention["reason"] = attempt.reason
		}
		if attempt.text != "" {
			intervention["text"] = attempt.text
			intervention["textDigest"] = attempt.textDigest
		}
		if attempt.text != "" {
			intervention["inboxID"] = "msg_corpus_" + attempt.kind
		}
		t.add(filepath.Join(rel, "@interventions"), merge(common(step), intervention))
	}
}

// live creates `_live` entries whose targets are relative, as the store keeps
// them.
func (t *tree) live(number int64, ready bool) {
	if !ready {
		return
	}
	rel := leafRel(number)
	leafName := filepath.Base(rel)
	// The link sits at <root>/_live/<leaf name>; the target is the leaf, relative
	// to the link's own directory.
	target := "../" + rel
	t.files[filepath.Join("_live", leafName)] = []string{target}
}

// flush writes every accumulated file. `_live` entries are written as symlinks;
// registry collections get a metadata trailer; storage snapshots are written
// plain under the storage root.
func (t *tree) flush(registryDir, storageDir string) error {
	rels := make([]string, 0, len(t.files))
	for rel := range t.files {
		rels = append(rels, rel)
	}
	sort.Strings(rels)

	for _, rel := range rels {
		lines := t.files[rel]
		path := filepath.Join(registryDir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if filepath.Dir(rel) == "_live" {
			if err := os.RemoveAll(path); err != nil {
				return err
			}
			if err := os.Symlink(lines[0], path); err != nil {
				return err
			}
			continue
		}
		data := []byte{}
		if len(lines) > 0 {
			data = []byte(strings.Join(lines, "\n") + "\n")
		}
		sum := sha256.Sum256(data)
		trailer := fmt.Sprintf("{\"_metadata\":{\"fileVersion\":\"%s\"}}\n", hex.EncodeToString(sum[:]))
		if err := os.WriteFile(path, append(data, trailer...), 0o644); err != nil {
			return err
		}
	}

	plainRels := make([]string, 0, len(t.plainFiles))
	for rel := range t.plainFiles {
		plainRels = append(plainRels, rel)
	}
	sort.Strings(plainRels)
	for _, rel := range plainRels {
		path := filepath.Join(storageDir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(t.plainFiles[rel]), 0o644); err != nil {
			return err
		}
	}
	return nil
}
