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
	"time"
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
		"jobs": {
			"logPath": "/tmp/jobs.jsonl",
			"jobs": [
				{"name": "first job", "schedule": "*/5 * * * *", "executable": "~/bin/first.sh", "arguments": ["--at", "${utcTimestamp}"], "logPath": "~/logs/first-${utcTimestamp}.log"},
				{"name": "second job", "schedule": "0 3 * * SUN", "executable": "/usr/local/bin/second", "arguments": [], "logPath": "/var/log/second.log"}
			]
		}
	}`)
	config, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if config.Version != 1 || config.Jobs.LogPath != "/tmp/jobs.jsonl" || len(config.Jobs.Jobs) != 2 {
		t.Fatalf("config = %+v", config)
	}
	first := config.Jobs.Jobs[0]
	if first.Name != "first job" {
		t.Errorf("name = %q, want first job", first.Name)
	}
	if first.Executable != filepath.Join(home, "bin/first.sh") {
		t.Errorf("executable = %q, want expanded home path", first.Executable)
	}
	if first.LogPath != filepath.Join(home, "logs/first-${utcTimestamp}.log") {
		t.Errorf("logPath = %q, want expanded home path with placeholder preserved", first.LogPath)
	}
	if len(first.Arguments) != 2 || first.Arguments[0] != "--at" || first.Arguments[1] != "${utcTimestamp}" {
		t.Errorf("arguments = %+v, want explicit arguments with placeholder preserved", first.Arguments)
	}
	second := config.Jobs.Jobs[1]
	if second.Name != "second job" || second.Schedule != "0 3 * * SUN" || second.Executable != "/usr/local/bin/second" || second.LogPath != "/var/log/second.log" || len(second.Arguments) != 0 {
		t.Errorf("second job = %+v", second)
	}
}

func TestLoadConfigAcceptsZeroJobs(t *testing.T) {
	for _, body := range []string{
		`{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[]}}`,
		`{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl"}}`,
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		writeJobsConfig(t, path, body)
		config, err := LoadConfig(path)
		if err != nil {
			t.Fatalf("LoadConfig(%s) = %v", body, err)
		}
		if config.Jobs.LogPath != "/tmp/jobs.jsonl" || len(config.Jobs.Jobs) != 0 {
			t.Fatalf("LoadConfig(%s) = %+v, want zero jobs", body, config.Jobs)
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
		{"version", `{"version":2,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[]}}`, "version"},
		{"unknown field", `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[]},"legacy":true}`, "unknown"},
		{"trailing content", `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[]}} {"version":1}`, "trailing"},
		{"jobs must be an object", `{"version":1,"jobs":[]}`, "unmarshal"},
		{"missing jobs logPath", `{"version":1,"jobs":{"jobs":[]}}`, "jobs.logPath"},
		{"relative jobs logPath", `{"version":1,"jobs":{"logPath":"jobs.jsonl","jobs":[]}}`, "absolute"},
		{"old path field", `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[{"name":"job","schedule":"* * * * *","path":"/bin/true","executable":"/bin/true","logPath":"/tmp/a.log"}]}}`, "unknown"},
		{"missing name", `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[{"schedule":"* * * * *","executable":"/bin/true","logPath":"/tmp/a.log"}]}}`, "name"},
		{"blank name", `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[{"name":"  ","schedule":"* * * * *","executable":"/bin/true","logPath":"/tmp/a.log"}]}}`, "name"},
		{"missing schedule", `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[{"name":"job","executable":"/bin/true","logPath":"/tmp/a.log"}]}}`, "schedule"},
		{"invalid cron", `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[{"name":"job","schedule":"bad","executable":"/bin/true","logPath":"/tmp/a.log"}]}}`, "crontab"},
		{"missing executable", `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[{"name":"job","schedule":"* * * * *","logPath":"/tmp/a.log"}]}}`, "executable"},
		{"relative executable", `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[{"name":"job","schedule":"* * * * *","executable":"bin/job","logPath":"/tmp/a.log"}]}}`, "absolute"},
		{"unclean executable", `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[{"name":"job","schedule":"* * * * *","executable":"/tmp/a/../job","logPath":"/tmp/a.log"}]}}`, "clean"},
		{"missing logPath", `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[{"name":"job","schedule":"* * * * *","executable":"/bin/true"}]}}`, "logPath"},
		{"relative logPath", `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[{"name":"job","schedule":"* * * * *","executable":"/bin/true","logPath":"logs/job.log"}]}}`, "absolute"},
		{"arguments not strings", `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[{"name":"job","schedule":"* * * * *","executable":"/bin/true","arguments":"--flag","logPath":"/tmp/a.log"}]}}`, "unmarshal"},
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

func TestFormatUTCTimestampIsFixedPrecisionUTC(t *testing.T) {
	zone := time.FixedZone("plus0530", 5*3600+30*60)
	instant := time.Date(2026, 12, 30, 2, 5, 1, 123456000, zone)
	if got, want := FormatUTCTimestamp(instant), "2026-12-29T20:35:01.123456Z"; got != want {
		t.Fatalf("FormatUTCTimestamp = %q, want %q", got, want)
	}
	zeroMicro := time.Date(2026, 12, 29, 20, 35, 1, 0, time.UTC)
	if got, want := FormatUTCTimestamp(zeroMicro), "2026-12-29T20:35:01.000000Z"; got != want {
		t.Fatalf("FormatUTCTimestamp zero micro = %q, want %q", got, want)
	}
	if got, want := InterpolateTimestamp("/logs/${utcTimestamp}.log", instant), "/logs/2026-12-29T20:35:01.123456Z.log"; got != want {
		t.Fatalf("InterpolateTimestamp path = %q, want %q", got, want)
	}
	if got, want := InterpolateTimestamp("${utcTimestamp}-${utcTimestamp}", zeroMicro), "2026-12-29T20:35:01.000000Z-2026-12-29T20:35:01.000000Z"; got != want {
		t.Fatalf("InterpolateTimestamp repeated = %q, want %q", got, want)
	}
	if got := InterpolateTimestamp("literal", zeroMicro); got != "literal" {
		t.Fatalf("InterpolateTimestamp literal = %q", got)
	}
}
