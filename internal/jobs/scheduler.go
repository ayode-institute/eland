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
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultInterval is how often the scheduler checks the config file and the
// schedule. It is shorter than a minute so every matching minute is observed.
const DefaultInterval = time.Second

// Options configures the scheduled-jobs scheduler.
type Options struct {
	ConfigPath string
	Interval   time.Duration
	Logger     *log.Logger
	Now        func() time.Time
	Launch     func(context.Context, Invocation) error
}

// Invocation is one due job prepared for execution at a specific instant.
// LogPath and Arguments have already had ${utcTimestamp} expanded.
type Invocation struct {
	JobID        string
	Schedule     string
	Executable   string
	Arguments    []string
	LogPath      string
	InvokedAt    time.Time
	EventLogPath string
}

// Event is one JSONL row written to the jobs node's logPath.
type Event struct {
	Event       string   `json:"event"`
	Time        string   `json:"time"`
	JobID       string   `json:"jobId,omitempty"`
	ExecutionID string   `json:"executionId,omitempty"`
	Schedule    string   `json:"schedule"`
	Executable  string   `json:"executable"`
	Arguments   []string `json:"arguments"`
	LogPath     string   `json:"logPath"`
	StdoutPath  string   `json:"stdoutPath,omitempty"`
	StderrPath  string   `json:"stderrPath,omitempty"`
	PID         int      `json:"pid,omitempty"`
	ExitCode    *int     `json:"exitCode,omitempty"`
	Error       string   `json:"error,omitempty"`
}

type scheduledJob struct {
	id       string
	job      Job
	schedule Schedule
	key      string
}

// Scheduler reads the jobs config, watches it for changes, and launches jobs
// whose crontab schedule matches the current minute. It is daemon-owned and
// runs headless.
type Scheduler struct {
	configPath string
	interval   time.Duration
	logger     *log.Logger
	now        func() time.Time
	launch     func(context.Context, Invocation) error

	mu           sync.Mutex
	jobs         []scheduledJob
	eventLogPath string
	seen         bool
	exists       bool
	raw          []byte
	lastReadErr  string
	lastFired    map[string]time.Time
}

// NewScheduler validates options and reads the config once at startup. A
// missing config means zero jobs; a malformed config is refused and logged
// without aborting the daemon, which keeps watching for a valid file.
func NewScheduler(options Options) (*Scheduler, error) {
	path, pathErr := cleanConfiguredPath(options.ConfigPath)
	if pathErr != nil {
		return nil, fmt.Errorf("jobs config path %v", pathErr)
	}
	interval := options.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
	logger := options.Logger
	if logger == nil {
		logger = log.Default()
	}
	now := options.Now
	if now == nil {
		now = time.Now
	}
	scheduler := &Scheduler{
		configPath: path,
		interval:   interval,
		logger:     logger,
		now:        now,
		lastFired:  map[string]time.Time{},
	}
	if options.Launch != nil {
		scheduler.launch = options.Launch
	} else {
		scheduler.launch = func(ctx context.Context, invocation Invocation) error {
			return launchCommand(ctx, invocation, logger, now)
		}
	}
	scheduler.mu.Lock()
	scheduler.reloadLocked()
	scheduler.mu.Unlock()
	return scheduler, nil
}

// Run checks the schedule immediately and then on the configured interval
// until ctx ends.
func (s *Scheduler) Run(ctx context.Context) {
	s.Tick(ctx)
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.Tick(ctx)
		}
	}
}

type dueJob struct {
	job          Job
	jobID        string
	eventLogPath string
}

