// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"testing"
	"time"

	jobspkg "github.com/ayode-institute/eland/internal/jobs"
)

func scheduledJobTestScheduler(t *testing.T, dir, jobJSON, eventLogPath string) *jobspkg.Scheduler {
	t.Helper()
	configPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(configPath, []byte(fmt.Sprintf(`{"version":1,"jobs":{"logPath":%q,"jobs":[%s]}}`, eventLogPath, jobJSON)), 0o600); err != nil {
		t.Fatal(err)
	}
	scheduler, err := jobspkg.NewScheduler(jobspkg.Options{
		ConfigPath: configPath,
		Logger:     log.New(testDiscard{}, "", 0),
		Now:        func() time.Time { return time.Date(2027, 1, 1, 10, 7, 0, 0, time.UTC) },
		Launch:     func(_ context.Context, _ jobspkg.Invocation) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return scheduler
}

type testDiscard struct{}

func (testDiscard) Write(p []byte) (int, error) { return len(p), nil }

func TestMCPGetScheduledJobsAndLogs(t *testing.T) {
	dir := t.TempDir()
	eventLogPath := filepath.Join(dir, "jobs.jsonl")
	job := jobspkg.Job{Name: "mcp job", Schedule: "* * * * *", Executable: "/tmp/job", Arguments: []string{}, LogPath: filepath.Join(dir, "job-${utcTimestamp}.log")}
	rawJob, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	scheduler := scheduledJobTestScheduler(t, dir, string(rawJob), eventLogPath)
	jobID := jobspkg.JobID(job)
	startedAt := "2027-01-01T10:05:00.000000Z"
	logPath := filepath.Join(dir, "job-"+startedAt+".log")
	stdoutPath := logPath + ".stdout"
	stderrPath := logPath + ".stderr"
	if err := os.WriteFile(stdoutPath, []byte("out\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stderrPath, []byte("err\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lines := []jobspkg.Event{
		{Event: "started", Time: startedAt, JobID: jobID, ExecutionID: "exec-1", Schedule: job.Schedule,
			Executable: job.Executable, Arguments: []string{}, LogPath: logPath, StdoutPath: stdoutPath, StderrPath: stderrPath, PID: 12},
		{Event: "completed", Time: "2027-01-01T10:05:01.000000Z", JobID: jobID, ExecutionID: "exec-1", Schedule: job.Schedule,
			Executable: job.Executable, Arguments: []string{}, LogPath: logPath, StdoutPath: stdoutPath, StderrPath: stderrPath, PID: 12, ExitCode: intPointerValue(0)},
	}
	for _, event := range lines {
		encoded, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		file, err := os.OpenFile(eventLogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(append(encoded, '\n')); err != nil {
			_ = file.Close()
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	server := &mcpHandler{jobs: scheduler}
	result, handled, err := server.callJobTool("get_scheduled_jobs", json.RawMessage(`{"limit":5}`))
	if err != nil || !handled || result.IsError {
		t.Fatalf("get_scheduled_jobs handled=%t err=%v result=%+v", handled, err, result)
	}
	view, ok := result.StructuredContent.(jobspkg.ScheduledJobsView)
	if !ok {
		t.Fatalf("structured content = %T", result.StructuredContent)
	}
	if len(view.Jobs) != 1 || view.Jobs[0].ID != jobID || view.Jobs[0].Name != "mcp job" || view.Total != 1 || len(view.Executions) != 1 {
		t.Fatalf("scheduled jobs view = %+v", view)
	}
	if view.Jobs[0].NextScheduledRun != "2027-01-01T10:08:00.000000Z" {
		t.Fatalf("next scheduled run = %q", view.Jobs[0].NextScheduledRun)
	}
	logResult, handled, err := server.callJobTool("get_scheduled_job_logs", json.RawMessage(fmt.Sprintf(`{"job":%q,"execution":"exec-1"}`, jobID)))
	if err != nil || !handled || logResult.IsError {
		t.Fatalf("get_scheduled_job_logs handled=%t err=%v result=%+v", handled, err, logResult)
	}
	logs, ok := logResult.StructuredContent.(jobspkg.ExecutionLogs)
	if !ok {
		t.Fatalf("log structured content = %T", logResult.StructuredContent)
	}
	if logs.Stdout != "out\n" || logs.Stderr != "err\n" || logs.ExecutionID != "exec-1" {
		t.Fatalf("execution logs = %+v", logs)
	}
}

func TestMCPGetScheduledJobsWithoutSchedulerIsDisabled(t *testing.T) {
	server := &mcpHandler{}
	result, handled, err := server.callJobTool("get_scheduled_jobs", json.RawMessage(`{}`))
	if err != nil || !handled || result.IsError {
		t.Fatalf("disabled scheduled jobs handled=%t err=%v result=%+v", handled, err, result)
	}
	view, ok := result.StructuredContent.(jobspkg.ScheduledJobsView)
	if !ok || view.Enabled || len(view.Jobs) != 0 {
		t.Fatalf("disabled view = %+v", result.StructuredContent)
	}
	logs, handled, err := server.callJobTool("get_scheduled_job_logs", json.RawMessage(`{"job":"x","execution":"y"}`))
	if err != nil || !handled || !logs.IsError {
		t.Fatalf("disabled logs handled=%t err=%v result=%+v", handled, err, logs)
	}
}

func intPointerValue(value int) *int { return &value }
