// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import (
	"strings"
	"testing"
)

// TestInterventionRefusalMustSayWhy pins the rule that makes a failed attempt
// usable later: a refusal is a record, and it must carry enough for the next
// reader to know whether to retry or to stop retrying.
func TestInterventionRefusalMustSayWhy(t *testing.T) {
	for _, outcome := range []string{"refused", "undelivered"} {
		row := `{"v":1,"ts":"2026-12-06T02:18:59.736Z","issue":"o/r#1","run":"r","host":"h","step":"s","instance":"i","agent":"a","kind":"nudge","source":"harness","outcome":"` + outcome + `"}`
		if _, err := DecodeIntervention([]byte(row)); err == nil {
			t.Errorf("outcome %q without a reason must be refused", outcome)
		}
		withReason := `{"v":1,"ts":"2026-12-06T02:18:59.736Z","issue":"o/r#1","run":"r","host":"h","step":"s","instance":"i","agent":"a","kind":"nudge","source":"harness","outcome":"` + outcome + `","reason":"no live instance"}`
		decoded, err := DecodeIntervention([]byte(withReason))
		if err != nil {
			t.Errorf("outcome %q with a reason must decode: %v", outcome, err)
			continue
		}
		if decoded.Outcome.Delivered() {
			t.Errorf("outcome %q must not read as delivered", outcome)
		}
	}
}

func TestDeliveredInterventionNeedsNoReason(t *testing.T) {
	row := `{"v":1,"ts":"2026-12-06T02:18:59.736Z","issue":"o/r#1","run":"r","host":"h","step":"s","instance":"i","agent":"a","kind":"steer","source":"operator","delivery":"steer","outcome":"delivered"}`
	decoded, err := DecodeIntervention([]byte(row))
	if err != nil {
		t.Fatal(err)
	}
	if !decoded.Outcome.Delivered() {
		t.Fatal("delivered must read as delivered")
	}
}

func TestUnrecognizedInterventionVocabularyIsRefused(t *testing.T) {
	base := `{"v":1,"ts":"t","issue":"o/r#1","run":"r","host":"h","step":"s","instance":"i","agent":"a"`
	for _, tc := range []struct{ name, fields string }{
		{"kind", `"kind":"shove","source":"harness","outcome":"delivered"`},
		{"source", `"kind":"nudge","source":"robot","outcome":"delivered"`},
		{"delivery", `"kind":"nudge","source":"harness","delivery":"shout","outcome":"delivered"`},
		{"outcome", `"kind":"nudge","source":"harness","outcome":"maybe"`},
	} {
		if _, err := DecodeIntervention([]byte(base + "," + tc.fields + "}")); err == nil {
			t.Errorf("unrecognized %s must be refused, not coerced", tc.name)
		}
	}
}

func TestInterventionTextNeedsItsDigest(t *testing.T) {
	row := Intervention{Kind: InterventionNudge, Source: SourceHarness, Outcome: OutcomeDelivered, Text: "re-read the plan"}
	if detail := row.Validate(); !strings.Contains(detail, "textDigest") {
		t.Fatalf("Validate() = %q, want a textDigest finding", detail)
	}
	row.TextDigest = "cf2691dc"
	if detail := row.Validate(); detail != "" {
		t.Fatalf("Validate() = %q, want no finding", detail)
	}
}

func TestInterventionValidateIsClean(t *testing.T) {
	clean := Intervention{
		Kind: InterventionSteer, Source: SourceOperator, Delivery: DeliveryQueue,
		Outcome: OutcomeUndelivered, Reason: "inbox item never accepted",
	}
	if detail := clean.Validate(); detail != "" {
		t.Fatalf("Validate() = %q", detail)
	}
	failed := Intervention{Kind: InterventionInterrupt, Source: SourceHarness, Outcome: OutcomeRefused}
	if detail := failed.Validate(); !strings.Contains(detail, "no reason") {
		t.Fatalf("Validate() = %q, want a reason finding", detail)
	}
}

