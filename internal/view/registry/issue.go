// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package registry

import (
	"errors"
	"path/filepath"

	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/eland/internal/view/sassaby"
)

// CurrentIssue returns the newest `@issue` row: Eland's issue-level title and
// description metadata. It returns nil when the leaf records none, which is an
// absence, not an empty title.
func (l *Leaf) CurrentIssue() (*records.Issue, error) {
	row, err := sassaby.Last(filepath.Join(l.Path, "@issue"))
	if err != nil {
		if errors.Is(err, sassaby.ErrNoRecord) {
			return nil, nil
		}
		return nil, err
	}
	issue, err := records.DecodeIssue(row.Bytes)
	if err != nil {
		return nil, err
	}
	return &issue, nil
}