// Tick reloads the config when it changed and launches each job whose schedule
// matches now, at most once per job per minute.
func (s *Scheduler) Tick(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	now := s.now()
	minute := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), now.Minute(), 0, 0, now.Location())
	var due []dueJob
	s.mu.Lock()
	s.reloadLocked()
	for _, entry := range s.jobs {
		if !entry.schedule.Matches(now) {
			continue
		}
		if last, ok := s.lastFired[entry.key]; ok && last.Equal(minute) {
			continue
		}
		s.lastFired[entry.key] = minute
		due = append(due, dueJob{job: entry.job, jobID: entry.id, eventLogPath: s.eventLogPath})
	}
	s.mu.Unlock()
	for _, item := range due {
		if ctx.Err() != nil {
			return
		}
		invokedAt := s.now().UTC()
		invocation := prepareInvocation(item.job, item.jobID, item.eventLogPath, invokedAt)
		if err := s.launch(ctx, invocation); err != nil {
			s.logger.Printf("eland: scheduled job %s: %v", invocation.Executable, err)
		}
	}
}

func prepareInvocation(job Job, jobID, eventLogPath string, at time.Time) Invocation {
	return Invocation{
		JobID:        jobID,
		Schedule:     job.Schedule,
		Executable:   job.Executable,
		Arguments:    InterpolateArguments(job.Arguments, at),
		LogPath:      InterpolateTimestamp(job.LogPath, at),
		InvokedAt:    at,
		EventLogPath: eventLogPath,
	}
}

// reloadLocked rereads the config file when its bytes changed. A removed file
// clears the job set; a malformed file is refused and keeps the last valid set.
func (s *Scheduler) reloadLocked() {
	raw, err := os.ReadFile(s.configPath)
	if errors.Is(err, os.ErrNotExist) {
		if s.seen && !s.exists {
			return
		}
		s.seen = true
		s.exists = false
		s.raw = nil
		s.jobs = nil
		s.eventLogPath = ""
		s.lastReadErr = ""
		s.logger.Printf("eland: jobs config %s not found; no scheduled jobs", s.configPath)
		return
	}
	if err != nil {
		if err.Error() != s.lastReadErr {
			s.lastReadErr = err.Error()
			s.logger.Printf("eland: jobs config %s: %v", s.configPath, err)
		}
		return
	}
	s.lastReadErr = ""
	if s.seen && s.exists && bytes.Equal(raw, s.raw) {
		return
	}
	s.seen = true
	s.exists = true
	s.raw = append([]byte(nil), raw...)
	config, parseErr := ParseConfig(raw, s.configPath)
	if parseErr != nil {
		s.logger.Printf("eland: %v", parseErr)
		return
	}
	loaded := make([]scheduledJob, 0, len(config.Jobs.Jobs))
	for _, job := range config.Jobs.Jobs {
		schedule, scheduleErr := ParseSchedule(job.Schedule)
		if scheduleErr != nil {
			s.logger.Printf("eland: jobs config %s: %v", s.configPath, scheduleErr)
			return
		}
		loaded = append(loaded, scheduledJob{
			id:       JobID(job),
			job:      job,
			schedule: schedule,
			key:      job.Schedule + "\x00" + job.Executable + "\x00" + job.LogPath + "\x00" + strings.Join(job.Arguments, "\x1f"),
		})
	}
	s.jobs = loaded
	s.eventLogPath = config.Jobs.LogPath
	s.logger.Printf("eland: loaded %d scheduled job(s) from %s", len(loaded), s.configPath)
}

