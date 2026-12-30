// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import "testing"

func TestIssueIDTreatsProjectSpellingsAsOneIdentity(t *testing.T) {
	dotted, err := ParseIssueID("ayode-institute/codermerlin.academy-backend#6576")
	if err != nil {
		t.Fatal(err)
	}
	hyphenated, err := ParseIssueID("ayode-institute/codermerlin-academy-backend#6576")
	if err != nil {
		t.Fatal(err)
	}
	if !dotted.Same(hyphenated) || dotted.Key() != "ayode-institute/codermerlin-academy-backend#6576" {
		t.Fatalf("identities = %+v %+v, want one canonical key", dotted, hyphenated)
	}
	if !SameIssue("ayode-institute/codermerlin.academy-backend#6576", "ayode-institute/codermerlin-academy-backend#6576") {
		t.Fatal("same issue spelling variants compared unequal")
	}
	if SameIssue("ayode-institute/codermerlin.academy-backend#6576", "ayode-institute/codermerlin-academy-backend#6577") {
		t.Fatal("different issue numbers compared equal")
	}
	if _, err := ParseIssueID("not-an-issue"); err == nil {
		t.Fatal("malformed issue parsed")
	}
}
