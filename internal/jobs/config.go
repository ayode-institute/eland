// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package jobs implements Eland's operator-scheduled job runner.
package jobs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ConfigVersion is the supported scheduled-jobs config version.
const ConfigVersion = 1

// TimestampVariable is the invocation-time placeholder expanded in a job's
// logPath and arguments.
const TimestampVariable = "${utcTimestamp}"

// ErrConfig classifies every scheduled-jobs configuration Eland refuses.
var ErrConfig = errors.New("jobs configuration refused")

// Config is the operator's scheduled-jobs configuration.
type Config struct {
	Version int        `json:"version"`
	Jobs    JobsConfig `json:"jobs"`
}

// JobsConfig is the top-level jobs node: the lifecycle JSONL log destination
// and the job definitions. Jobs may be empty.
type JobsConfig struct {
	LogPath string `json:"logPath"`
	Jobs    []Job  `json:"jobs"`
}

// Job is one scheduled script, its crontab expression, arguments and log
// destination.
type Job struct {
	Name       string   `json:"name"`
	Schedule   string   `json:"schedule"`
	Executable string   `json:"executable"`
	Arguments  []string `json:"arguments"`
	LogPath    string   `json:"logPath"`
}

// DefaultConfigPath returns the operator's scheduled-jobs config file, honoring
// XDG_CONFIG_HOME through os.UserConfigDir.
func DefaultConfigPath() (string, error) {
	directory, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config directory: %w", err)
	}
	return filepath.Join(directory, "eland", "jobs", "config.json"), nil
}

// LoadConfig reads and validates one scheduled-jobs config. A missing file
// returns an error matching os.ErrNotExist so the caller can treat absence as
// zero jobs.
func LoadConfig(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	return ParseConfig(raw, path)
}

// ParseConfig validates raw scheduled-jobs config bytes. Unknown fields,
// trailing content and any invalid job refuse the whole document rather than
// half-using it.
func ParseConfig(raw []byte, path string) (Config, error) {
	if len(raw) > 1<<20 {
		return Config{}, fmt.Errorf("%w: %s is too large", ErrConfig, path)
	}
	var config Config
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return Config{}, fmt.Errorf("%w: %s: %v", ErrConfig, path, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("%w: %s has trailing content", ErrConfig, path)
	}
	if config.Version != ConfigVersion {
		return Config{}, fmt.Errorf("%w: %s: version must be %d", ErrConfig, path, ConfigVersion)
	}
	logPath, err := cleanConfiguredPath(config.Jobs.LogPath)
	if err != nil {
		return Config{}, fmt.Errorf("%w: %s: jobs.logPath %v", ErrConfig, path, err)
	}
	config.Jobs.LogPath = logPath
	if config.Jobs.Jobs == nil {
		config.Jobs.Jobs = []Job{}
	}
	for index := range config.Jobs.Jobs {
		job := &config.Jobs.Jobs[index]
		job.Name = strings.TrimSpace(job.Name)
		if job.Name == "" {
			return Config{}, fmt.Errorf("%w: %s: jobs.jobs[%d].name is required", ErrConfig, path, index)
		}
		job.Schedule = strings.TrimSpace(job.Schedule)
		if job.Schedule == "" {
			return Config{}, fmt.Errorf("%w: %s: jobs.jobs[%d].schedule is required", ErrConfig, path, index)
		}
		if _, err := ParseSchedule(job.Schedule); err != nil {
			return Config{}, fmt.Errorf("%w: %s: jobs.jobs[%d].schedule: %v", ErrConfig, path, index, err)
		}
		executable, err := cleanConfiguredPath(job.Executable)
		if err != nil {
			return Config{}, fmt.Errorf("%w: %s: jobs.jobs[%d].executable %v", ErrConfig, path, index, err)
		}
		job.Executable = executable
		if job.Arguments == nil {
			job.Arguments = []string{}
		}
		jobLogPath, err := cleanConfiguredPath(job.LogPath)
		if err != nil {
			return Config{}, fmt.Errorf("%w: %s: jobs.jobs[%d].logPath %v", ErrConfig, path, index, err)
		}
		job.LogPath = jobLogPath
	}
	return config, nil
}

// FormatUTCTimestamp formats an instant as RFC 3339 in UTC with exactly six
// digits of microsecond precision.
func FormatUTCTimestamp(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000000Z07:00")
}

// InterpolateTimestamp replaces every ${utcTimestamp} occurrence with the
// invocation timestamp.
func InterpolateTimestamp(value string, at time.Time) string {
	return strings.ReplaceAll(value, TimestampVariable, FormatUTCTimestamp(at))
}

// cleanConfiguredPath requires a clean absolute path, expanding a leading ~/.
func cleanConfiguredPath(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("is required")
	}
	if value == "~" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("cannot resolve home directory: %v", err)
		}
		value = home
	} else if strings.HasPrefix(value, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("cannot resolve home directory: %v", err)
		}
		value = filepath.Join(home, value[2:])
	}
	if !filepath.IsAbs(value) || filepath.Clean(value) != value {
		return "", fmt.Errorf("%q must be a clean absolute path", value)
	}
	return value, nil
}
