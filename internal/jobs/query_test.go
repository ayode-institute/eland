// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScheduleNext(t *testing.T) {
	utc := time.UTC
	for _, tc := range []struct {
		expression string
		after      time.Time
		want       time.Time
	}{
		{"*/5 * * * *", time.Date(2027, 1, 1, 10, 7, 30, 0, utc), time.Date(2027, 1, 1, 10, 10, 0, 0, utc)},
		{"*/5 * * * *", time.Date(2027, 1, 1, 10, 5, 0, 0, utc), time.Date(2027, 1, 1, 10, 10, 0, 0, utc)},
		{"0 3 * * SUN", time.Date(2027, 1, 1, 12, 0, 0, 0, utc), time.Date(2027, 1, 3, 3, 0, 0, 0, utc)},
	} {
		schedule, err := ParseSchedule(tc.expression)
		if err != nil {
			t.Fatal(err)
		}
		if got := schedule.Next(tc.after); !got.Equal(tc.want) {
			t.Errorf("%q Next(%s) = %s, want %s", tc.expression, tc.after, got, tc.want)
		}
	}
}

func writeJobEvent(t *testing.T, path string, event Event) {
	t.Helper()
	raw, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(append(raw, '\n')); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func intPtr(value int) *int { return &value }

func TestScheduledJobsQueryPagesNewestFirst(t *testing.T) {
	dir := t.TempDir()
	eventLogPath := filepath.Join(dir, "jobs.jsonl")
	configPath := filepath.Join(dir, "config.json")
	jobA := Job{Name: "job a", Schedule: "*/5 * * * *", Executable: "/tmp/job-a", Arguments: []string{"--a"}, LogPath: filepath.Join(dir, "a-${utcTimestamp}.log")}
	jobB := Job{Name: "job b", Schedule: "0 3 * * *", Executable: "/tmp/job-b", Arguments: []string{}, LogPath: filepath.Join(dir, "b.log")}
	writeJobsConfig(t, configPath, fmt.Sprintf(`{"version":1,"jobs":{"logPath":%q,"jobs":[%s,%s]}}`,
		eventLogPath, mustJobJSON(t, jobA), mustJobJSON(t, jobB)))
	now := time.Date(2027, 1, 1, 10, 7, 30, 0, time.UTC)
	scheduler, err := NewScheduler(Options{
		ConfigPath: configPath,
		Logger:     log.New(ioDiscard{}, "", 0),
		Now:        func() time.Time { return now },
		Launch:     func(_ context.Context, _ Invocation) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	idA, idB := JobID(jobA), JobID(jobB)
	// Oldest completed execution for job A.
	writeJobEvent(t, eventLogPath, Event{Event: "started", Time: "2027-01-01T09:55:00.000000Z", JobID: idA, ExecutionID: "e3",
		Schedule: jobA.Schedule, Executable: jobA.Executable, Arguments: []string{"--a"}, LogPath: filepath.Join(dir, "a-2027-01-01T09:55:00.000000Z.log"), PID: 99})
	writeJobEvent(t, eventLogPath, Event{Event: "completed", Time: "2027-01-01T09:55:05.000000Z", JobID: idA, ExecutionID: "e3",
		Schedule: jobA.Schedule, Executable: jobA.Executable, Arguments: []string{"--a"}, LogPath: filepath.Join(dir, "a-2027-01-01T09:55:00.000000Z.log"), PID: 99, ExitCode: intPtr(2)})
	// Completed execution for job B.
	writeJobEvent(t, eventLogPath, Event{Event: "started", Time: "2027-01-01T03:00:00.000000Z", JobID: idB, ExecutionID: "e4",
		Schedule: jobB.Schedule, Executable: jobB.Executable, Arguments: []string{}, LogPath: jobB.LogPath, PID: 50})
	writeJobEvent(t, eventLogPath, Event{Event: "completed", Time: "2027-01-01T03:00:01.000000Z", JobID: idB, ExecutionID: "e4",
		Schedule: jobB.Schedule, Executable: jobB.Executable, Arguments: []string{}, LogPath: jobB.LogPath, PID: 50, ExitCode: intPtr(0)})
	// Completed execution for job A.
	writeJobEvent(t, eventLogPath, Event{Event: "started", Time: "2027-01-01T10:00:00.000000Z", JobID: idA, ExecutionID: "e1",
		Schedule: jobA.Schedule, Executable: jobA.Executable, Arguments: []string{"--a"}, LogPath: filepath.Join(dir, "a-2027-01-01T10:00:00.000000Z.log"), PID: 100})
	writeJobEvent(t, eventLogPath, Event{Event: "completed", Time: "2027-01-01T10:00:05.000000Z", JobID: idA, ExecutionID: "e1",
		Schedule: jobA.Schedule, Executable: jobA.Executable, Arguments: []string{"--a"}, LogPath: filepath.Join(dir, "a-2027-01-01T10:00:00.000000Z.log"), PID: 100, ExitCode: intPtr(0)})
	// Newest execution for job A is still running.
	writeJobEvent(t, eventLogPath, Event{Event: "started", Time: "2027-01-01T10:05:00.000000Z", JobID: idA, ExecutionID: "e2",
		Schedule: jobA.Schedule, Executable: jobA.Executable, Arguments: []string{"--a"}, LogPath: filepath.Join(dir, "a-2027-01-01T10:05:00.000000Z.log"), PID: 101})

	view, err := scheduler.ScheduledJobs(QueryOptions{Limit: 2, Offset: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !view.Enabled || len(view.Jobs) != 2 || view.Total != 4 || !view.HasMore {
		t.Fatalf("view summary = enabled:%t jobs:%d total:%d hasMore:%t", view.Enabled, len(view.Jobs), view.Total, view.HasMore)
	}
	if len(view.Executions) != 2 || view.Executions[0].ID != "e1" || view.Executions[1].ID != "e3" {
		t.Fatalf("paged executions = %+v, want e1 then e3", view.Executions)
	}
	jobView := view.Jobs[0]
	if jobView.ID != idA || jobView.Name != "job a" || jobView.NextScheduledRun != "2027-01-01T10:10:00.000000Z" {
		t.Fatalf("job A name/next run = %q/%q id=%q", jobView.Name, jobView.NextScheduledRun, jobView.ID)
	}
	if jobView.MostRecentRun == nil || jobView.MostRecentRun.ID != "e2" || !jobView.MostRecentRun.Running {
		t.Fatalf("job A most recent run = %+v", jobView.MostRecentRun)
	}
	if jobView.MostRecentExitCode == nil || *jobView.MostRecentExitCode != 0 {
		t.Fatalf("job A most recent exit code = %v, want 0", jobView.MostRecentExitCode)
	}

	filtered, err := scheduler.ScheduledJobs(QueryOptions{Job: "1", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered.Jobs) != 1 || filtered.Jobs[0].ID != idA || filtered.Total != 3 || filtered.Executions[0].ID != "e2" {
		t.Fatalf("job index filter = %+v", filtered)
	}
	byExecutable, err := scheduler.ScheduledJobs(QueryOptions{Job: "/tmp/job-b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(byExecutable.Jobs) != 1 || byExecutable.Jobs[0].ID != idB || byExecutable.Total != 1 {
		t.Fatalf("executable filter = %+v", byExecutable)
	}
	if _, err := scheduler.ScheduledJobs(QueryOptions{Job: "missing"}); err == nil {
		t.Fatal("missing job selector was accepted")
	}
}

func TestScheduledJobExecutionLogsReturnStreamsAndLegacyCombined(t *testing.T) {
	dir := t.TempDir()
	eventLogPath := filepath.Join(dir, "jobs.jsonl")
	configPath := filepath.Join(dir, "config.json")
	job := Job{Name: "job", Schedule: "* * * * *", Executable: "/tmp/job", Arguments: []string{}, LogPath: filepath.Join(dir, "job.log")}
	writeJobsConfig(t, configPath, fmt.Sprintf(`{"version":1,"jobs":{"logPath":%q,"jobs":[%s]}}`, eventLogPath, mustJobJSON(t, job)))
	now := time.Date(2027, 1, 1, 10, 7, 30, 0, time.UTC)
	scheduler, err := NewScheduler(Options{ConfigPath: configPath, Logger: log.New(ioDiscard{}, "", 0), Now: func() time.Time { return now }, Launch: func(_ context.Context, _ Invocation) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	id := JobID(job)
	stdoutPath := filepath.Join(dir, "job-1.stdout")
	stderrPath := filepath.Join(dir, "job-1.stderr")
	logPath := filepath.Join(dir, "job-1.log")
	if err := os.WriteFile(stdoutPath, []byte("out line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stderrPath, []byte("err line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, []byte("combined\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeJobEvent(t, eventLogPath, Event{Event: "started", Time: "2027-01-01T10:05:00.000000Z", JobID: id, ExecutionID: "exec-new",
		Schedule: job.Schedule, Executable: job.Executable, Arguments: []string{}, LogPath: logPath,
		StdoutPath: stdoutPath, StderrPath: stderrPath, PID: 10})
	writeJobEvent(t, eventLogPath, Event{Event: "completed", Time: "2027-01-01T10:05:01.000000Z", JobID: id, ExecutionID: "exec-new",
		Schedule: job.Schedule, Executable: job.Executable, Arguments: []string{}, LogPath: logPath,
		StdoutPath: stdoutPath, StderrPath: stderrPath, PID: 10, ExitCode: intPtr(0)})

	logs, err := scheduler.ExecutionLogs(id, "exec-new")
	if err != nil {
		t.Fatal(err)
	}
	if logs.Stdout != "out line\n" || logs.Stderr != "err line\n" || logs.Combined != "" || logs.ExitCode == nil || *logs.ExitCode != 0 {
		t.Fatalf("new logs = %+v", logs)
	}

	legacyLog := filepath.Join(dir, "legacy.log")
	if err := os.WriteFile(legacyLog, []byte("legacy combined\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeJobEvent(t, eventLogPath, Event{Event: "started", Time: "2027-01-01T10:06:00.000000Z", JobID: id, ExecutionID: "exec-old",
		Schedule: job.Schedule, Executable: job.Executable, Arguments: []string{}, LogPath: legacyLog, PID: 11})
	legacy, err := scheduler.ExecutionLogs("1", "exec-old")
	if err != nil {
		t.Fatal(err)
	}
	if legacy.Stdout != "" || legacy.Stderr != "" || legacy.Combined != "legacy combined\n" {
		t.Fatalf("legacy logs = %+v", legacy)
	}
	if _, err := scheduler.ExecutionLogs(id, "missing"); err == nil {
		t.Fatal("missing execution was accepted")
	}
	if _, err := scheduler.ExecutionLogs("missing", "exec-new"); err == nil {
		t.Fatal("missing job was accepted")
	}
}

func TestScheduledJobsQueryReadsOldEventsWithoutIds(t *testing.T) {
	dir := t.TempDir()
	eventLogPath := filepath.Join(dir, "jobs.jsonl")
	configPath := filepath.Join(dir, "config.json")
	job := Job{Name: "old job", Schedule: "* * * * *", Executable: "/tmp/old-job", Arguments: []string{"--at", "${utcTimestamp}"}, LogPath: filepath.Join(dir, "old-${utcTimestamp}.log")}
	writeJobsConfig(t, configPath, fmt.Sprintf(`{"version":1,"jobs":{"logPath":%q,"jobs":[%s]}}`, eventLogPath, mustJobJSON(t, job)))
	now := time.Date(2027, 1, 1, 10, 7, 30, 0, time.UTC)
	scheduler, err := NewScheduler(Options{ConfigPath: configPath, Logger: log.New(ioDiscard{}, "", 0), Now: func() time.Time { return now }, Launch: func(_ context.Context, _ Invocation) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	at := "2027-01-01T10:05:00.000000Z"
	logPath := filepath.Join(dir, "old-"+at+".log")
	writeJobEvent(t, eventLogPath, Event{Event: "started", Time: at, Schedule: job.Schedule, Executable: job.Executable,
		Arguments: []string{"--at", at}, LogPath: logPath, PID: 77})
	writeJobEvent(t, eventLogPath, Event{Event: "completed", Time: "2027-01-01T10:05:02.000000Z", Schedule: job.Schedule, Executable: job.Executable,
		Arguments: []string{"--at", at}, LogPath: logPath, PID: 77, ExitCode: intPtr(0)})
	view, err := scheduler.ScheduledJobs(QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Jobs) != 1 || len(view.Executions) != 1 {
		t.Fatalf("old events view = %+v", view)
	}
	execution := view.Executions[0]
	if execution.JobID != JobID(job) || execution.ExitCode == nil || *execution.ExitCode != 0 || execution.ID != at+"-77" {
		t.Fatalf("old execution = %+v", execution)
	}
}

func mustJobJSON(t *testing.T, job Job) string {
	t.Helper()
	raw, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

type ioDiscard struct{}

func (ioDiscard) Write(p []byte) (int, error) { return len(p), nil }
