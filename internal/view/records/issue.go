// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import (
	"fmt"
	"strings"
	"time"
)

// Issue is one row of Eland's `@issue` metadata collection: the issue title and
// description supplied when the issue was admitted. The newest row wins.
type Issue struct {
	Version     int    `json:"version"`
	Issue       string `json:"issue"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	TS          string `json:"ts"`
}

// DecodeIssue decodes one version-1 issue metadata row. An unknown field,
// version, missing issue or invalid timestamp is refused.
func DecodeIssue(raw []byte) (Issue, error) {
	var row Issue
	if err := strictFields(raw, &row); err != nil {
		return Issue{}, fmt.Errorf("decode @issue: %w", err)
	}
	if row.Version != 1 {
		return Issue{}, fmt.Errorf("decode @issue: version %d is not 1", row.Version)
	}
	if strings.TrimSpace(row.Issue) == "" {
		return Issue{}, fmt.Errorf("decode @issue: issue is absent")
	}
	if strings.TrimSpace(row.TS) == "" {
		return Issue{}, fmt.Errorf("decode @issue: ts is absent")
	}
	if _, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(row.TS)); err != nil {
		return Issue{}, fmt.Errorf("decode @issue: ts %q is not RFC3339: %v", row.TS, err)
	}
	return row, nil
}
