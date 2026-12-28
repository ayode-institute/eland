// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package registry

import (
	"testing"
)

// The newest row is the issue's metadata; a missing collection is an absence,
// not an empty title.
func TestCurrentIssueReadsTheNewestRow(t *testing.T) {
	leaf := &Leaf{Path: t.TempDir()}
	issue, err := leaf.CurrentIssue()
	if err != nil || issue != nil {
		t.Fatalf("empty leaf: issue=%+v err=%v", issue, err)
	}
	writeAttemptRows(t, leaf.Path, "@issue",
		`{"version":1,"issue":"o/p#1","title":"Old title","ts":"2026-12-28T01:00:00Z"}`,
		`{"version":1,"issue":"o/p#1","title":"New title","description":"New description","ts":"2026-12-28T01:01:00Z"}`,
	)
	issue, err = leaf.CurrentIssue()
	if err != nil {
		t.Fatal(err)
	}
	if issue == nil || issue.Title != "New title" || issue.Description != "New description" {
		t.Fatalf("issue = %+v", issue)
	}
}

func TestDescribeIssueLogRow(t *testing.T) {
	row, err := describeLogRow("@issue", []byte(`{"version":1,"issue":"o/p#1","title":"A title","description":"Line one\nline two","ts":"2026-12-28T01:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	if row.subject != "issue" || len(row.words) != 1 || row.words[0] != "o/p#1" {
		t.Fatalf("row = %+v", row)
	}
	fields := map[string]string{}
	for _, field := range row.fields {
		fields[field.name] = field.value
	}
	if fields["title"] != "A title" || fields["description"] != "Line one line two" {
		t.Fatalf("fields = %v", fields)
	}
}
