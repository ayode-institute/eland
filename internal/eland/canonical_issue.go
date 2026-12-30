// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/ayode-institute/eland/internal/view/records"
)

// canonicalIssueForLeaf resolves the canonical display spelling of an issue
// from the existing leaf's authoritative writer records. Identity is compared
// with records.IssueID, so a project-path spelling (dots reduced to hyphens for
// the filesystem) never creates a second issue identity. When no leaf record
// exists yet, the supplied spelling is stored as the canonical spelling.
func canonicalIssueForLeaf(registryRoot, storageRoot, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	wanted, err := records.ParseIssueID(raw)
	if err != nil {
		return raw
	}
	matches := func(candidate string) bool {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			return false
		}
		id, err := records.ParseIssueID(candidate)
		return err == nil && id.Same(wanted)
	}
	choose := func(candidate string) (string, bool) {
		if matches(candidate) {
			return strings.TrimSpace(candidate), true
		}
		return "", false
	}
	// The issue's local state snapshots carry the canonical issue written by
	// the route itself. Prefer them over queue metadata projections, which may
	// have been appended from a request carrying a filesystem spelling.
	if stateDir := derivedStateDir(storageRoot, raw); stateDir != "" {
		for _, name := range []string{"workflow.json", "liveness.json"} {
			body, readErr := os.ReadFile(filepath.Join(stateDir, name))
			if readErr != nil {
				continue
			}
			var row struct {
				Issue string `json:"issue"`
			}
			if json.Unmarshal(body, &row) == nil {
				if canonical, ok := choose(row.Issue); ok {
					return canonical
				}
			}
		}
	}
	leaf := derivedRegistryLeaf(registryRoot, raw)
	if leaf == "" {
		return raw
	}
	if canonical, ok := canonicalIssueFromJSONLines(filepath.Join(leaf, "@state"), false, choose); ok {
		return canonical
	}
	if canonical, ok := canonicalIssueFromJSONLines(filepath.Join(leaf, "@session"), false, choose); ok {
		return canonical
	}
	// @issue and @attempts are append-only projections. The earliest matching
	// row is the original admission spelling and survives later projections;
	// @state was checked first because it is written by the route itself.
	if canonical, ok := canonicalIssueFromJSONLines(filepath.Join(leaf, "@issue"), true, choose); ok {
		return canonical
	}
	if canonical, ok := canonicalIssueFromJSONLines(filepath.Join(leaf, "@attempts"), true, choose); ok {
		return canonical
	}
	return raw
}

func canonicalIssueFromJSONLines(path string, first bool, choose func(string) (string, bool)) (string, bool) {
	body, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var selected string
	found := false
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, `"_metadata"`) {
			continue
		}
		var row struct {
			Issue string `json:"issue"`
		}
		if json.Unmarshal([]byte(line), &row) != nil {
			continue
		}
		canonical, ok := choose(row.Issue)
		if !ok {
			continue
		}
		if first {
			return canonical, true
		}
		selected, found = canonical, true
	}
	return selected, found
}
