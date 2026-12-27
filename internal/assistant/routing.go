// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package assistant

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// Route is the resolved assistant role: one model id/effort, with the providers
// Blesbok may choose between.
type Route struct {
	Role      string
	ModelID   string
	Effort    string
	Providers []string
}

type routing struct {
	Providers map[string]struct {
		Models map[string]struct {
			ID                  string         `json:"id"`
			ContextWindowTokens int            `json:"context_window_tokens"`
			Parameters          map[string]any `json:"parameters"`
		} `json:"models"`
	} `json:"providers"`
	Agents map[string]struct {
		Selection string `json:"selection"`
		Choices   []struct {
			Provider string `json:"provider"`
			Model    string `json:"model"`
		} `json:"choices"`
	} `json:"agents"`
}

// ValidateRouting reads a routing document and proves that every choice of the
// dedicated assistant role resolves to the configured model and effort. Oribi
// does not rewrite the document; a mismatch is refused before launch.
func ValidateRouting(path, role, model, effort string) (Route, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Route{}, fmt.Errorf("%w: routing document %s: %v", ErrConfig, path, err)
	}
	var document routing
	if err := json.Unmarshal(raw, &document); err != nil {
		return Route{}, fmt.Errorf("%w: routing document %s is not JSON: %v", ErrConfig, path, err)
	}
	agent, ok := document.Agents[role]
	if !ok {
		return Route{}, fmt.Errorf("%w: routing document %s has no %q role", ErrConfig, path, role)
	}
	if len(agent.Choices) == 0 {
		return Route{}, fmt.Errorf("%w: role %q has no choices", ErrConfig, role)
	}
	route := Route{Role: role, Effort: effort}
	seenProvider := map[string]bool{}
	for index, choice := range agent.Choices {
		provider, ok := document.Providers[choice.Provider]
		if !ok {
			return Route{}, fmt.Errorf("%w: role %q choice %d names provider %q, which the document does not declare", ErrConfig, role, index, choice.Provider)
		}
		profile, ok := provider.Models[choice.Model]
		if !ok {
			return Route{}, fmt.Errorf("%w: role %q choice %d names model %q, which provider %q does not declare", ErrConfig, role, index, choice.Model, choice.Provider)
		}
		if !modelMatches(profile.ID, choice.Model, model) {
			return Route{}, fmt.Errorf("%w: role %q choice %d is %q (%s), not the configured model %q", ErrConfig, role, index, choice.Model, profile.ID, model)
		}
		profileEffort := effortOf(profile.Parameters)
		if effort != "" && profileEffort != effort {
			return Route{}, fmt.Errorf("%w: role %q choice %d has effort %q, not the configured %q", ErrConfig, role, index, profileEffort, effort)
		}
		if route.ModelID == "" {
			route.ModelID = profile.ID
		} else if route.ModelID != profile.ID {
			return Route{}, fmt.Errorf("%w: role %q choices resolve to different model ids %q and %q", ErrConfig, role, route.ModelID, profile.ID)
		}
		if route.Effort == "" {
			route.Effort = profileEffort
		}
		if !seenProvider[choice.Provider] {
			route.Providers = append(route.Providers, choice.Provider)
			seenProvider[choice.Provider] = true
		}
	}
	return route, nil
}

// ValidateReport checks the parts of a Blesbok report Oribi can check without
// re-deriving the gateway's binding. Blesbok verifies the config digest.
func ValidateReport(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("%w: validation report %s: %v", ErrConfig, path, err)
	}
	var report struct {
		Mode        string            `json:"mode"`
		Diagnostics []string          `json:"diagnostics"`
		Models      []json.RawMessage `json:"models"`
		Providers   []json.RawMessage `json:"providers"`
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		return fmt.Errorf("%w: validation report %s is not JSON: %v", ErrConfig, path, err)
	}
	if report.Mode != "live" {
		return fmt.Errorf("%w: validation report %s is %q, not live", ErrConfig, path, report.Mode)
	}
	if report.Diagnostics == nil || len(report.Diagnostics) != 0 {
		return fmt.Errorf("%w: validation report %s does not prove a clean validation", ErrConfig, path)
	}
	if len(report.Models) == 0 || len(report.Providers) == 0 {
		return fmt.Errorf("%w: validation report %s is incomplete", ErrConfig, path)
	}
	return nil
}

func modelMatches(id, key, want string) bool {
	if want == id || want == key {
		return true
	}
	if slash := strings.LastIndex(id, "/"); slash >= 0 && want == id[slash+1:] {
		return true
	}
	return false
}

func effortOf(parameters map[string]any) string {
	reasoning, ok := parameters["reasoning"].(map[string]any)
	if !ok {
		return ""
	}
	effort, _ := reasoning["effort"].(string)
	return strings.TrimSpace(effort)
}