// TestInterventionLogReadsEitherSpelling pins the log's union: the contract's
// kind row and the supervisor's action row both decode, so neither vocabulary is
// reported as an unreadable record.
func TestInterventionLogReadsEitherSpelling(t *testing.T) {
	contract := []byte(`{"v":1,"ts":"2026-12-08T00:00:00Z","kind":"steer","source":"operator","outcome":"delivered"}`)
	row, err := DecodeInterventionLog(contract)
	if err != nil {
		t.Fatalf("contract row: %v", err)
	}
	if row.Kind != "steer" || row.Action != "" || row.Outcome != "delivered" {
		t.Fatalf("contract row = %+v", row)
	}

	supervisor := []byte(`{"v":1,"ts":"2026-12-08T00:00:00Z","action":"unobservable","source":"@liveness+@supervision","outcome":"observed","reason":"no @liveness row","message":"long message"}`)
	row, err = DecodeInterventionLog(supervisor)
	if err != nil {
		t.Fatalf("supervisor row: %v", err)
	}
	if row.Action != "unobservable" || row.Kind != "" || row.Reason != "no @liveness row" {
		t.Fatalf("supervisor row = %+v", row)
	}
}

// TestInterventionLogRecognizesHelp pins the union's decision boundary: contract
// nudge/steer/interrupt and Eland's wake-issued/wake-refused are help attempts;
// the other Eland actions are lifecycle facts.
func TestInterventionLogRecognizesHelp(t *testing.T) {
	for _, tc := range []struct {
		name      string
		row       InterventionLog
		help      bool
		delivered bool
	}{
		{"nudge delivered", InterventionLog{Kind: "nudge", Outcome: "delivered"}, true, true},
		{"steer refused", InterventionLog{Kind: "steer", Outcome: "refused"}, true, false},
		{"interrupt undelivered", InterventionLog{Kind: "interrupt", Outcome: "undelivered"}, true, false},
		{"wake issued", InterventionLog{Action: "wake-issued"}, true, true},
		{"wake refused", InterventionLog{Action: "wake-refused"}, true, false},
		{"start", InterventionLog{Action: "start-issued", Outcome: "issued"}, false, false},
		{"stop", InterventionLog{Action: "stop-issued", Outcome: "issued"}, false, false},
		{"adopted", InterventionLog{Action: "adopted", Outcome: "adopted"}, false, false},
	} {
		if got := tc.row.IsHelp(); got != tc.help {
			t.Errorf("%s: IsHelp = %t, want %t", tc.name, got, tc.help)
		}
		if got := tc.row.Delivered(); got != tc.delivered {
			t.Errorf("%s: Delivered = %t, want %t", tc.name, got, tc.delivered)
		}
		if got := tc.row.Failed(); got != (tc.help && !tc.delivered) {
			t.Errorf("%s: Failed = %t", tc.name, got)
		}
	}
}

// TestInterventionLogNamesAndOutcomes pins the display helpers for both
// vocabularies.
func TestInterventionLogNamesAndOutcomes(t *testing.T) {
	if got := (InterventionLog{Kind: "nudge", Action: "ignored"}).Label(); got != "nudge" {
		t.Fatalf("Label = %q, want kind first", got)
	}
	if got := (InterventionLog{Action: "wake-issued"}).Label(); got != "wake-issued" {
		t.Fatalf("Label = %q, want action", got)
	}
	if got := (InterventionLog{Action: "wake-issued"}).OutcomeText(); got != "delivered" {
		t.Fatalf("OutcomeText = %q, want delivered", got)
	}
	if got := (InterventionLog{Action: "wake-refused"}).OutcomeText(); got != "refused" {
		t.Fatalf("OutcomeText = %q, want refused", got)
	}
	if got := (InterventionLog{Action: "adopted", Outcome: "adopted"}).OutcomeText(); got != "adopted" {
		t.Fatalf("OutcomeText = %q, want the recorded outcome", got)
	}
}

// TestNewestHelpSkipsLifecycleActions pins the selection the refusal cites: the
// newest nudge/steer/wake, not the newest row.
func TestNewestHelpSkipsLifecycleActions(t *testing.T) {
	rows := []InterventionLog{
		{Kind: "nudge", Outcome: "delivered"},
		{Action: "wake-refused", Reason: "no wake target"},
		{Action: "adopted"},
	}
	newest := NewestHelp(rows)
	if newest == nil || newest.Label() != "wake-refused" {
		t.Fatalf("NewestHelp = %+v, want wake-refused", newest)
	}
	if NewestHelp([]InterventionLog{{Action: "start-issued"}, {Action: "stop-issued"}}) != nil {
		t.Fatal("lifecycle rows must not produce a help row")
	}
}
