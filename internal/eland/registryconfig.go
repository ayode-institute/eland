// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrRegistryConfig classifies every registry configuration this package refuses.
var ErrRegistryConfig = errors.New("registry configuration refused")

// RegistryConfig is Eland's host configuration for the Sassaby registry: where
// the mount lives and, optionally, how Eland brings it up at startup.
type RegistryConfig struct {
	Version           int         `json:"version"`
	RegistryDirectory string      `json:"registryDirectory"`
	Mount             MountConfig `json:"mount"`
	Queue             QueueConfig `json:"queue"`
	// StorageRoot is where host state that is not a document lives: the worker's
	// pid file and log, which cannot sit inside the document store.
	StorageRoot string `json:"storageRoot,omitempty"`
	// Projects are checkout roots whose .agents/board/transition-handlers.json
	// the queue worker may run. Empty keeps queue.handlers as the only registry.
	// A project's board is composed only when its map sets enabled: true.
	Projects []string `json:"projects,omitempty"`
}

// QueueConfig declares the Nyala worker Eland ensures. Ensure is opt-in, and it
// requires a handlers file: a worker with no declared handlers would refuse every
// job it claimed, which is a configuration defect rather than a worker.
type QueueConfig struct {
	Ensure      bool   `json:"ensure"`
	Binary      string `json:"binary,omitempty"`
	StoreRoot   string `json:"storeRoot,omitempty"`
	Handlers    string `json:"handlers,omitempty"`
	Concurrency int    `json:"concurrency,omitempty"`
	PIDFile     string `json:"pidFile,omitempty"`
	LogPath     string `json:"logPath,omitempty"`
	WaitMillis  int    `json:"waitMillis,omitempty"`
}

// MountConfig declares the mount Eland ensures. Ensure is opt-in: a host that
// manages the mount elsewhere leaves it false and Eland only reads the root.
type MountConfig struct {
	Ensure          bool   `json:"ensure"`
	Sassaby         string `json:"sassaby,omitempty"`
	SourceDirectory string `json:"sourceDirectory,omitempty"`
	MaxPadding      int64  `json:"maxPadding,omitempty"`
	MaxBytes        int64  `json:"maxBytes,omitempty"`
	WaitSeconds     int    `json:"waitSeconds,omitempty"`
	LogPath         string `json:"logPath,omitempty"`
}

// defaultRegistryConfigPath is the operator's Eland configuration directory,
// beside mcp.json and runtime.json.
func DefaultRegistryConfigPath() string {
	if base := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); base != "" {
		return filepath.Join(base, "eland", "registry.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "eland", "registry.json")
}

// LoadRegistryConfig reads the registry configuration. A missing file is an
// empty configuration; a malformed one is refused rather than half-used.
func LoadRegistryConfig(path string) (RegistryConfig, error) {
	if strings.TrimSpace(path) == "" {
		return RegistryConfig{}, nil
	}
	expanded, err := expandHome(path)
	if err != nil {
		return RegistryConfig{}, err
	}
	raw, err := os.ReadFile(expanded)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return RegistryConfig{}, nil
		}
		return RegistryConfig{}, fmt.Errorf("%w: %v", ErrRegistryConfig, err)
	}
	var config RegistryConfig
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return RegistryConfig{}, fmt.Errorf("%w: %s: %v", ErrRegistryConfig, expanded, err)
	}
	if config.Version != 1 {
		return RegistryConfig{}, fmt.Errorf("%w: %s: version must be 1", ErrRegistryConfig, expanded)
	}
	if config.RegistryDirectory != "" {
		config.RegistryDirectory, err = expandHome(config.RegistryDirectory)
		if err != nil {
			return RegistryConfig{}, err
		}
		if !filepath.IsAbs(config.RegistryDirectory) {
			return RegistryConfig{}, fmt.Errorf("%w: %s: registryDirectory must be an absolute path", ErrRegistryConfig, expanded)
		}
	}
	if config.Mount.Sassaby != "" {
		config.Mount.Sassaby, err = expandHome(config.Mount.Sassaby)
		if err != nil {
			return RegistryConfig{}, err
		}
	}
	if config.Mount.SourceDirectory != "" {
		config.Mount.SourceDirectory, err = expandHome(config.Mount.SourceDirectory)
		if err != nil {
			return RegistryConfig{}, err
		}
		if !filepath.IsAbs(config.Mount.SourceDirectory) {
			return RegistryConfig{}, fmt.Errorf("%w: %s: mount.sourceDirectory must be an absolute path", ErrRegistryConfig, expanded)
		}
	}
	if config.Mount.LogPath != "" {
		config.Mount.LogPath, err = expandHome(config.Mount.LogPath)
		if err != nil {
			return RegistryConfig{}, err
		}
		if !filepath.IsAbs(config.Mount.LogPath) {
			return RegistryConfig{}, fmt.Errorf("%w: %s: mount.logPath must be an absolute path", ErrRegistryConfig, expanded)
		}
	}
	if config.Mount.Ensure && config.Mount.SourceDirectory == "" {
		return RegistryConfig{}, fmt.Errorf("%w: %s: mount.ensure needs mount.sourceDirectory", ErrRegistryConfig, expanded)
	}
	for name, value := range map[string]*string{
		"queue.binary":    &config.Queue.Binary,
		"queue.storeRoot": &config.Queue.StoreRoot,
		"queue.handlers":  &config.Queue.Handlers,
		"queue.pidFile":   &config.Queue.PIDFile,
		"queue.logPath":   &config.Queue.LogPath,
	} {
		if strings.TrimSpace(*value) == "" {
			continue
		}
		expandedValue, expandErr := expandHome(*value)
		if expandErr != nil {
			return RegistryConfig{}, expandErr
		}
		*value = expandedValue
		if !filepath.IsAbs(*value) {
			return RegistryConfig{}, fmt.Errorf("%w: %s: %s must be an absolute path", ErrRegistryConfig, expanded, name)
		}
	}
	for i, project := range config.Projects {
		trimmed := strings.TrimSpace(project)
		if trimmed == "" {
			return RegistryConfig{}, fmt.Errorf("%w: %s: projects[%d] is empty", ErrRegistryConfig, expanded, i)
		}
		resolved, err := expandHome(trimmed)
		if err != nil {
			return RegistryConfig{}, err
		}
		if !filepath.IsAbs(resolved) {
			return RegistryConfig{}, fmt.Errorf("%w: %s: projects[%d] must be an absolute path", ErrRegistryConfig, expanded, i)
		}
		info, err := os.Stat(resolved)
		if err != nil || !info.IsDir() {
			return RegistryConfig{}, fmt.Errorf("%w: %s: projects[%d] %s is not a readable directory", ErrRegistryConfig, expanded, i, resolved)
		}
		config.Projects[i] = filepath.Clean(resolved)
	}
	if config.Queue.Ensure && strings.TrimSpace(config.Queue.Handlers) == "" && len(config.Projects) == 0 {
		return RegistryConfig{}, fmt.Errorf("%w: %s: queue.ensure needs queue.handlers or projects", ErrRegistryConfig, expanded)
	}
	return config, nil
}

// expandHome resolves a leading ~ to the operator's home directory.
func expandHome(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || value[0] != '~' {
		return value, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("%w: cannot resolve home directory: %v", ErrRegistryConfig, err)
	}
	if value == "~" {
		return home, nil
	}
	if !strings.HasPrefix(value, "~/") {
		return "", fmt.Errorf("%w: only ~/ paths are expanded: %q", ErrRegistryConfig, value)
	}
	return filepath.Join(home, value[2:]), nil
}
