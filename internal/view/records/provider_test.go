// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import "testing"

func TestDeltaAndFinishCharsAreDifferentShapes(t *testing.T) {
	delta, err := DecodeProvider([]byte(`{"v":1,"kind":"delta","reqId":"r","windowMs":5000,"class":"tool_args","chars":125,"cumulative":{"reasoning":10963,"content":0,"toolArgs":125}}`))
	if err != nil {
		t.Fatal(err)
	}
	if chars, err := delta.DeltaChars(); err != nil || chars != 125 {
		t.Fatalf("DeltaChars = %d, %v", chars, err)
	}
	if _, err := delta.FinishChars(); err == nil {
		t.Fatal("FinishChars on a delta row must refuse: the shapes differ")
	}

	finish, err := DecodeProvider([]byte(`{"v":1,"kind":"finish","reqId":"r","outcome":"error","chars":{"reasoning":10,"content":2,"toolArgs":3}}`))
	if err != nil {
		t.Fatal(err)
	}
	if counts, err := finish.FinishChars(); err != nil || counts.ToolArgs != 3 {
		t.Fatalf("FinishChars = %+v, %v", counts, err)
	}
	if _, err := finish.DeltaChars(); err == nil {
		t.Fatal("DeltaChars on a finish row must refuse")
	}
}

func TestClassifyPrefersTerminalOverSummary(t *testing.T) {
	// The measured case: every summary field named a cancellation while the
	// upstream frame named a provider error.
	measured, err := DecodeProvider([]byte(`{
		"v":1,"kind":"finish","reqId":"gen_01M927","outcome":"error",
		"failure":"partial_stream","finishReason":"error",
		"chars":{"reasoning":10963,"content":0,"toolArgs":5579},
		"terminal":{"kind":"error","source":"upstream","frameId":"gen-1796501261-abc","provider":"Cohere","model":"deepseek/deepseek-v4.1-flash-1017"}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	outcome, basis, err := ClassifyTurn(measured)
	if err != nil {
		t.Fatal(err)
	}
	if outcome != OutcomeProviderFailure {
		t.Fatalf("outcome = %s, want %s", outcome, OutcomeProviderFailure)
	}
	for _, want := range []string{"gen-1796501261-abc", "Cohere", "deepseek/deepseek-v4.1-flash-1017"} {
		if !contains(basis, want) {
			t.Errorf("basis %q must name %q", basis, want)
		}
	}
}

func TestClassifyCallerCancellation(t *testing.T) {
	canceled, err := DecodeProvider([]byte(`{"v":1,"kind":"finish","reqId":"r","outcome":"partial","failure":"parent_canceled","chars":{"reasoning":1,"content":0,"toolArgs":0},"terminal":{"kind":"none"}}`))
	if err != nil {
		t.Fatal(err)
	}
	outcome, _, err := ClassifyTurn(canceled)
	if err != nil {
		t.Fatal(err)
	}
	if outcome != OutcomeCallerCancellation {
		t.Fatalf("outcome = %s, want %s (never a provider failure)", outcome, OutcomeCallerCancellation)
	}
}

// TestClassifyTerminalKind pins that the terminal frame's own kind is read
// directly. The gateway writes a terminal whose kind IS the provider's finish
// reason and no outcome/finishReason summary at all, so a classifier that only
// understood the summary called every successful gateway turn unrecognized.
func TestClassifyTerminalKind(t *testing.T) {
	for _, tc := range []struct {
		terminal string
		source   string
		want     Outcome
	}{
		{"stop", "upstream", OutcomeFinalAnswer},
		{"done", "gateway", OutcomeFinalAnswer},
		{"tool_calls", "upstream", OutcomeTurnBoundary},
		{"tool_use", "upstream", OutcomeTurnBoundary},
		{"length", "upstream", OutcomeTruncated},
		{"truncated", "gateway", OutcomeTruncated},
		{"response_limit", "gateway", OutcomeTruncated},
	} {
		row, err := DecodeProvider([]byte(`{"v":1,"kind":"finish","reqId":"r",` +
			`"chars":{"reasoning":0,"content":0,"toolArgs":0},` +
			`"terminal":{"kind":"` + tc.terminal + `","source":"` + tc.source + `"}}`))
		if err != nil {
			t.Fatal(err)
		}
		outcome, basis, err := ClassifyTurn(row)
		if err != nil {
			t.Fatal(err)
		}
		if outcome != tc.want {
			t.Errorf("terminal %q/%q → %s, want %s (%s)", tc.terminal, tc.source, outcome, tc.want, basis)
		}
		if basis == "" {
			t.Errorf("terminal %q produced no basis", tc.terminal)
		}
	}
}

// TestClassifyFallsBackToSummary pins the other writer's shape: no terminal, a
// summary that carries the classification.
func TestClassifyFallsBackToSummary(t *testing.T) {
	for _, tc := range []struct {
		finishReason string
		want         Outcome
	}{
		{"stop", OutcomeFinalAnswer},
		{"tool_calls", OutcomeTurnBoundary},
		{"length", OutcomeTruncated},
	} {
		row, err := DecodeProvider([]byte(`{"v":1,"kind":"finish","outcome":"success","finishReason":"` + tc.finishReason + `","chars":{"reasoning":0,"content":0,"toolArgs":0}}`))
		if err != nil {
			t.Fatal(err)
		}
		outcome, _, err := ClassifyTurn(row)
		if err != nil {
			t.Fatal(err)
		}
		if outcome != tc.want {
			t.Errorf("finishReason %q → %s, want %s", tc.finishReason, outcome, tc.want)
		}
	}
}

func TestClassifyRefusesTheUnknown(t *testing.T) {
	row, err := DecodeProvider([]byte(`{"v":1,"kind":"finish","outcome":"something-new","chars":{"reasoning":0,"content":0,"toolArgs":0}}`))
	if err != nil {
		t.Fatal(err)
	}
	outcome, basis, err := ClassifyTurn(row)
	if err != nil {
		t.Fatal(err)
	}
	if outcome != OutcomeUnrecognized {
		t.Fatalf("outcome = %s, want %s", outcome, OutcomeUnrecognized)
	}
	if basis == "" {
		t.Fatal("an unrecognized outcome must say what was unrecognized")
	}
}

func TestUnrecognizedProviderKindRefused(t *testing.T) {
	if _, err := DecodeProvider([]byte(`{"v":1,"kind":"heartbeat"}`)); err == nil {
		t.Fatal("an unrecognized kind must be refused, not carried")
	}
}

func contains(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
