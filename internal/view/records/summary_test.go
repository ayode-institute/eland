// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import "testing"

// TestSummaryAcceptsRedactedTokens pins that a member the store withheld does not
// make the row unreadable: the counts are gone, the rest of the record is not.
func TestSummaryAcceptsRedactedTokens(t *testing.T) {
	row := []byte(`{"v":1,"ts":"2026-12-08T00:00:00Z","turns":2,"modelCalls":5,"tokens":"[REDACTED:ce9be983]"}`)
	summary, err := DecodeSummary(row)
	if err != nil {
		t.Fatalf("a redacted member must not make the row unreadable: %v", err)
	}
	if summary.Tokens.Marker != "[REDACTED:ce9be983]" {
		t.Fatalf("marker = %q", summary.Tokens.Marker)
	}
	if len(summary.Tokens.Counts) != 0 {
		t.Fatalf("counts = %+v, want none", summary.Tokens.Counts)
	}
	if summary.Turns != 2 || summary.ModelCalls != 5 {
		t.Fatalf("row = %+v, want the other members intact", summary)
	}
}

// TestSummaryKeepsRecordedTokens pins that the object form still decodes.
func TestSummaryKeepsRecordedTokens(t *testing.T) {
	row := []byte(`{"v":1,"tokens":{"prompt":97107,"completion":1200}}`)
	summary, err := DecodeSummary(row)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Tokens.Counts["prompt"] != 97107 || summary.Tokens.Counts["completion"] != 1200 {
		t.Fatalf("tokens = %+v", summary.Tokens)
	}
	if summary.Tokens.Marker != "" {
		t.Fatalf("marker = %q, want none", summary.Tokens.Marker)
	}
}

// TestSummaryWithoutTokens pins that a row that never carried the member decodes to
// neither counts nor a marker.
func TestSummaryWithoutTokens(t *testing.T) {
	summary, err := DecodeSummary([]byte(`{"v":1,"turns":1}`))
	if err != nil {
		t.Fatal(err)
	}
	if summary.Tokens.Counts != nil || summary.Tokens.Marker != "" {
		t.Fatalf("tokens = %+v, want neither", summary.Tokens)
	}
}
