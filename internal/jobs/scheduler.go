// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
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
	Launch     func(context.Context, Job) error
}

type scheduledJob struct {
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
	launch     func(context.Context, Job) error

	mu          sync.Mutex
	jobs        []scheduledJob
	seen        bool
	exists      bool
	raw         []byte
	lastReadErr string
	lastFired   map[string]time.Time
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
		scheduler.launch = func(ctx context.Context, job Job) error {
			return launchCommand(ctx, job, logger)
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

// Tick reloads the config when it changed and launches each job whose schedule
// matches now, at most once per job per minute.
func (s *Scheduler) Tick(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	now := s.now()
	minute := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), now.Minute(), 0, 0, now.Location())
	var due []Job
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
		due = append(due, entry.job)
	}
	s.mu.Unlock()
	for _, job := range due {
		if ctx.Err() != nil {
			return
		}
		if err := s.launch(ctx, job); err != nil {
			s.logger.Printf("eland: scheduled job %s: %v", job.Path, err)
		}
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
	loaded := make([]scheduledJob, 0, len(config.Jobs))
	for _, job := range config.Jobs {
		schedule, scheduleErr := ParseSchedule(job.Schedule)
		if scheduleErr != nil {
			s.logger.Printf("eland: jobs config %s: %v", s.configPath, scheduleErr)
			return
		}
		loaded = append(loaded, scheduledJob{
			job:      job,
			schedule: schedule,
			key:      job.Schedule + "\x00" + job.Path + "\x00" + job.LogPath,
		})
	}
	s.jobs = loaded
	s.logger.Printf("eland: loaded %d scheduled job(s) from %s", len(loaded), s.configPath)
}

// launchCommand starts one job asynchronously with both stdout and stderr
// appended to its configured log path.
func launchCommand(ctx context.Context, job Job, logger *log.Logger) error {
	if err := os.MkdirAll(filepath.Dir(job.LogPath), 0o700); err != nil {
		return fmt.Errorf("create log directory %s: %w", filepath.Dir(job.LogPath), err)
	}
	logFile, err := os.OpenFile(job.LogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open log %s: %w", job.LogPath, err)
	}
	command := exec.CommandContext(ctx, job.Path)
	command.Stdout = logFile
	command.Stderr = logFile
	if err := command.Start(); err != nil {
		_ = logFile.Close()
		return fmt.Errorf("start %s: %w", job.Path, err)
	}
	logger.Printf("eland: started scheduled job %s (log %s)", job.Path, job.LogPath)
	go func() {
		waitErr := command.Wait()
		_ = logFile.Close()
		if waitErr != nil {
			logger.Printf("eland: scheduled job %s exited with error: %v", job.Path, waitErr)
			return
		}
		logger.Printf("eland: scheduled job %s completed", job.Path)
	}()
	return nil
}
