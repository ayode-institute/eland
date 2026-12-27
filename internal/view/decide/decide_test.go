// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package decide

import (
	"strings"
	"testing"
	"time"

	"github.com/ayode-institute/eland/internal/view/records"
)

func alive(value bool) *records.Supervision {
	return &records.Supervision{Alive: &value, TS: "2026-12-05T04:44:00Z"}
}

// nothing is an intervention collection that exists and holds no row.
var nothing = InterventionState{Recorded: true}

// unrecorded is a leaf with no intervention collection at all.
var unrecorded = InterventionState{}

func row(verdict records.Verdict) *records.Liveness {
	return &records.Liveness{
		State: "thinking", Verdict: verdict, IdleMs: 20 * 60 * 1000,
		LastProgressAt: "2026-12-05T04:42:33Z",
		SinceStart: records.SinceStart{
			ReasoningChars: 10963, ContentChars: 0, ToolArgChars: 5579, EndedToolCalls: 6, Turns: 0,
		},
	}
}

func attempt(outcome records.InterventionOutcome, reason string) InterventionState {
	return InterventionState{Recorded: true, Newest: &records.InterventionLog{
		Kind: string(records.InterventionNudge), Source: string(records.SourceHarness), Delivery: string(records.DeliverySteer),
		Outcome: string(outcome), Reason: reason, TS: "2026-12-05T04:44:00Z",
	}}
}

// TestWorkingIsNeverRefused is the scenario the contract exists for: a turn
// writing a large tool-call argument over 20 minutes is working, and elapsed
// time is irrelevant.
func TestWorkingIsNeverRefused(t *testing.T) {
	decision, err := Decide(row(records.VerdictWorking), alive(true), nothing)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Verdict != records.VerdictWorking {
		t.Fatalf("verdict = %s", decision.Verdict)
	}
	if decision.Refusal != "" {
		t.Fatalf("a working verdict must not produce a refusal, got %q", decision.Refusal)
	}
	if decision.Reason != ReasonWorking {
		t.Fatalf("reason = %s", decision.Reason)
	}
}

func TestStalledCarriesItsEvidence(t *testing.T) {
	decision, err := Decide(row(records.VerdictStalled), alive(true), nothing)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Verdict != records.VerdictStalled {
		t.Fatalf("verdict = %s", decision.Verdict)
	}
	for _, want := range []string{
		"refused: agent declared stalled",
		"idle 20m0s",
		"since 04:42:33Z",
		"(reasoning 10963, content 0, toolArgs 5579, endedToolCalls 6, turns 0)",
	} {
		if !strings.Contains(decision.Refusal, want) {
			t.Errorf("refusal %q must contain %q", decision.Refusal, want)
		}
	}
}

// TestStalledNamesWhatWasTried is §5.5's table, plus the state the contract does
// not name: a leaf that records no interventions at all.
func TestStalledNamesWhatWasTried(t *testing.T) {
	t.Run("collection exists, nothing tried", func(t *testing.T) {
		decision, err := Decide(row(records.VerdictStalled), nil, nothing)
		if err != nil {
			t.Fatal(err)
		}
		if decision.Subject != SubjectAgent {
			t.Fatalf("subject = %s, want agent", decision.Subject)
		}
		if decision.InterventionVerdict != InterventionAbsent {
			t.Fatalf("intervention verdict = %s", decision.InterventionVerdict)
		}
		if !strings.Contains(decision.Refusal, "no intervention was attempted") {
			t.Fatalf("refusal must say nothing was attempted: %q", decision.Refusal)
		}
	})

	t.Run("collection absent, nothing recorded", func(t *testing.T) {
		decision, err := Decide(row(records.VerdictStalled), nil, unrecorded)
		if err != nil {
			t.Fatal(err)
		}
		// The distinction that matters: an absent collection is not evidence that
		// nothing was attempted.
		if decision.Subject != SubjectUnknown {
			t.Fatalf("subject = %s, want unknown", decision.Subject)
		}
		if decision.InterventionVerdict != InterventionUnrecorded {
			t.Fatalf("intervention verdict = %s", decision.InterventionVerdict)
		}
		if !strings.Contains(decision.Refusal, "not recorded") {
			t.Fatalf("refusal must say the record is absent: %q", decision.Refusal)
		}
		if strings.Contains(decision.Refusal, "no intervention was attempted") {
			t.Fatalf("an absent collection must not be reported as no attempt: %q", decision.Refusal)
		}
	})

	t.Run("helped and did not respond", func(t *testing.T) {
		decision, err := Decide(row(records.VerdictStalled), nil, attempt(records.OutcomeDelivered, ""))
		if err != nil {
			t.Fatal(err)
		}
		if decision.Subject != SubjectAgent {
			t.Fatalf("subject = %s, want agent", decision.Subject)
		}
		if decision.InterventionVerdict != InterventionDelivered {
			t.Fatalf("intervention verdict = %s", decision.InterventionVerdict)
		}
		if !strings.Contains(decision.Refusal, "the agent was helped and did not respond") {
			t.Fatalf("refusal must say the agent was helped: %q", decision.Refusal)
		}
	})

	t.Run("never helped", func(t *testing.T) {
		for _, outcome := range []records.InterventionOutcome{records.OutcomeRefused, records.OutcomeUndelivered} {
			decision, err := Decide(row(records.VerdictStalled), nil, attempt(outcome, "no live instance"))
			if err != nil {
				t.Fatal(err)
			}
			if decision.Subject != SubjectAttempt {
				t.Fatalf("%s: subject = %s, want attempt", outcome, decision.Subject)
			}
			if decision.InterventionVerdict != InterventionFailed {
				t.Fatalf("%s: intervention verdict = %s", outcome, decision.InterventionVerdict)
			}
			if !strings.Contains(decision.Refusal, "no live instance") {
				t.Fatalf("%s: refusal must quote the reason: %q", outcome, decision.Refusal)
			}
			if !strings.Contains(decision.Refusal, "the refusal is about the attempt") {
				t.Fatalf("%s: refusal must say it is about the attempt: %q", outcome, decision.Refusal)
			}
		}
	})
}

