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

// LatestControl returns the newest `@control` row for one instance, or nil when
// the collection does not exist or holds no row for that instance.
//
// The collection is append-only per leaf and may interleave instances, so the
// matching row is selected by instance rather than by taking the leaf's last
// row. The flat control-events.jsonl audit file is not read: Sassaby @control
// is the authoritative status registry.
func (l *Leaf) LatestControl(instance string) (*records.Control, error) {
	rows, err := sassaby.All(filepath.Join(l.Path, "@control"))
	if err != nil {
		if errors.Is(err, sassaby.ErrNoRecord) {
			return nil, nil
		}
		return nil, err
	}
	var newest *records.Control
	for _, row := range rows {
		decoded, err := records.DecodeControl(row.Bytes)
		if err != nil {
			return nil, err
		}
		if instance != "" && decoded.Instance != "" && decoded.Instance != instance {
			continue
		}
		copy := decoded
		newest = &copy
	}
	return newest, nil
}
