// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type lockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

func recordingScheduler(t *testing.T, configPath string, now *time.Time, launched *[]Invocation, logs *lockedBuffer) *Scheduler {
	t.Helper()
	logger := log.New(logs, "", 0)
	scheduler, err := NewScheduler(Options{
		ConfigPath: configPath,
		Logger:     logger,
		Now:        func() time.Time { return *now },
		Launch: func(_ context.Context, invocation Invocation) error {
			*launched = append(*launched, invocation)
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
		"jobs": {
			"logPath": "/tmp/jobs.jsonl",
			"jobs": [
				{"name": "job-a", "schedule": "*/5 * * * *", "executable": "/tmp/job-a", "arguments": [], "logPath": "/tmp/a.log"},
				{"name": "job-b", "schedule": "7 9 * * *", "executable": "/tmp/job-b", "arguments": ["--flag"], "logPath": "/tmp/b.log"}
			]
		}
	}`)
	now := time.Date(2027, 1, 1, 10, 5, 10, 0, time.UTC)
	var launched []Invocation
	var logs lockedBuffer
	scheduler := recordingScheduler(t, configPath, &now, &launched, &logs)
	ctx := context.Background()

	scheduler.Tick(ctx)
	if len(launched) != 1 || launched[0].Executable != "/tmp/job-a" {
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
	if len(launched) != 2 || launched[1].Executable != "/tmp/job-b" {
		t.Fatalf("second day launched %+v, want job-b", launched)
	}
	if got := launched[1].Arguments; len(got) != 1 || got[0] != "--flag" {
		t.Fatalf("job-b arguments = %+v", got)
	}
}

func TestSchedulerAcceptsZeroJobs(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.json")
	writeJobsConfig(t, configPath, `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[]}}`)
	now := time.Date(2027, 1, 1, 10, 5, 0, 0, time.UTC)
	var launched []Invocation
	var logs lockedBuffer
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
	var launched []Invocation
	var logs lockedBuffer
	scheduler := recordingScheduler(t, configPath, &now, &launched, &logs)
	ctx := context.Background()

	// A missing config means zero jobs, and the daemon keeps watching.
	scheduler.Tick(ctx)
	if len(launched) != 0 || !strings.Contains(logs.String(), "not found") {
		t.Fatalf("missing config: launched=%+v logs=%s", launched, logs.String())
	}

	// Creating the file loads its jobs without a restart.
	writeJobsConfig(t, configPath, `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[{"name":"job-a","schedule":"* * * * *","executable":"/tmp/job-a","arguments":[],"logPath":"/tmp/a.log"}]}}`)
	scheduler.Tick(ctx)
	if len(launched) != 1 || launched[0].Executable != "/tmp/job-a" {
		t.Fatalf("after create launched=%+v, want job-a", launched)
	}
	scheduler.Tick(ctx)
	if len(launched) != 1 {
		t.Fatalf("same minute re-fired job-a: %+v", launched)
	}

	// Editing the file replaces the job set immediately.
	writeJobsConfig(t, configPath, `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[{"name":"job-b","schedule":"* * * * *","executable":"/tmp/job-b","arguments":[],"logPath":"/tmp/b.log"}]}}`)
	now = time.Date(2027, 1, 1, 12, 0, 30, 0, time.UTC)
	scheduler.Tick(ctx)
	if len(launched) != 2 || launched[1].Executable != "/tmp/job-b" {
		t.Fatalf("after edit launched=%+v, want job-b", launched)
	}
	now = time.Date(2027, 1, 1, 12, 1, 0, 0, time.UTC)
	scheduler.Tick(ctx)
	if len(launched) != 3 || launched[2].Executable != "/tmp/job-b" {
		t.Fatalf("next minute launched=%+v, want only the edited job-b", launched)
	}

	// A malformed edit is refused and the last valid job set remains active.
	writeJobsConfig(t, configPath, `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[{"name":"job-b","schedule":"bad","executable":"/tmp/job-b","logPath":"/tmp/b.log"}]}}`)
	now = time.Date(2027, 1, 1, 12, 2, 0, 0, time.UTC)
	scheduler.Tick(ctx)
	if len(launched) != 4 || launched[3].Executable != "/tmp/job-b" {
		t.Fatalf("malformed edit dropped the last valid job: %+v", launched)
	}
	if !strings.Contains(logs.String(), "refused") {
		t.Fatalf("malformed edit was not refused in logs: %s", logs.String())
	}

	// An empty job list stops every job.
	writeJobsConfig(t, configPath, `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[]}}`)
	now = time.Date(2027, 1, 1, 12, 3, 0, 0, time.UTC)
	scheduler.Tick(ctx)
	if len(launched) != 4 {
		t.Fatalf("empty job list still launched: %+v", launched)
	}

	// Recreating a job then removing the file clears it again.
	writeJobsConfig(t, configPath, `{"version":1,"jobs":{"logPath":"/tmp/jobs.jsonl","jobs":[{"name":"job-c","schedule":"* * * * *","executable":"/tmp/job-c","arguments":[],"logPath":"/tmp/c.log"}]}}`)
	now = time.Date(2027, 1, 1, 12, 4, 0, 0, time.UTC)
	scheduler.Tick(ctx)
	if len(launched) != 5 || launched[4].Executable != "/tmp/job-c" {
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

func TestSchedulerInterpolatesTimestampAtInvocation(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.json")
	writeJobsConfig(t, configPath, `{
		"version": 1,
		"jobs": {
			"logPath": "/tmp/jobs.jsonl",
			"jobs": [
				{
					"name": "timestamp job",
					"schedule": "* * * * *",
					"executable": "/tmp/job",
					"arguments": ["--at", "${utcTimestamp}", "literal"],
					"logPath": "/tmp/${utcTimestamp}.log"
				}
			]
		}
	}`)
	zone := time.FixedZone("plus0530", 5*3600+30*60)
	now := time.Date(2026, 12, 30, 2, 5, 1, 123456000, zone)
	var launched []Invocation
	var logs lockedBuffer
	scheduler := recordingScheduler(t, configPath, &now, &launched, &logs)
	ctx := context.Background()

	scheduler.Tick(ctx)
	if len(launched) != 1 {
		t.Fatalf("first tick launched %d jobs", len(launched))
	}
	firstTimestamp := "2026-12-29T20:35:01.123456Z"
	if launched[0].LogPath != "/tmp/"+firstTimestamp+".log" {
		t.Fatalf("first logPath = %q", launched[0].LogPath)
	}
	if len(launched[0].Arguments) != 3 || launched[0].Arguments[0] != "--at" || launched[0].Arguments[1] != firstTimestamp || launched[0].Arguments[2] != "literal" {
		t.Fatalf("first arguments = %+v", launched[0].Arguments)
	}
	if got := FormatUTCTimestamp(launched[0].InvokedAt); got != firstTimestamp {
		t.Fatalf("invokedAt = %q, want %q", got, firstTimestamp)
	}

	now = time.Date(2026, 12, 30, 2, 6, 7, 654321000, zone)
	scheduler.Tick(ctx)
	if len(launched) != 2 {
		t.Fatalf("second tick launched %d jobs total", len(launched))
	}
	secondTimestamp := "2026-12-29T20:36:07.654321Z"
	if launched[1].LogPath != "/tmp/"+secondTimestamp+".log" {
		t.Fatalf("second logPath = %q, want invocation-time expansion", launched[1].LogPath)
	}
	if len(launched[1].Arguments) != 3 || launched[1].Arguments[1] != secondTimestamp {
		t.Fatalf("second arguments = %+v, want invocation-time expansion", launched[1].Arguments)
	}
}

func TestSchedulerWritesStdoutAndStderrAndJSONLEvents(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "job.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho stdout-line\necho stderr-line >&2\necho \"arg:$1:$2\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	logTemplate := filepath.Join(dir, "logs", "job-${utcTimestamp}.log")
	eventLogPath := filepath.Join(dir, "events", "jobs.jsonl")
	configPath := filepath.Join(dir, "config.json")
	body := fmt.Sprintf(`{"version":1,"jobs":{"logPath":%q,"jobs":[{"name":"timestamp job","schedule":"* * * * *","executable":%q,"arguments":["--at","${utcTimestamp}"],"logPath":%q}]}}`,
		eventLogPath, script, logTemplate)
	writeJobsConfig(t, configPath, body)
	now := time.Date(2027, 1, 1, 10, 5, 0, 123456000, time.UTC)
	var logs lockedBuffer
	scheduler, err := NewScheduler(Options{
		ConfigPath: configPath,
		Logger:     log.New(&logs, "", 0),
		Now:        func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	scheduler.Tick(context.Background())

	timestamp := "2027-01-01T10:05:00.123456Z"
	jobLogPath := strings.ReplaceAll(logTemplate, "${utcTimestamp}", timestamp)
	waitForCondition(t, 5*time.Second, "job stdout and stderr in "+jobLogPath, func() bool {
		raw, err := os.ReadFile(jobLogPath)
		if err != nil {
			return false
		}
		body := string(raw)
		return strings.Contains(body, "stdout-line") &&
			strings.Contains(body, "stderr-line") &&
			strings.Contains(body, "arg:--at:"+timestamp)
	})
	events := waitForJobEvents(t, eventLogPath, 2)
	started, completed := events[0], events[1]
	if started.Event != "started" {
		t.Fatalf("first event = %+v, want started", started)
	}
	if started.Time != timestamp || started.Schedule != "* * * * *" || started.Executable != script || started.LogPath != jobLogPath {
		t.Fatalf("started event = %+v", started)
	}
	if len(started.Arguments) != 2 || started.Arguments[0] != "--at" || started.Arguments[1] != timestamp {
		t.Fatalf("started arguments = %+v", started.Arguments)
	}
	if started.PID <= 0 || started.ExitCode != nil {
		t.Fatalf("started event pid/exitCode = %+v", started)
	}
	if started.JobID == "" || started.ExecutionID == "" || started.StdoutPath != jobLogPath+".stdout" || started.StderrPath != jobLogPath+".stderr" {
		t.Fatalf("started event stream identity = %+v", started)
	}
	stdout, err := os.ReadFile(started.StdoutPath)
	if err != nil {
		t.Fatalf("read stdout sidecar: %v", err)
	}
	if !strings.Contains(string(stdout), "stdout-line") || strings.Contains(string(stdout), "stderr-line") {
		t.Fatalf("stdout sidecar = %q, want only stdout", stdout)
	}
	stderr, err := os.ReadFile(started.StderrPath)
	if err != nil {
		t.Fatalf("read stderr sidecar: %v", err)
	}
	if !strings.Contains(string(stderr), "stderr-line") || strings.Contains(string(stderr), "stdout-line") {
		t.Fatalf("stderr sidecar = %q, want only stderr", stderr)
	}
	if completed.Event != "completed" {
		t.Fatalf("second event = %+v, want completed", completed)
	}
	if completed.Executable != script || completed.LogPath != jobLogPath || completed.PID != started.PID {
		t.Fatalf("completed event = %+v", completed)
	}
	if completed.JobID != started.JobID || completed.ExecutionID != started.ExecutionID || completed.StdoutPath != started.StdoutPath || completed.StderrPath != started.StderrPath {
		t.Fatalf("completed event identity = %+v, want %+v", completed, started)
	}
	if completed.ExitCode == nil || *completed.ExitCode != 0 {
		t.Fatalf("completed exitCode = %v, want 0", completed.ExitCode)
	}
}

func TestSchedulerRefusesNonExecutableTarget(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "job.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho should-not-run\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	eventLogPath := filepath.Join(dir, "events", "jobs.jsonl")
	jobLogPath := filepath.Join(dir, "logs", "job.log")
	configPath := filepath.Join(dir, "config.json")
	body := fmt.Sprintf(`{"version":1,"jobs":{"logPath":%q,"jobs":[{"name":"job","schedule":"* * * * *","executable":%q,"arguments":[],"logPath":%q}]}}`,
		eventLogPath, script, jobLogPath)
	writeJobsConfig(t, configPath, body)
	now := time.Date(2027, 1, 1, 10, 5, 0, 0, time.UTC)
	var logs lockedBuffer
	scheduler, err := NewScheduler(Options{
		ConfigPath: configPath,
		Logger:     log.New(&logs, "", 0),
		Now:        func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	scheduler.Tick(context.Background())
	if !strings.Contains(logs.String(), "not executable") {
		t.Fatalf("non-executable refusal not logged: %s", logs.String())
	}
	if _, err := os.Stat(jobLogPath); !os.IsNotExist(err) {
		t.Fatalf("non-executable job created log %s (err=%v)", jobLogPath, err)
	}
	if _, err := os.Stat(eventLogPath); !os.IsNotExist(err) {
		t.Fatalf("non-executable job wrote events to %s (err=%v)", eventLogPath, err)
	}
}

func TestSchedulerCompletionRecordsNonZeroExitCode(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "fail.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 3\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	eventLogPath := filepath.Join(dir, "events", "jobs.jsonl")
	jobLogPath := filepath.Join(dir, "logs", "job.log")
	configPath := filepath.Join(dir, "config.json")
	body := fmt.Sprintf(`{"version":1,"jobs":{"logPath":%q,"jobs":[{"name":"job","schedule":"* * * * *","executable":%q,"arguments":[],"logPath":%q}]}}`,
		eventLogPath, script, jobLogPath)
	writeJobsConfig(t, configPath, body)
	now := time.Date(2027, 1, 1, 10, 5, 0, 0, time.UTC)
	var logs lockedBuffer
	scheduler, err := NewScheduler(Options{
		ConfigPath: configPath,
		Logger:     log.New(&logs, "", 0),
		Now:        func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	scheduler.Tick(context.Background())
	events := waitForJobEvents(t, eventLogPath, 2)
	if len(events) != 2 || events[1].Event != "completed" {
		t.Fatalf("events = %+v", events)
	}
	if events[1].ExitCode == nil || *events[1].ExitCode != 3 {
		t.Fatalf("completed exitCode = %v, want 3", events[1].ExitCode)
	}
	waitForCondition(t, 5*time.Second, "daemon exit error log", func() bool {
		return strings.Contains(logs.String(), "exited with error")
	})
}

func TestNewSchedulerRefusesRelativeConfigPath(t *testing.T) {
	if _, err := NewScheduler(Options{ConfigPath: "relative/config.json"}); err == nil {
		t.Fatal("relative jobs config path was accepted")
	}
}

func waitForCondition(t *testing.T, timeout time.Duration, description string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if check() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", description)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func waitForJobEvents(t *testing.T, path string, want int) []Event {
	t.Helper()
	var events []Event
	waitForCondition(t, 5*time.Second, fmt.Sprintf("%d JSONL events in %s", want, path), func() bool {
		raw, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) < want {
			return false
		}
		parsed := make([]Event, 0, len(lines))
		for _, line := range lines {
			if strings.TrimSpace(line) == "" {
				continue
			}
			var event Event
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				return false
			}
			parsed = append(parsed, event)
		}
		if len(parsed) < want {
			return false
		}
		events = parsed[:want]
		return true
	})
	return events
}