// TestInterventionNeverCountsAsProgress pins §1.4's rule: an intervention is a
// fact about the run, not about the work, so it cannot turn a stalled verdict
// into a working one.
func TestInterventionNeverCountsAsProgress(t *testing.T) {
	decision, err := Decide(row(records.VerdictStalled), alive(true), attempt(records.OutcomeDelivered, ""))
	if err != nil {
		t.Fatal(err)
	}
	if decision.Verdict != records.VerdictStalled {
		t.Fatalf("verdict = %s: a delivered intervention must not change the verdict", decision.Verdict)
	}
}

// TestNoLivenessWithALiveSupervisorIsUnmeasured pins the false death the reader
// used to report: nothing recorded progress, and the process is alive, so the
// question was never answered.
func TestNoLivenessWithALiveSupervisorIsUnmeasured(t *testing.T) {
	decision, err := Decide(nil, alive(true), unrecorded)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Verdict != records.VerdictUnmeasured {
		t.Fatalf("verdict = %s, want unmeasured", decision.Verdict)
	}
	if decision.Reason != ReasonUnmeasured {
		t.Fatalf("reason = %s", decision.Reason)
	}
	if !strings.Contains(decision.Refusal, "not dead") {
		t.Fatalf("refusal must say the instance is not dead: %q", decision.Refusal)
	}
}

// TestNoLivenessWithADeadSupervisorIsDead pins the other half: when the
// supervisor reports the process gone, the absence of a liveness row is a death.
func TestNoLivenessWithADeadSupervisorIsDead(t *testing.T) {
	decision, err := Decide(nil, alive(false), unrecorded)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Verdict != records.VerdictDead {
		t.Fatalf("verdict = %s, want dead", decision.Verdict)
	}
	if decision.Reason != ReasonSupervisorNotAlive {
		t.Fatalf("reason = %s", decision.Reason)
	}
}

func TestSupervisorWins(t *testing.T) {
	decision, err := Decide(row(records.VerdictWorking), alive(false), nothing)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Verdict != records.VerdictDead {
		t.Fatalf("verdict = %s, want dead", decision.Verdict)
	}
	if decision.Reason != ReasonSupervisorNotAlive {
		t.Fatalf("reason = %s", decision.Reason)
	}
	if decision.Supervision == nil {
		t.Fatal("the overruling supervision row must be reported")
	}
}

// TestNoRecordsAtAllIsUnmeasured pins the rule that changed with storage v2: a
// leaf with neither a local snapshot nor a legacy row has not measured the
// instance, and silence is not a death.
func TestNoRecordsAtAllIsUnmeasured(t *testing.T) {
	decision, err := Decide(nil, nil, unrecorded)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Verdict != records.VerdictUnmeasured {
		t.Fatalf("verdict = %s, want unmeasured", decision.Verdict)
	}
	if decision.Reason != ReasonNoLiveness {
		t.Fatalf("reason = %s", decision.Reason)
	}
	if !strings.Contains(decision.Refusal, "not dead") {
		t.Fatalf("refusal must say the instance is not dead: %q", decision.Refusal)
	}
	if !strings.Contains(decision.Refusal, "@liveness") || !strings.Contains(decision.Refusal, "state/liveness.json") {
		t.Fatalf("refusal must name the records it looked for: %q", decision.Refusal)
	}
}

func TestWriterDeadIsDead(t *testing.T) {
	decision, err := Decide(row(records.VerdictDead), nil, nothing)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Verdict != records.VerdictDead || decision.Reason != ReasonDead {
		t.Fatalf("verdict = %s reason = %s", decision.Verdict, decision.Reason)
	}
}

