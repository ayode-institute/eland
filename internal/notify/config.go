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
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Config is the human-designated OpenCode session for Eland notifications.
// It is stored under ~/.config/eland/opencode/config.json and is the only
// routing authority for eland-notify.
type Config struct {
	Version      int    `json:"version"`
	Enabled      bool   `json:"enabled"`
	SessionID    string `json:"sessionId"`
	ServerURL    string `json:"serverUrl"`
	PasswordFile string `json:"passwordFile,omitempty"`
	UpdatedAt    string `json:"updatedAt,omitempty"`
	UpdatedBy    string `json:"updatedBy,omitempty"`
}

func DefaultConfigPath() (string, error) {
	directory, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config directory: %w", err)
	}
	return filepath.Join(directory, "eland", "opencode", "config.json"), nil
}

func DefaultPasswordFile() (string, error) {
	directory, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config directory: %w", err)
	}
	return filepath.Join(directory, "opencode", "service.json"), nil
}

func (config Config) Validate() error {
	if config.Version != 1 {
		return fmt.Errorf("config version must be 1")
	}
	if !config.Enabled {
		return nil
	}
	if strings.TrimSpace(config.SessionID) == "" {
		return fmt.Errorf("sessionId is required")
	}
	parsed, err := url.Parse(strings.TrimSpace(config.ServerURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return fmt.Errorf("serverUrl must be an absolute HTTP(S) URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("serverUrl scheme must be http or https")
	}
	host := parsed.Hostname()
	if host == "" {
		return fmt.Errorf("serverUrl has no host")
	}
	if host != "localhost" {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return fmt.Errorf("serverUrl host %q must be loopback", host)
		}
	}
	if strings.TrimSpace(config.PasswordFile) == "" {
		return fmt.Errorf("passwordFile is required")
	}
	if !filepath.IsAbs(config.PasswordFile) || filepath.Clean(config.PasswordFile) != config.PasswordFile {
		return fmt.Errorf("passwordFile %q must be a clean absolute path", config.PasswordFile)
	}
	if strings.TrimSpace(config.UpdatedAt) != "" {
		if _, err := time.Parse(time.RFC3339Nano, config.UpdatedAt); err != nil {
			return fmt.Errorf("updatedAt %q is not RFC3339: %v", config.UpdatedAt, err)
		}
	}
	return nil
}

func LoadConfig(path string) (Config, error) {
	if strings.TrimSpace(path) == "" {
		defaultPath, err := DefaultConfigPath()
		if err != nil {
			return Config{}, err
		}
		path = defaultPath
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	if len(raw) > 1<<20 {
		return Config{}, fmt.Errorf("config %s is too large", path)
	}
	var config Config
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return Config{}, fmt.Errorf("decode config %s: %w", path, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("config %s has trailing content", path)
	}
	if config.PasswordFile == "" {
		if defaultPassword, err := DefaultPasswordFile(); err == nil {
			config.PasswordFile = defaultPassword
		}
	}
	if err := config.Validate(); err != nil {
		return Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	return config, nil
}

// PrepareConfig applies defaults (version, default password file, current
// updated timestamp when empty) and validates the result before any write or
// designation side effect.
func PrepareConfig(config Config) (Config, error) {
	if config.Version == 0 {
		config.Version = 1
	}
	if strings.TrimSpace(config.PasswordFile) == "" {
		defaultPassword, err := DefaultPasswordFile()
		if err != nil {
			return Config{}, err
		}
		config.PasswordFile = defaultPassword
	}
	if strings.TrimSpace(config.UpdatedAt) == "" {
		config.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if err := config.Validate(); err != nil {
		return Config{}, err
	}
	return config, nil
}

// WriteConfig writes the designation config atomically with 0600 permissions.
func WriteConfig(path string, config Config) (Config, error) {
	if strings.TrimSpace(path) == "" {
		defaultPath, err := DefaultConfigPath()
		if err != nil {
			return Config{}, err
		}
		path = defaultPath
	}
	config, err := PrepareConfig(config)
	if err != nil {
		return Config{}, err
	}
	encoded, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return Config{}, err
	}
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return Config{}, fmt.Errorf("create config directory: %w", err)
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		return Config{}, fmt.Errorf("secure config directory: %w", err)
	}
	temporary, err := os.CreateTemp(directory, ".config.*.tmp")
	if err != nil {
		return Config{}, fmt.Errorf("create config temporary file: %w", err)
	}
	temporaryPath := temporary.Name()
	cleanup := func() { _ = os.Remove(temporaryPath) }
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		cleanup()
		return Config{}, fmt.Errorf("secure config temporary file: %w", err)
	}
	if _, err := temporary.Write(append(encoded, '\n')); err != nil {
		_ = temporary.Close()
		cleanup()
		return Config{}, fmt.Errorf("write config: %w", err)
	}
	if err := temporary.Close(); err != nil {
		cleanup()
		return Config{}, fmt.Errorf("close config: %w", err)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		cleanup()
		return Config{}, fmt.Errorf("publish config: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return Config{}, fmt.Errorf("secure config: %w", err)
	}
	return config, nil
}

// ReadPasswordFile accepts either the OpenCode service.json object
// ({"password":"..."}) or a plain password file.
func ReadPasswordFile(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		defaultPassword, err := DefaultPasswordFile()
		if err != nil {
			return "", err
		}
		path = defaultPassword
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read password file: %w", err)
	}
	if len(raw) > 1<<20 {
		return "", fmt.Errorf("password file %s is too large", path)
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return "", fmt.Errorf("password file %s is empty", path)
	}
	if strings.HasPrefix(trimmed, "{") {
		var document struct {
			Password string `json:"password"`
		}
		if err := json.Unmarshal(raw, &document); err != nil {
			return "", fmt.Errorf("decode password file %s: %w", path, err)
		}
		if strings.TrimSpace(document.Password) == "" {
			return "", fmt.Errorf("password file %s carries no password", path)
		}
		return document.Password, nil
	}
	return trimmed, nil
}