// launchCommand validates the executable and starts one job asynchronously
// with both stdout and stderr appended to its configured log path.
func launchCommand(ctx context.Context, invocation Invocation, logger *log.Logger, now func() time.Time) error {
	if err := validateExecutable(invocation.Executable); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(invocation.LogPath), 0o700); err != nil {
		return fmt.Errorf("create log directory %s: %w", filepath.Dir(invocation.LogPath), err)
	}
	logFile, err := os.OpenFile(invocation.LogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open log %s: %w", invocation.LogPath, err)
	}
	stdoutPath := invocation.LogPath + ".stdout"
	stderrPath := invocation.LogPath + ".stderr"
	stdoutFile, err := os.OpenFile(stdoutPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		_ = logFile.Close()
		return fmt.Errorf("open stdout log %s: %w", stdoutPath, err)
	}
	stderrFile, err := os.OpenFile(stderrPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		_ = logFile.Close()
		_ = stdoutFile.Close()
		return fmt.Errorf("open stderr log %s: %w", stderrPath, err)
	}
	closeLogs := func() {
		_ = logFile.Close()
		_ = stdoutFile.Close()
		_ = stderrFile.Close()
	}
	command := exec.CommandContext(ctx, invocation.Executable, invocation.Arguments...)
	command.Stdout = io.MultiWriter(logFile, stdoutFile)
	command.Stderr = io.MultiWriter(logFile, stderrFile)
	if err := command.Start(); err != nil {
		closeLogs()
		return fmt.Errorf("start %s: %w", invocation.Executable, err)
	}
	pid := command.Process.Pid
	executionID := FormatUTCTimestamp(invocation.InvokedAt) + "-" + strconv.Itoa(pid)
	appendJobEvent(invocation.EventLogPath, Event{
		Event:       "started",
		Time:        FormatUTCTimestamp(invocation.InvokedAt),
		JobID:       invocation.JobID,
		ExecutionID: executionID,
		Schedule:    invocation.Schedule,
		Executable:  invocation.Executable,
		Arguments:   append([]string{}, invocation.Arguments...),
		LogPath:     invocation.LogPath,
		StdoutPath:  stdoutPath,
		StderrPath:  stderrPath,
		PID:         pid,
	}, logger)
	logger.Printf("eland: started scheduled job %s (pid %d, log %s)", invocation.Executable, pid, invocation.LogPath)
	go func() {
		waitErr := command.Wait()
		closeLogs()
		exitCode := 0
		errorText := ""
		if waitErr != nil {
			errorText = waitErr.Error()
			if exitError, ok := waitErr.(*exec.ExitError); ok {
				exitCode = exitError.ExitCode()
			} else {
				exitCode = -1
			}
		}
		completed := Event{
			Event:       "completed",
			Time:        FormatUTCTimestamp(now()),
			JobID:       invocation.JobID,
			ExecutionID: executionID,
			Schedule:    invocation.Schedule,
			Executable:  invocation.Executable,
			Arguments:   append([]string{}, invocation.Arguments...),
			LogPath:     invocation.LogPath,
			StdoutPath:  stdoutPath,
			StderrPath:  stderrPath,
			PID:         pid,
			ExitCode:    &exitCode,
			Error:       errorText,
		}
		appendJobEvent(invocation.EventLogPath, completed, logger)
		if waitErr != nil {
			logger.Printf("eland: scheduled job %s exited with error: %v", invocation.Executable, waitErr)
			return
		}
		logger.Printf("eland: scheduled job %s completed", invocation.Executable)
	}()
	return nil
}

func validateExecutable(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("refuse executable %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("refuse executable %s: not a regular file", path)
	}
	if info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("refuse executable %s: not executable", path)
	}
	return nil
}

var eventLogMu sync.Mutex

func appendJobEvent(path string, event Event, logger *log.Logger) {
	if strings.TrimSpace(path) == "" {
		return
	}
	encoded, err := json.Marshal(event)
	if err != nil {
		logger.Printf("eland: encode job event for %s: %v", path, err)
		return
	}
	encoded = append(encoded, '\n')
	eventLogMu.Lock()
	defer eventLogMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		logger.Printf("eland: job event log %s: create directory: %v", path, err)
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		logger.Printf("eland: job event log %s: %v", path, err)
		return
	}
	_, writeErr := file.Write(encoded)
	closeErr := file.Close()
	if writeErr != nil {
		logger.Printf("eland: job event log %s: write: %v", path, writeErr)
		return
	}
	if closeErr != nil {
		logger.Printf("eland: job event log %s: close: %v", path, closeErr)
	}
}
