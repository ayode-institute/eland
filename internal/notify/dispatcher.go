// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package notify

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	// DispatcherConfigVersion is the supported dispatcher role config version.
	DispatcherConfigVersion = 1
	// DispatcherSpecialAgent is the explicit marker selecting the Eland
	// dispatcher role rather than relying on a directory or role name.
	DispatcherSpecialAgent = "dispatcher"
)

// DispatcherRole is the validated operator-owned dispatcher role package.
type DispatcherRole struct {
	Version          int
	Role             string
	SpecialAgent     string
	Instructions     string
	Directory        string
	ConfigPath       string
	InstructionsPath string
}

type dispatcherRoleConfig struct {
	Version      int    `json:"version"`
	Role         string `json:"role"`
	SpecialAgent string `json:"specialAgent"`
	Instructions string `json:"instructions"`
}

// DefaultDispatcherRoleDirectory returns the operator config directory holding
// the active dispatcher role package.
func DefaultDispatcherRoleDirectory() (string, error) {
	directory, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config directory: %w", err)
	}
	return filepath.Join(directory, "eland", "agent-dispatcher"), nil
}

// LoadDispatcherRole reads and validates the operator-owned dispatcher role
// package. A blank directory resolves the default config directory. The role
// is identified by the explicit specialAgent marker, and its single instruction
// document must be a non-empty regular file inside the role directory.
func LoadDispatcherRole(directory string) (DispatcherRole, error) {
	directory = strings.TrimSpace(directory)
	if directory == "" {
		defaultDirectory, err := DefaultDispatcherRoleDirectory()
		if err != nil {
			return DispatcherRole{}, err
		}
		directory = defaultDirectory
	}
	if !filepath.IsAbs(directory) || filepath.Clean(directory) != directory {
		return DispatcherRole{}, fmt.Errorf("dispatcher role directory %q must be a clean absolute path", directory)
	}
	configPath := filepath.Join(directory, "config.json")
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return DispatcherRole{}, fmt.Errorf("read dispatcher role config %s: %w", configPath, err)
	}
	if len(raw) > 1<<20 {
		return DispatcherRole{}, fmt.Errorf("dispatcher role config %s is too large", configPath)
	}
	var document dispatcherRoleConfig
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return DispatcherRole{}, fmt.Errorf("decode dispatcher role config %s: %w", configPath, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return DispatcherRole{}, fmt.Errorf("dispatcher role config %s has trailing content", configPath)
	}
	if document.Version != DispatcherConfigVersion {
		return DispatcherRole{}, fmt.Errorf("dispatcher role config %s version must be %d", configPath, DispatcherConfigVersion)
	}
	role := strings.TrimSpace(document.Role)
	if role == "" {
		return DispatcherRole{}, fmt.Errorf("dispatcher role config %s requires role", configPath)
	}
	specialAgent := strings.TrimSpace(document.SpecialAgent)
	if specialAgent != DispatcherSpecialAgent {
		return DispatcherRole{}, fmt.Errorf("dispatcher role config %s must declare specialAgent %q", configPath, DispatcherSpecialAgent)
	}
	instructions := strings.TrimSpace(document.Instructions)
	if instructions == "" {
		return DispatcherRole{}, fmt.Errorf("dispatcher role config %s requires instructions", configPath)
	}
	if filepath.IsAbs(instructions) || filepath.Clean(instructions) != instructions || instructions == "." || instructions == ".." || strings.HasPrefix(instructions, ".."+string(os.PathSeparator)) {
		return DispatcherRole{}, fmt.Errorf("dispatcher role instructions %q must be a clean relative path inside the role directory", instructions)
	}
	instructionsPath := filepath.Join(directory, instructions)
	relative, err := filepath.Rel(directory, instructionsPath)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		return DispatcherRole{}, fmt.Errorf("dispatcher role instructions %q escapes the role directory", instructions)
	}
	info, err := os.Lstat(instructionsPath)
	if err != nil {
		return DispatcherRole{}, fmt.Errorf("read dispatcher role instructions %s: %w", instructionsPath, err)
	}
	if !info.Mode().IsRegular() {
		return DispatcherRole{}, fmt.Errorf("dispatcher role instructions %s must be a regular file", instructionsPath)
	}
	if info.Size() == 0 {
		return DispatcherRole{}, fmt.Errorf("dispatcher role instructions %s must not be empty", instructionsPath)
	}
	if info.Size() > 1<<20 {
		return DispatcherRole{}, fmt.Errorf("dispatcher role instructions %s are too large", instructionsPath)
	}
	return DispatcherRole{
		Version:          document.Version,
		Role:             role,
		SpecialAgent:     specialAgent,
		Instructions:     instructions,
		Directory:        directory,
		ConfigPath:       configPath,
		InstructionsPath: instructionsPath,
	}, nil
}
