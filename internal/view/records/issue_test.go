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

func TestDecodeIssueCarriesMetadata(t *testing.T) {
	row, err := DecodeIssue([]byte(`{"version":1,"issue":"o/p#1","title":"Title","description":"Description","ts":"2026-12-28T01:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	if row.Issue != "o/p#1" || row.Title != "Title" || row.Description != "Description" {
		t.Fatalf("row = %+v", row)
	}
}

func TestDecodeIssueRefusesUnusableRow(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"version", `{"version":2,"issue":"o/p#1","ts":"2026-12-28T01:00:00Z"}`, "version"},
		{"missing issue", `{"version":1,"ts":"2026-12-28T01:00:00Z"}`, "issue"},
		{"bad time", `{"version":1,"issue":"o/p#1","ts":"not-a-time"}`, "ts"},
		{"unknown field", `{"version":1,"issue":"o/p#1","ts":"2026-12-28T01:00:00Z","extra":true}`, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DecodeIssue([]byte(tc.body)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("DecodeIssue = %v, want %q", err, tc.want)
			}
		})
	}
}
