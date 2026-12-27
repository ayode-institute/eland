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

// RouteStates returns the leaf's `@state` history, newest first, bounded to
// limit, with the total count.
//
// The last row is the current route state and result; the history is what says
// how the run arrived there. A leaf written before the v2 contract has no
// `@state` collection, and that is reported as no history rather than an error.
func (l *Leaf) RouteStates(limit int) ([]records.RouteState, int, error) {
	rows, err := sassaby.All(filepath.Join(l.Path, "@state"))
	if err != nil {
		if errors.Is(err, sassaby.ErrNoRecord) {
			return nil, 0, nil
		}
		return nil, 0, err
	}
	out := make([]records.RouteState, 0, len(rows))
	for _, row := range rows {
		decoded, err := records.DecodeRouteState(row.Bytes)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, decoded)
	}
	total := len(out)
	// Oldest-first on disk; the reader shows a history newest first.
	for left, right := 0, len(out)-1; left < right; left, right = left+1, right-1 {
		out[left], out[right] = out[right], out[left]
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, total, nil
}

// LastRouteState returns the newest `@state` row, or nil when the leaf has none.
func (l *Leaf) LastRouteState() (*records.RouteState, error) {
	states, total, err := l.RouteStates(1)
	if err != nil || total == 0 {
		return nil, err
	}
	return &states[0], nil
}
