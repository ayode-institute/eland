// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import (
	"fmt"
	"strings"

	"github.com/ayode-institute/eland/internal/view/address"
)

// IssueID is the canonical internal identity of one issue. It is deliberately
// structural: the repository component is reduced to the registry project slug
// (dots become hyphens), so every spelling of the same owner/project/number
// compares equal. Human-facing issue text is produced by the display layer from
// the writer's canonical issue string; the stored spelling never selects a
// different identity.
type IssueID struct {
	Owner   string
	Project string
	Number  int64
}

// ParseIssueID parses a canonical owner/repository#number reference into the
// internal identity. A malformed reference is refused rather than guessed.
func ParseIssueID(raw string) (IssueID, error) {
	issue, err := address.Parse(strings.TrimSpace(raw))
	if err != nil {
		return IssueID{}, err
	}
	project, err := issue.Project()
	if err != nil {
		return IssueID{}, err
	}
	return IssueID{Owner: issue.Owner, Project: project, Number: issue.Number}, nil
}

// Key returns the canonical comparison key. It is never used as display text.
func (id IssueID) Key() string {
	return fmt.Sprintf("%s/%s#%d", id.Owner, id.Project, id.Number)
}

// Same reports whether two IssueIDs identify the same issue.
func (id IssueID) Same(other IssueID) bool { return id.Key() == other.Key() }

// SameIssue reports whether two canonical issue references identify the same
// issue. Malformed references compare false.
func SameIssue(left, right string) bool {
	a, leftErr := ParseIssueID(left)
	b, rightErr := ParseIssueID(right)
	return leftErr == nil && rightErr == nil && a.Same(b)
}
