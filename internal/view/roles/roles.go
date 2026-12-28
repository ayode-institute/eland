// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package roles reads the purposes, selections and choices an agents
// configuration declares.
//
// The configuration is a foreign document: it carries providers, per-role
// selection and choices, instructions and capabilities. This package reads only
// the role fields the view needs: each agent's description, selection mode,
// choices, and the provider model profiles those choices name.
package roles

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// Choice is one provider/profile pair an agent may resolve to.
type Choice struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// ModelProfile is one provider's named profile entry.
type ModelProfile struct {
	ID         string `json:"id"`
	Parameters struct {
		Reasoning struct {
			Effort string `json:"effort"`
		} `json:"reasoning"`
	} `json:"parameters"`
}

// Provider is one provider's declared model profiles.
type Provider struct {
	Models map[string]ModelProfile `json:"models"`
}

// Agent is the part of one agents entry the views consume.
type Agent struct {
	Description string   `json:"description"`
	Selection   string   `json:"selection"`
	Choices     []Choice `json:"choices"`
}

// Document is the part of the configuration the views consume.
type Document struct {
	Providers map[string]Provider `json:"providers"`
	Agents    map[string]Agent    `json:"agents"`
}

// ReadDocument reads the configuration document.
func ReadDocument(path string) (Document, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Document{}, fmt.Errorf("read agents configuration: %w", err)
	}
	var document Document
	if err := json.Unmarshal(raw, &document); err != nil {
		return Document{}, fmt.Errorf("agents configuration is not readable JSON: %w", err)
	}
	if len(document.Agents) == 0 {
		return Document{}, fmt.Errorf("agents configuration defines no agents")
	}
	return document, nil
}

// Read returns each role's recorded purpose, keyed by role name. A role whose
// entry carries no description is absent from the map rather than mapped to an
// empty string: the caller shows no purpose, never a blank one it would have to
// explain.
func Read(path string) (map[string]string, error) {
	document, err := ReadDocument(path)
	if err != nil {
		return nil, err
	}
	purposes := make(map[string]string, len(document.Agents))
	for name, agent := range document.Agents {
		if purpose := strings.TrimSpace(agent.Description); purpose != "" {
			purposes[name] = purpose
		}
	}
	return purposes, nil
}
