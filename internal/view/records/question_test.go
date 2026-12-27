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

func TestDecodeQuestionAndReadItsText(t *testing.T) {
	raw := []byte(`{"version":1,"correlationId":"q-1","at":"2026-12-21T10:00:00Z","step":"planned-1","question":{"questions":[{"header":"Plan","question":"Which path?"}]}}`)
	record, err := DecodeQuestion(raw)
	if err != nil {
		t.Fatal(err)
	}
	if record.CorrelationID != "q-1" || record.Step != "planned-1" || record.Text() != "Which path?" {
		t.Fatalf("record = %+v text = %q", record, record.Text())
	}
}

func TestDecodeQuestionRefusesAnUnusableRecord(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"version", `{"version":2,"correlationId":"q-1","question":{"questions":[{"question":"Q"}]}}`, "version"},
		{"correlation", `{"version":1,"question":{"questions":[{"question":"Q"}]}}`, "correlationId"},
		{"question", `{"version":1,"correlationId":"q-1"}`, "question"},
		{"instant", `{"version":1,"correlationId":"q-1","at":"yesterday","question":{"questions":[{"question":"Q"}]}}`, "RFC3339"},
		{"unknown field", `{"version":1,"correlationId":"q-1","question":{"questions":[{"question":"Q"}]},"legacy":true}`, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DecodeQuestion([]byte(tc.body)); err == nil ||
				!strings.Contains(err.Error(), tc.want) {
				t.Fatalf("decode = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestDecodeQueryResponse(t *testing.T) {
	raw := []byte(`{"version":1,"at":"2026-12-21T10:01:00Z","step":"planned-1","correlationId":"q-1","request":{"questions":[{"question":"Which path?"}]},"response":{"decision":"answer","answer":"The narrow one.","artifacts":["docs/readme.md"]}}`)
	record, err := DecodeQueryResponse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if record.CorrelationID != "q-1" || record.Response.Decision != "answer" ||
		record.Response.Answer != "The narrow one." || len(record.Response.Artifacts) != 1 {
		t.Fatalf("record = %+v", record)
	}
}

func TestDecodeQueryResponseRefusesAnUnusableRecord(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"version", `{"version":2,"correlationId":"q-1","response":{"decision":"answer","answer":"A"}}`, "version"},
		{"correlation", `{"version":1,"response":{"decision":"answer","answer":"A"}}`, "correlationId"},
		{"decision", `{"version":1,"correlationId":"q-1","response":{"decision":"maybe"}}`, "decision"},
		{"unknown field", `{"version":1,"correlationId":"q-1","response":{"decision":"answer","answer":"A"},"legacy":true}`, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DecodeQueryResponse([]byte(tc.body)); err == nil ||
				!strings.Contains(err.Error(), tc.want) {
				t.Fatalf("decode = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestDecodeDecision(t *testing.T) {
	raw := []byte(`{"v":1,"correlationId":"q-1","route":"/r","issue":"o/p#1","decision":"answer","question":"Which path?","answer":"The narrow one.","decidedAt":"2026-12-21T10:02:00Z"}`)
	record, err := DecodeDecision(raw)
	if err != nil {
		t.Fatal(err)
	}
	if record.CorrelationID != "q-1" || record.Route != "/r" || record.Decision != "answer" ||
		record.Question != "Which path?" || record.Answer != "The narrow one." {
		t.Fatalf("record = %+v", record)
	}
}

func TestDecodeDecisionRefusesAnUnusableRecord(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"version", `{"v":2,"correlationId":"q-1","decision":"answer","answer":"A"}`, "v 2"},
		{"correlation", `{"v":1,"decision":"answer","answer":"A"}`, "correlationId"},
		{"decision", `{"v":1,"correlationId":"q-1","decision":"maybe"}`, "decision"},
		{"decidedAt", `{"v":1,"correlationId":"q-1","decision":"answer","answer":"A","decidedAt":"yesterday"}`, "RFC3339"},
		{"unknown field", `{"v":1,"correlationId":"q-1","decision":"answer","answer":"A","legacy":true}`, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DecodeDecision([]byte(tc.body)); err == nil ||
				!strings.Contains(err.Error(), tc.want) {
				t.Fatalf("decode = %v, want %q", err, tc.want)
			}
		})
	}
}

// A queue row may carry the decision file that resumes it. The field is part of
// the v2 queue record and must not make the whole queue unreadable.
func TestDecodePendingLeaseCarriesDecisionFile(t *testing.T) {
	row, err := DecodePendingLease([]byte(`{"version":2,"ticket":7,"kind":"route","path":"/r","issue":"o/p#2","requiredResources":[],"status":"queued","decisionFile":"/s/o/p/2/decisions/ticket-7-abc.json","requestedAt":"2026-12-18T18:00:00Z","blockers":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if row.DecisionFile != "/s/o/p/2/decisions/ticket-7-abc.json" {
		t.Fatalf("decisionFile = %q", row.DecisionFile)
	}
}
