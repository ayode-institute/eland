// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package roles reads the purposes an agents configuration declares.
//
// The configuration is a foreign document: it carries providers, per-role
// selection and choices, instructions and capabilities. This package reads one
// field — the `description` each entry under `agents` may carry — because a
// role's purpose is the one thing Oribi shows that the registry itself does not
// record. Everything else in the document belongs to the writers that consume
// it.
package roles

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// Agent is the part of one agents entry this reader consumes.
type Agent struct {
	Description string `json:"description"`
}

// Document is the part of the configuration this reader consumes.
type Document struct {
	Agents map[string]Agent `json:"agents"`
}

// Read returns each role's recorded purpose, keyed by role name. A role whose
// entry carries no description is absent from the map rather than mapped to an
// empty string: the caller shows no purpose, never a blank one it would have to
// explain.
func Read(path string) (map[string]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read agents configuration: %w", err)
	}
	var document Document
	if err := json.Unmarshal(raw, &document); err != nil {
		return nil, fmt.Errorf("agents configuration is not readable JSON: %w", err)
	}
	if len(document.Agents) == 0 {
		return nil, fmt.Errorf("agents configuration defines no agents")
	}
	purposes := make(map[string]string, len(document.Agents))
	for name, agent := range document.Agents {
		if purpose := strings.TrimSpace(agent.Description); purpose != "" {
			purposes[name] = purpose
		}
	}
	return purposes, nil
}
