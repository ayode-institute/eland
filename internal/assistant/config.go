// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package assistant launches and drives Eland-owned assistant sessions.
package assistant

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrConfig classifies a configuration that cannot be used.
var ErrConfig = errors.New("assistant configuration refused")

// Config is the optional Eland assistant configuration.
type Config struct {
	Version   int             `json:"version"`
	Assistant AssistantConfig `json:"assistant"`
}

// AssistantConfig names the role, model, routing pair and role document.
type AssistantConfig struct {
	Enabled bool   `json:"enabled"`
	Role    string `json:"role"`
	Model   string `json:"model"`
	Effort  string `json:"effort,omitempty"`
	Agents  string `json:"agents,omitempty"`
	Report  string `json:"report,omitempty"`
	// RoleDocument is optional; it defaults to <config-dir>/assistant/role.md.
	RoleDocument string `json:"roleDocument,omitempty"`
	// Access is "mirror" (the default) or "read-only".
	Access string `json:"access,omitempty"`
	// TurnTimeout bounds one assistant turn. MaxTurns bounds a conversation.
	TurnTimeout string `json:"turnTimeout,omitempty"`
	MaxTurns    int    `json:"maxTurns,omitempty"`
	// Klipspringer is optional; the requesting launch or PATH supplies it.
	Klipspringer string `json:"klipspringer,omitempty"`
}

// Load reads one Eland assistant config. An absent file returns the zero Config and
// os.ErrNotExist so the caller can distinguish "not configured" from a refusal.
func Load(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var config Config
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return Config{}, fmt.Errorf("%w: %s: %v", ErrConfig, path, err)
	}
	if config.Version != 1 {
		return Config{}, fmt.Errorf("%w: %s: version %d is not 1", ErrConfig, path, config.Version)
	}
	config.Assistant.Role = strings.TrimSpace(config.Assistant.Role)
	if config.Assistant.Role == "" {
		config.Assistant.Role = "oribi-assistant"
	}
	config.Assistant.Model = strings.TrimSpace(config.Assistant.Model)
	config.Assistant.Effort = strings.TrimSpace(config.Assistant.Effort)
	if config.Assistant.Enabled {
		if config.Assistant.Model == "" {
			return Config{}, fmt.Errorf("%w: %s: assistant.model is absent", ErrConfig, path)
		}
		if config.Assistant.Access == "" {
			config.Assistant.Access = "mirror"
		}
		switch config.Assistant.Access {
		case "mirror":
		case "read-only":
			return Config{}, fmt.Errorf("%w: %s: assistant.access read-only is not implemented; use mirror", ErrConfig, path)
		default:
			return Config{}, fmt.Errorf("%w: %s: assistant.access %q is not mirror", ErrConfig, path, config.Assistant.Access)
		}
		if config.Assistant.TurnTimeout == "" {
			config.Assistant.TurnTimeout = "10m"
		}
		if _, err := time.ParseDuration(config.Assistant.TurnTimeout); err != nil {
			return Config{}, fmt.Errorf("%w: %s: assistant.turnTimeout %q: %v", ErrConfig, path, config.Assistant.TurnTimeout, err)
		}
		if config.Assistant.MaxTurns <= 0 {
			config.Assistant.MaxTurns = 24
		}
		for name, value := range map[string]string{
			"agents": config.Assistant.Agents, "report": config.Assistant.Report,
			"roleDocument": config.Assistant.RoleDocument, "klipspringer": config.Assistant.Klipspringer,
		} {
			if value != "" && !cleanAbsolute(value) {
				return Config{}, fmt.Errorf("%w: %s: assistant.%s %q is not a clean absolute path", ErrConfig, path, name, value)
			}
		}
		if (config.Assistant.Agents == "") != (config.Assistant.Report == "") {
			return Config{}, fmt.Errorf("%w: %s: assistant.agents and assistant.report must be set together", ErrConfig, path)
		}
		if config.Assistant.RoleDocument == "" {
			config.Assistant.RoleDocument = filepath.Join(filepath.Dir(path), "assistant", "role.md")
		}
		if _, err := os.Stat(config.Assistant.RoleDocument); err != nil {
			return Config{}, fmt.Errorf("%w: %s: role document %s: %v", ErrConfig, path, config.Assistant.RoleDocument, err)
		}
	}
	return config, nil
}

// DefaultPath returns the operator's Eland assistant config file, honoring XDG.
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "eland", "assistant.json"), nil
}

// TurnLimit parses the configured bound.
func (a AssistantConfig) TurnLimit() time.Duration {
	d, err := time.ParseDuration(a.TurnTimeout)
	if err != nil {
		return 10 * time.Minute
	}
	return d
}

func cleanAbsolute(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path
}
