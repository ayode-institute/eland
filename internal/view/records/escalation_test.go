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

func TestDecodeEscalation(t *testing.T) {
	raw := []byte(`{"version":1,"correlationId":"esc-1","step":"selected-1","at":"2026-12-21T10:00:00Z","question":"Which approach?","decision":"escalate","reason":"the record does not settle it","owner":"human:operator","response":{"decision":"escalate"}}`)
	record, err := DecodeEscalation(raw)
	if err != nil {
		t.Fatal(err)
	}
	if record.CorrelationID != "esc-1" || record.Question != "Which approach?" ||
		record.Decision != "escalate" || record.Owner != "human:operator" ||
		record.Step != "selected-1" || record.At != "2026-12-21T10:00:00Z" {
		t.Fatalf("record = %+v", record)
	}
}

func TestDecodeEscalationRefusesAnUnusableRecord(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"version", `{"version":2,"correlationId":"esc-1","question":"Q","decision":"escalate"}`, "version"},
		{"correlation", `{"version":1,"question":"Q","decision":"escalate"}`, "correlationId"},
		{"question", `{"version":1,"correlationId":"esc-1","decision":"escalate"}`, "question"},
		{"decision", `{"version":1,"correlationId":"esc-1","question":"Q","decision":"answer"}`, "decision"},
		{"instant", `{"version":1,"correlationId":"esc-1","at":"yesterday","question":"Q","decision":"escalate"}`, "RFC3339"},
		{"unknown field", `{"version":1,"correlationId":"esc-1","question":"Q","decision":"escalate","legacy":true}`, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DecodeEscalation([]byte(tc.body)); err == nil ||
				!strings.Contains(err.Error(), tc.want) {
				t.Fatalf("decode = %v, want %q", err, tc.want)
			}
		})
	}
}
