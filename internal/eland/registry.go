// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// Registry appends Eland's durable record. The production implementation is the
// Sassaby `[_count]` selector; tests can substitute a plain appender.
type Registry interface {
	Append(leaf string, row InterventionRow) error
}

// SassabyRegistry appends one @interventions row through the mount's own append
// selector. It never rewrites an existing row and never uses a plain-file
// fallback.
type SassabyRegistry struct{}

// Append writes one row to <leaf>/@interventions[_count].
func (SassabyRegistry) Append(leaf string, row InterventionRow) error {
	encoded, err := json.Marshal(row)
	if err != nil {
		return err
	}
	path := filepath.Join(leaf, "@interventions")
	file, err := os.OpenFile(path+"[_count]", os.O_CREATE|os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(append(encoded, '\n'))
	return errors.Join(writeErr, file.Close())
}

// PublishMCP replaces the leaf's `@mcp` snapshot with this Eland instance's
// running MCP servers. The registry is a fleet fact for the issue, not an
// intervention, so it lives in its own collection and is REPLACED rather than
// appended: a stale address is worse than no address.
func (SassabyRegistry) PublishMCP(leaf string, registry MCPRegistry) error {
	encoded, err := json.Marshal(registry)
	if err != nil {
		return err
	}
	path := filepath.Join(leaf, "@mcp")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(append(encoded, '\n'))
	return errors.Join(writeErr, file.Close())
}

// RemoveMCP drops the leaf's `@mcp` snapshot when this Eland stops owning the
// servers it named.
func (SassabyRegistry) RemoveMCP(leaf string) error {
	err := os.Remove(filepath.Join(leaf, "@mcp"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
