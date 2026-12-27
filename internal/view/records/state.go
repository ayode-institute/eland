// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import (
	"fmt"
	"strings"
)

// RouteOutcome is how a route visit ended. It is the `@state` vocabulary, which
// is deliberately separate from the liveness verdict: a route visit can complete
// or fail while the process is still alive, and a process can die with its route
// visit merely abandoned.
type RouteOutcome string

const (
	// RouteCompleted means the visit finished the work the route state names.
	RouteCompleted RouteOutcome = "completed"
	// RouteStopped means the visit was stopped before it finished. A stopped
	// visit writes `from == to` and a reason.
	RouteStopped RouteOutcome = "stopped"
	// RouteAbandoned means the visit ended without a recorded stop: the process
	// left, the supervisor gave up, or the run was replaced.
	RouteAbandoned RouteOutcome = "abandoned"
	// RouteFailed means the visit ended in a failure the writer recorded.
	RouteFailed RouteOutcome = "failed"
)

// Known reports whether o is an outcome this contract defines. An unrecognized
// outcome is refused rather than coerced.
func (o RouteOutcome) Known() bool {
	switch o {
	case RouteCompleted, RouteStopped, RouteAbandoned, RouteFailed:
		return true
	}
	return false
}

// RouteState is one `@state` row: an append-only route-state transition written
// by Hartebeest after the local journal commit.
//
// The collection is history for one issue, not one run: an issue can be re-run,
// so a leaf may hold several runs, each with its own route. `Seq` is globally
// monotonic per issue leaf, `Run` names the Hartebeest run, and `From`/`To` chain
// only within a run. A terminal row ends its run's history; a later run may start
// at any route state.
//
// `from` and `to` are route states. They are NOT the liveness `state`/`verdict`
// vocabulary; the two are kept apart on purpose, because a route can move to a
// new state while the process is stalled, and a process can be working on a
// route state it never leaves.
//
// The last row is the current route state and result. There is no separate
// `@result` collection.
type RouteState struct {
	Common
	Seq        uint64       `json:"seq"`
	AgentRun   string       `json:"agentRun,omitempty"`
	From       string       `json:"from"`
	To         string       `json:"to"`
	Outcome    RouteOutcome `json:"outcome"`
	Decision   string       `json:"decision,omitempty"`
	Reason     string       `json:"reason,omitempty"`
	DurationMs int64        `json:"durationMs,omitempty"`
	Evidence   []string     `json:"evidence,omitempty"`
	Terminal   bool         `json:"terminal"`
}

// DecodeRouteState decodes one `@state` row.
//
// The row's sequencing fields are load-bearing: a reader that accepted a row
// with no sequence number could not place it in the history, and a row whose
// `from` is absent could not be checked for continuity. A stopped visit must
// say both that it stopped and why, and must not pretend it moved.
func DecodeRouteState(raw []byte) (RouteState, error) {
	var row RouteState
	if err := strict(raw, &row); err != nil {
		return RouteState{}, fmt.Errorf("decode @state: %w", err)
	}
	if missing := row.Missing(); missing != "" {
		return RouteState{}, fmt.Errorf("decode @state: row omits %s", missing)
	}
	if row.Seq == 0 {
		return RouteState{}, fmt.Errorf("decode @state: seq is absent or zero; seq is monotonic per issue leaf")
	}
	if strings.TrimSpace(row.From) == "" {
		return RouteState{}, fmt.Errorf("decode @state: from is absent; from and to are route states")
	}
	if strings.TrimSpace(row.To) == "" {
		return RouteState{}, fmt.Errorf("decode @state: to is absent; from and to are route states")
	}
	if !row.Outcome.Known() {
		return RouteState{}, fmt.Errorf("decode @state: unrecognized outcome %q (want completed, stopped, abandoned or failed)", row.Outcome)
	}
	if row.Outcome == RouteStopped {
		if row.From != row.To {
			return RouteState{}, fmt.Errorf("decode @state: a stopped visit must write from == to, got %q → %q", row.From, row.To)
		}
		if strings.TrimSpace(row.Reason) == "" {
			return RouteState{}, fmt.Errorf("decode @state: a stopped visit must say why; reason is absent")
		}
	}
	return row, nil
}
