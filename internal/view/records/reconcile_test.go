// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import (
	"encoding/json"
	"testing"
)

// TestFlagAcceptsEverySpelling pins the field that changed type between writers:
// one wrote a boolean, the next writes a count. A row from either must read.
func TestFlagAcceptsEverySpelling(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
		set  bool
	}{
		{`true`, "true", true},
		{`false`, "false", true},
		{`2`, "2", true},
		{`0`, "0", true},
		{`null`, "", false},
	} {
		var row struct {
			TreeKilled Flag `json:"treeKilled"`
		}
		if err := json.Unmarshal([]byte(`{"treeKilled":`+tc.raw+`}`), &row); err != nil {
			t.Fatalf("%s: %v", tc.raw, err)
		}
		if row.TreeKilled.Set() != tc.set {
			t.Errorf("%s: Set() = %t, want %t", tc.raw, row.TreeKilled.Set(), tc.set)
		}
		if row.TreeKilled.String() != tc.want {
			t.Errorf("%s: String() = %q, want %q", tc.raw, row.TreeKilled.String(), tc.want)
		}
	}
}

func TestFlagRefusesNeitherSpelling(t *testing.T) {
	var row struct {
		TreeKilled Flag `json:"treeKilled"`
	}
	if err := json.Unmarshal([]byte(`{"treeKilled":{"kind":"yes"}}`), &row); err == nil {
		t.Fatal("an object is neither a boolean nor a number, so it must be refused")
	}
}

// TestSessionCoverageIsSeparated pins the change that removed the guesswork:
// `collections` names what the instance writes, `covers` names covered issues,
// and the older spelling is still read when the new field is absent.
func TestSessionCoverageIsSeparated(t *testing.T) {
	current := `{"v":1,"ts":"2026-12-07T00:00:00Z","kind":"ready",` +
		`"collections":["provider","liveness","session","summary"],` +
		`"covers":["o/r#7"]}`
	row, err := DecodeSession([]byte(current))
	if err != nil {
		t.Fatal(err)
	}
	if got := row.CoveredCollections(); len(got) != 4 || got[0] != "provider" {
		t.Fatalf("collections = %v", got)
	}
	if got := row.CoveredIssues(); len(got) != 1 || got[0] != "o/r#7" {
		t.Fatalf("covers = %v", got)
	}

	legacy := `{"v":1,"at":"2026-12-06T00:00:00Z","kind":"ready",` +
		`"covers":["provider","liveness","session","summary"]}`
	old, err := DecodeSession([]byte(legacy))
	if err != nil {
		t.Fatal(err)
	}
	if got := old.CoveredCollections(); len(got) != 4 {
		t.Fatalf("legacy covers must still be read as collections: %v", got)
	}
	if got := old.CoveredIssues(); len(got) != 0 {
		t.Fatalf("legacy collection names must not be reported as issues: %v", got)
	}
}

// TestNumericIssueStillReads pins the older spelling of an issue.
func TestNumericIssueStillReads(t *testing.T) {
	row, err := DecodeSession([]byte(`{"v":1,"at":"t","kind":"ready","issue":4979}`))
	if err != nil {
		t.Fatal(err)
	}
	if row.Issue.String() != "4979" {
		t.Fatalf("issue = %q, want the number as recorded", row.Issue.String())
	}
}
