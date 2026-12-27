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

// CurrentAttempt returns the newest `@attempts` row: Eland's projection of the
// issue's current attempt. It returns nil when the leaf records none, which is
// an absence, not a zero: a leaf written before the projection existed still
// answers from its own workflow snapshot.
//
// The projection is a separate collection from `@state` on purpose. `@state` is
// the route the issue walked, so its last row is the last completed step; the
// projection names the ticket that is queued or running now.
func (l *Leaf) CurrentAttempt() (*records.Attempt, error) {
	row, err := sassaby.Last(filepath.Join(l.Path, "@attempts"))
	if err != nil {
		if errors.Is(err, sassaby.ErrNoRecord) {
			return nil, nil
		}
		return nil, err
	}
	attempt, err := records.DecodeAttempt(row.Bytes)
	if err != nil {
		return nil, err
	}
	return &attempt, nil
}
