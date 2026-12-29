// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package jobs

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type launchedJob struct {
	job  Job
	when time.Time
}

func recordingScheduler(t *testing.T, configPath string, now *time.Time, launched *[]launchedJob, logs *bytes.Buffer) *Scheduler {
	t.Helper()
	logger := log.New(logs, "", 0)
	scheduler, err := NewScheduler(Options{
		ConfigPath: configPath,
		Logger:     logger,
		Now:        func() time.Time { return *now },
		Launch: func(_ context.Context, job Job) error {
			*launched = append(*launched, launchedJob{job: job, when: *now})
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return scheduler
}

func TestSchedulerFiresMatchingJobsAtMostOncePerMinute(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.json")
	writeJobsConfig(t, configPath, `{
		"version": 1,
		"jobs": [
			{"schedule": "*/5 * * * *", "path": "/tmp/job-a", "logPath": "/tmp/a.log"},
			{"schedule": "7 9 * * *", "path": "/tmp/job-b", "logPath": "/tmp/b.log"}
		]
	}`)
	now := time.Date(2027, 1, 1, 10, 5, 10, 0, time.UTC)
	var launched []launchedJob
	var logs bytes.Buffer
	scheduler := recordingScheduler(t, configPath, &now, &launched, &logs)
	ctx := context.Background()

	scheduler.Tick(ctx)
	if len(launched) != 1 || launched[0].job.Path != "/tmp/job-a" {
		t.Fatalf("first tick launched %+v, want job-a", launched)
	}
	now = time.Date(2027, 1, 1, 10, 5, 45, 0, time.UTC)
	scheduler.Tick(ctx)
	if len(launched) != 1 {
		t.Fatalf("second tick in the same minute launched again: %+v", launched)
	}
	now = time.Date(2027, 1, 1, 10, 6, 0, 0, time.UTC)
	scheduler.Tick(ctx)
	if len(launched) != 1 {
		t.Fatalf("non-matching minute launched: %+v", launched)
	}
	now = time.Date(2027, 1, 2, 9, 7, 0, 0, time.UTC)
	scheduler.Tick(ctx)
	if len(launched) != 2 || launched[1].job.Path != "/tmp/job-b" {
		t.Fatalf("second day launched %+v, want job-b", launched)
	}
}

func TestSchedulerAcceptsZeroJobs(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.json")
	writeJobsConfig(t, configPath, `{"version":1,"jobs":[]}`)
	now := time.Date(2027, 1, 1, 10, 5, 0, 0, time.UTC)
	var launched []launchedJob
	var logs bytes.Buffer
	scheduler := recordingScheduler(t, configPath, &now, &launched, &logs)
	scheduler.Tick(context.Background())
	if len(launched) != 0 {
		t.Fatalf("zero-job config launched %+v", launched)
	}
	if !strings.Contains(logs.String(), "0 scheduled job(s)") {
		t.Fatalf("zero-job load was not logged: %s", logs.String())
	}
}

func TestSchedulerWatchesConfigChanges(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "jobs", "config.json")
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	var launched []launchedJob
	var logs bytes.Buffer
	scheduler := recordingScheduler(t, configPath, &now, &launched, &logs)
	ctx := context.Background()

	// A missing config means zero jobs, and the daemon keeps watching.
	scheduler.Tick(ctx)
	if len(launched) != 0 || !strings.Contains(logs.String(), "not found") {
		t.Fatalf("missing config: launched=%+v logs=%s", launched, logs.String())
	}

	// Creating the file loads its jobs without a restart.
	writeJobsConfig(t, configPath, `{"version":1,"jobs":[{"schedule":"* * * * *","path":"/tmp/job-a","logPath":"/tmp/a.log"}]}`)
	scheduler.Tick(ctx)
	if len(launched) != 1 || launched[0].job.Path != "/tmp/job-a" {
		t.Fatalf("after create launched=%+v, want job-a", launched)
	}
	scheduler.Tick(ctx)
	if len(launched) != 1 {
		t.Fatalf("same minute re-fired job-a: %+v", launched)
	}

	// Editing the file replaces the job set immediately.
	writeJobsConfig(t, configPath, `{"version":1,"jobs":[{"schedule":"* * * * *","path":"/tmp/job-b","logPath":"/tmp/b.log"}]}`)
	now = time.Date(2027, 1, 1, 12, 0, 30, 0, time.UTC)
	scheduler.Tick(ctx)
	if len(launched) != 2 || launched[1].job.Path != "/tmp/job-b" {
		t.Fatalf("after edit launched=%+v, want job-b", launched)
	}
	now = time.Date(2027, 1, 1, 12, 1, 0, 0, time.UTC)
	scheduler.Tick(ctx)
	if len(launched) != 3 || launched[2].job.Path != "/tmp/job-b" {
		t.Fatalf("next minute launched=%+v, want only the edited job-b", launched)
	}

	// A malformed edit is refused and the last valid job set remains active.
	writeJobsConfig(t, configPath, `{"version":1,"jobs":[{"schedule":"bad"}]}`)
	now = time.Date(2027, 1, 1, 12, 2, 0, 0, time.UTC)
	scheduler.Tick(ctx)
	if len(launched) != 4 || launched[3].job.Path != "/tmp/job-b" {
		t.Fatalf("malformed edit dropped the last valid job: %+v", launched)
	}
	if !strings.Contains(logs.String(), "refused") {
		t.Fatalf("malformed edit was not refused in logs: %s", logs.String())
	}

	// An empty job list stops every job.
	writeJobsConfig(t, configPath, `{"version":1,"jobs":[]}`)
	now = time.Date(2027, 1, 1, 12, 3, 0, 0, time.UTC)
	scheduler.Tick(ctx)
	if len(launched) != 4 {
		t.Fatalf("empty job list still launched: %+v", launched)
	}

	// Recreating a job then removing the file clears it again.
	writeJobsConfig(t, configPath, `{"version":1,"jobs":[{"schedule":"* * * * *","path":"/tmp/job-c","logPath":"/tmp/c.log"}]}`)
	now = time.Date(2027, 1, 1, 12, 4, 0, 0, time.UTC)
	scheduler.Tick(ctx)
	if len(launched) != 5 || launched[4].job.Path != "/tmp/job-c" {
		t.Fatalf("recreated job was not launched: %+v", launched)
	}
	if err := os.Remove(configPath); err != nil {
		t.Fatal(err)
	}
	now = time.Date(2027, 1, 1, 12, 5, 0, 0, time.UTC)
	scheduler.Tick(ctx)
	if len(launched) != 5 {
		t.Fatalf("removed config still launched: %+v", launched)
	}
}

func TestSchedulerWritesStdoutAndStderrToConfiguredLog(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "job.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho stdout-line\necho stderr-line >&2\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "logs", "job.log")
	configPath := filepath.Join(dir, "config.json")
	writeJobsConfig(t, configPath, `{"version":1,"jobs":[{"schedule":"* * * * *","path":"`+script+`","logPath":"`+logPath+`"}]}`)
	now := time.Date(2027, 1, 1, 10, 5, 0, 0, time.UTC)
	var logs bytes.Buffer
	scheduler, err := NewScheduler(Options{
		ConfigPath: configPath,
		Logger:     log.New(&logs, "", 0),
		Now:        func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	scheduler.Tick(context.Background())

	deadline := time.Now().Add(5 * time.Second)
	var body string
	for {
		raw, err := os.ReadFile(logPath)
		if err == nil {
			body = string(raw)
			if strings.Contains(body, "stdout-line") && strings.Contains(body, "stderr-line") {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("log %s = %q, want both stdout and stderr; daemon logs: %s", logPath, body, logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestNewSchedulerRefusesRelativeConfigPath(t *testing.T) {
	if _, err := NewScheduler(Options{ConfigPath: "relative/config.json"}); err == nil {
		t.Fatal("relative jobs config path was accepted")
	}
}
