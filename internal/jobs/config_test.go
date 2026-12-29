// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package jobs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeJobsConfig(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultConfigPathHonorsXDG(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	path, err := DefaultConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(xdg, "eland", "jobs", "config.json"); path != want {
		t.Fatalf("DefaultConfigPath() = %q, want %q", path, want)
	}
}

func TestLoadConfigParsesJobsAndExpandsHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(t.TempDir(), "config.json")
	writeJobsConfig(t, path, `{
		"version": 1,
		"jobs": [
			{"schedule": "*/5 * * * *", "path": "~/bin/first.sh", "logPath": "~/logs/first.log"},
			{"schedule": "0 3 * * SUN", "path": "/usr/local/bin/second", "logPath": "/var/log/second.log"}
		]
	}`)
	config, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if config.Version != 1 || len(config.Jobs) != 2 {
		t.Fatalf("config = %+v", config)
	}
	if config.Jobs[0].Path != filepath.Join(home, "bin/first.sh") {
		t.Errorf("path = %q, want expanded home path", config.Jobs[0].Path)
	}
	if config.Jobs[0].LogPath != filepath.Join(home, "logs/first.log") {
		t.Errorf("logPath = %q, want expanded home path", config.Jobs[0].LogPath)
	}
	if config.Jobs[1].Schedule != "0 3 * * SUN" || config.Jobs[1].Path != "/usr/local/bin/second" || config.Jobs[1].LogPath != "/var/log/second.log" {
		t.Errorf("second job = %+v", config.Jobs[1])
	}
}

func TestLoadConfigAcceptsZeroJobs(t *testing.T) {
	for _, body := range []string{
		`{"version":1,"jobs":[]}`,
		`{"version":1}`,
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		writeJobsConfig(t, path, body)
		config, err := LoadConfig(path)
		if err != nil {
			t.Fatalf("LoadConfig(%s) = %v", body, err)
		}
		if len(config.Jobs) != 0 {
			t.Fatalf("LoadConfig(%s) loaded %d jobs, want 0", body, len(config.Jobs))
		}
	}
}

func TestLoadConfigReturnsNotExistForMissingFile(t *testing.T) {
	_, err := LoadConfig(filepath.Join(t.TempDir(), "missing", "config.json"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("LoadConfig missing = %v, want os.ErrNotExist", err)
	}
}

func TestLoadConfigRefusesInvalidDocuments(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"version", `{"version":2,"jobs":[]}`, "version"},
		{"unknown field", `{"version":1,"jobs":[],"legacy":true}`, "unknown"},
		{"trailing content", `{"version":1,"jobs":[]} {"version":1}`, "trailing"},
		{"missing schedule", `{"version":1,"jobs":[{"path":"/bin/true","logPath":"/tmp/j.log"}]}`, "schedule"},
		{"invalid cron", `{"version":1,"jobs":[{"schedule":"bad","path":"/bin/true","logPath":"/tmp/j.log"}]}`, "crontab"},
		{"missing path", `{"version":1,"jobs":[{"schedule":"* * * * *","logPath":"/tmp/j.log"}]}`, "path"},
		{"relative path", `{"version":1,"jobs":[{"schedule":"* * * * *","path":"bin/job","logPath":"/tmp/j.log"}]}`, "absolute"},
		{"unclean path", `{"version":1,"jobs":[{"schedule":"* * * * *","path":"/tmp/a/../job","logPath":"/tmp/j.log"}]}`, "clean"},
		{"missing log", `{"version":1,"jobs":[{"schedule":"* * * * *","path":"/bin/true"}]}`, "logPath"},
		{"relative log", `{"version":1,"jobs":[{"schedule":"* * * * *","path":"/bin/true","logPath":"logs/job.log"}]}`, "absolute"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			writeJobsConfig(t, path, tc.body)
			_, err := LoadConfig(path)
			if err == nil || !errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("LoadConfig = %v, want ErrConfig containing %q", err, tc.want)
			}
		})
	}
}