// TestUnknownVerdictIsRefused pins that a reader will not coerce a verdict it
// does not know: a new value is a contract change, not a guess.
func TestUnknownVerdictIsRefused(t *testing.T) {
	if _, err := Decide(row("sleeping"), nil, nothing); err == nil {
		t.Fatal("an unrecognized verdict must be refused")
	}
	// The reader's own unmeasured verdict is not a writer's, so a writer that
	// emits it is refused too.
	if _, err := Decide(row(records.VerdictUnmeasured), nil, nothing); err == nil {
		t.Fatal("a writer must not be able to emit the reader's unmeasured verdict")
	}
}

// TestAbsentInstantIsOmitted pins that a refusal does not print an empty
// timestamp where a time belongs.
func TestAbsentInstantIsOmitted(t *testing.T) {
	stalled := row(records.VerdictStalled)
	stalled.LastProgressAt = ""
	decision, err := Decide(stalled, nil, nothing)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(decision.Refusal, "since \n") || strings.HasSuffix(strings.SplitN(decision.Refusal, "\n", 2)[0], "since") {
		t.Fatalf("a refusal must not cite a blank instant: %q", decision.Refusal)
	}
	if !strings.Contains(decision.Refusal, "idle 20m0s") {
		t.Fatalf("the idleness must still be stated: %q", decision.Refusal)
	}
}

// TestProgressTakesBothSpellings pins that the gateway's nested counters are
// read as P's components rather than reported as zeros.
func TestProgressTakesBothSpellings(t *testing.T) {
	gateway := &records.Liveness{
		Verdict: records.VerdictStalled, IdleMs: 60000,
		SinceStart:     records.SinceStart{ReasoningChars: 10, ToolArgChars: 20, ProgressSeq: 7},
		CompletedTurns: 6,
	}
	decision, err := Decide(gateway, nil, nothing)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"reasoning 10", "toolArgs 20", "turns 6"} {
		if !strings.Contains(decision.Refusal, want) {
			t.Errorf("refusal %q must contain %q", decision.Refusal, want)
		}
	}
	if got := gateway.Progress(); got.ProgressSeq != 7 {
		t.Fatalf("Progress().ProgressSeq = %d, want the nested value", got.ProgressSeq)
	}
}

func TestIdlenessNeverOverstates(t *testing.T) {
	if got := Idleness(1999); got != "1s" {
		t.Fatalf("Idleness(1999) = %s, want 1s", got)
	}
	if got := Idleness(-1); got != "unknown" {
		t.Fatalf("Idleness(-1) = %s", got)
	}
}

func TestClockFallsBack(t *testing.T) {
	if got := Clock("not a time"); got != "not a time" {
		t.Fatalf("Clock fallback = %q", got)
	}
	if got := Clock(""); got != "" {
		t.Fatalf("Clock(empty) = %q, want empty so the clause can be omitted", got)
	}
	if got := Clock(time.Time{}.Format(time.RFC3339Nano)); got != "00:00:00Z" {
		t.Fatalf("Clock zero = %q", got)
	}
}

// TestElandWakeActionsAreHelp pins the union's decision rule: wake-issued is a
// delivered help attempt and wake-refused is a failed one.
func TestElandWakeActionsAreHelp(t *testing.T) {
	for _, tc := range []struct {
		action  string
		verdict InterventionVerdict
		subject RefusalSubject
	}{
		{"wake-issued", InterventionDelivered, SubjectAgent},
		{"wake-refused", InterventionFailed, SubjectAttempt},
	} {
		help := &records.InterventionLog{Action: tc.action, Source: "eland", Reason: "no wake target", TS: "2026-12-05T04:44:00Z"}
		decision, err := Decide(row(records.VerdictStalled), nil, InterventionState{Recorded: true, Newest: help})
		if err != nil {
			t.Fatal(err)
		}
		if decision.InterventionVerdict != tc.verdict {
			t.Errorf("%s: intervention verdict = %s, want %s", tc.action, decision.InterventionVerdict, tc.verdict)
		}
		if decision.Subject != tc.subject {
			t.Errorf("%s: subject = %s, want %s", tc.action, decision.Subject, tc.subject)
		}
		if !strings.Contains(decision.Refusal, tc.action) {
			t.Errorf("%s: refusal must name the action: %q", tc.action, decision.Refusal)
		}
	}
}

// TestLifecycleActionsAreNotHelpAttempts pins that start/stop/adopt rows are
// displayed elsewhere but do not populate the newest help attempt.
func TestLifecycleActionsAreNotHelpAttempts(t *testing.T) {
	for _, action := range []string{"start-issued", "stop-issued", "adopted", "unobservable"} {
		help := &records.InterventionLog{Action: action, Source: "eland", Outcome: "issued", TS: "2026-12-05T04:44:00Z"}
		if help.IsHelp() {
			t.Errorf("%s must not be a help attempt", action)
		}
		decision, err := Decide(row(records.VerdictStalled), nil, InterventionState{Recorded: true, Newest: nil})
		if err != nil {
			t.Fatal(err)
		}
		if decision.InterventionVerdict != InterventionAbsent {
			t.Errorf("%s: intervention verdict = %s, want absent", action, decision.InterventionVerdict)
		}
	}
}
