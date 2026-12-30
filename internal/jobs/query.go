// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package jobs

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// QueryOptions controls the scheduled-jobs query result. Job optionally
// selects one configured job by id, 1-based index, or executable path. Limit
// and Offset page the executions list, newest first.
type QueryOptions struct {
	Job    string
	Limit  int
	Offset int
}

// ExecutionView is one scheduled job execution from the lifecycle log, with
// its started and completed attributes paired. Running is true when a started
// row has no matching completed row yet.
type ExecutionView struct {
	ID          string   `json:"id"`
	JobID       string   `json:"jobId,omitempty"`
	StartedAt   string   `json:"startedAt,omitempty"`
	CompletedAt string   `json:"completedAt,omitempty"`
	Running     bool     `json:"running"`
	ExitCode    *int     `json:"exitCode,omitempty"`
	Error       string   `json:"error,omitempty"`
	PID         int      `json:"pid,omitempty"`
	Schedule    string   `json:"schedule,omitempty"`
	Executable  string   `json:"executable,omitempty"`
	Arguments   []string `json:"arguments,omitempty"`
	LogPath     string   `json:"logPath,omitempty"`
	StdoutPath  string   `json:"stdoutPath,omitempty"`
	StderrPath  string   `json:"stderrPath,omitempty"`
}

// JobView is one configured scheduled job with its latest run, next run, most
// recent exit code, and the current paged execution slice when selected.
type JobView struct {
	ID                 string         `json:"id"`
	Index              int            `json:"index"`
	Name               string         `json:"name"`
	Schedule           string         `json:"schedule"`
	Executable         string         `json:"executable"`
	Arguments          []string       `json:"arguments"`
	LogPath            string         `json:"logPath"`
	MostRecentRun      *ExecutionView `json:"mostRecentRun,omitempty"`
	NextScheduledRun   string         `json:"nextScheduledRun,omitempty"`
	MostRecentExitCode *int           `json:"mostRecentExitCode,omitempty"`
}

// ScheduledJobsView is the scheduled-jobs query result.
type ScheduledJobsView struct {
	Enabled      bool            `json:"enabled"`
	ConfigPath   string          `json:"configPath,omitempty"`
	EventLogPath string          `json:"eventLogPath,omitempty"`
	ReadAt       string          `json:"readAt"`
	Job          string          `json:"job,omitempty"`
	Jobs         []JobView       `json:"jobs"`
	Executions   []ExecutionView `json:"executions"`
	Offset       int             `json:"offset"`
	Limit        int             `json:"limit"`
	Total        int             `json:"total"`
	HasMore      bool            `json:"hasMore"`
}

// ExecutionLogs is the stdout and stderr review for one job execution.
type ExecutionLogs struct {
	JobID       string `json:"jobId"`
	JobIndex    int    `json:"jobIndex"`
	ExecutionID string `json:"executionId"`
	StartedAt   string `json:"startedAt,omitempty"`
	CompletedAt string `json:"completedAt,omitempty"`
	Running     bool   `json:"running"`
	ExitCode    *int   `json:"exitCode,omitempty"`
	Error       string `json:"error,omitempty"`
	LogPath     string `json:"logPath,omitempty"`
	StdoutPath  string `json:"stdoutPath,omitempty"`
	StderrPath  string `json:"stderrPath,omitempty"`
	Stdout      string `json:"stdout"`
	Stderr      string `json:"stderr"`
	Combined    string `json:"combined,omitempty"`
}

const (
	defaultExecutionLimit = 20
	maxExecutionLimit     = 200
)

// JobID is the stable identity of a configured job definition. It does not
// depend on the job's position in the configuration file, so reordering jobs
// does not reassign old executions.
func JobID(job Job) string {
	hash := sha256.New()
	fmt.Fprintf(hash, "%s\x00%s\x00%s\x00%s", job.Schedule, job.Executable,
		strings.Join(job.Arguments, "\x1f"), job.LogPath)
	return "job-" + hex.EncodeToString(hash.Sum(nil))[:12]
}

// ScheduledJobs returns configured jobs with their most recent run, next
// scheduled run and most recent exit code, plus a page of executions newest
// first.
func (s *Scheduler) ScheduledJobs(options QueryOptions) (ScheduledJobsView, error) {
	if s == nil {
		return ScheduledJobsView{Enabled: false, Jobs: []JobView{}, Executions: []ExecutionView{}, ReadAt: FormatUTCTimestamp(time.Now())}, nil
	}
	now := s.now()
	if options.Offset < 0 {
		return ScheduledJobsView{}, errors.New("offset must not be negative")
	}
	limit := options.Limit
	if limit <= 0 {
		limit = defaultExecutionLimit
	}
	if limit > maxExecutionLimit {
		limit = maxExecutionLimit
	}
	configPath, eventLogPath, definitions := s.snapshotJobs()
	executions, err := readExecutions(eventLogPath, definitions)
	if err != nil {
		return ScheduledJobsView{}, err
	}
	view := ScheduledJobsView{
		Enabled:      true,
		ConfigPath:   configPath,
		EventLogPath: eventLogPath,
		ReadAt:       FormatUTCTimestamp(now),
		Job:          strings.TrimSpace(options.Job),
		Jobs:         []JobView{},
		Executions:   []ExecutionView{},
		Offset:       options.Offset,
		Limit:        limit,
	}
	selectedID := ""
	if strings.TrimSpace(options.Job) != "" {
		id, ok := resolveJobSelector(options.Job, definitions)
		if !ok {
			return ScheduledJobsView{}, fmt.Errorf("scheduled job %q not found", options.Job)
		}
		selectedID = id
	}
	for index, definition := range definitions {
		if selectedID != "" && definition.id != selectedID {
			continue
		}
		jobView := JobView{
			ID:         definition.id,
			Index:      index,
			Name:       definition.job.Name,
			Schedule:   definition.job.Schedule,
			Executable: definition.job.Executable,
			Arguments:  append([]string{}, definition.job.Arguments...),
			LogPath:    definition.job.LogPath,
		}
		for _, execution := range executions {
			if execution.JobID != definition.id {
				continue
			}
			if jobView.MostRecentRun == nil {
				copy := execution
				jobView.MostRecentRun = &copy
			}
			if execution.ExitCode != nil {
				code := *execution.ExitCode
				jobView.MostRecentExitCode = &code
				break
			}
		}
		if schedule, err := ParseSchedule(definition.job.Schedule); err == nil {
			if next := schedule.Next(now); !next.IsZero() {
				jobView.NextScheduledRun = FormatUTCTimestamp(next.UTC())
			}
		}
		view.Jobs = append(view.Jobs, jobView)
	}
	filtered := make([]ExecutionView, 0, len(executions))
	for _, execution := range executions {
		if selectedID != "" && execution.JobID != selectedID {
			continue
		}
		filtered = append(filtered, execution)
	}
	view.Total = len(filtered)
	start := options.Offset
	if start > len(filtered) {
		start = len(filtered)
	}
	end := start + limit
	if end > len(filtered) {
		end = len(filtered)
	}
	view.Executions = append(view.Executions, filtered[start:end]...)
	view.HasMore = end < len(filtered)
	return view, nil
}

// ExecutionLogs returns the stdout and stderr logs for one execution of one
// configured job. New executions carry separate stream paths; an older
// execution without sidecar files falls back to its combined log in Combined.
func (s *Scheduler) ExecutionLogs(jobSelector, executionID string) (ExecutionLogs, error) {
	if s == nil {
		return ExecutionLogs{}, errors.New("scheduled jobs are not enabled")
	}
	if strings.TrimSpace(executionID) == "" {
		return ExecutionLogs{}, errors.New("execution is required")
	}
	_, eventLogPath, definitions := s.snapshotJobs()
	jobIDValue, ok := resolveJobSelector(jobSelector, definitions)
	if !ok {
		return ExecutionLogs{}, fmt.Errorf("scheduled job %q not found", jobSelector)
	}
	executions, err := readExecutions(eventLogPath, definitions)
	if err != nil {
		return ExecutionLogs{}, err
	}
	var selected *ExecutionView
	for index := range executions {
		if executions[index].ID == strings.TrimSpace(executionID) && executions[index].JobID == jobIDValue {
			selected = &executions[index]
			break
		}
	}
	if selected == nil {
		return ExecutionLogs{}, fmt.Errorf("execution %q not found for scheduled job %q", executionID, jobSelector)
	}
	jobIndex := -1
	for index, definition := range definitions {
		if definition.id == jobIDValue {
			jobIndex = index
			break
		}
	}
	result := ExecutionLogs{
		JobID:       jobIDValue,
		JobIndex:    jobIndex,
		ExecutionID: selected.ID,
		StartedAt:   selected.StartedAt,
		CompletedAt: selected.CompletedAt,
		Running:     selected.Running,
		ExitCode:    selected.ExitCode,
		Error:       selected.Error,
		LogPath:     selected.LogPath,
		StdoutPath:  selected.StdoutPath,
		StderrPath:  selected.StderrPath,
	}
	if result.StdoutPath == "" && result.LogPath != "" {
		result.StdoutPath = result.LogPath + ".stdout"
	}
	if result.StderrPath == "" && result.LogPath != "" {
		result.StderrPath = result.LogPath + ".stderr"
	}
	readStdout, stdoutErr := readOptionalFile(result.StdoutPath)
	if stdoutErr != nil {
		return ExecutionLogs{}, fmt.Errorf("read stdout %s: %w", result.StdoutPath, stdoutErr)
	}
	readStderr, stderrErr := readOptionalFile(result.StderrPath)
	if stderrErr != nil {
		return ExecutionLogs{}, fmt.Errorf("read stderr %s: %w", result.StderrPath, stderrErr)
	}
	if readStdout.found || readStderr.found {
		result.Stdout = readStdout.text
		result.Stderr = readStderr.text
		return result, nil
	}
	combined, combinedErr := readOptionalFile(result.LogPath)
	if combinedErr != nil {
		return ExecutionLogs{}, fmt.Errorf("read log %s: %w", result.LogPath, combinedErr)
	}
	if combined.found {
		result.Combined = combined.text
	}
	return result, nil
}

type fileContent struct {
	text  string
	found bool
}

func readOptionalFile(path string) (fileContent, error) {
	if strings.TrimSpace(path) == "" {
		return fileContent{}, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return fileContent{}, nil
	}
	if err != nil {
		return fileContent{}, err
	}
	return fileContent{text: string(raw), found: true}, nil
}

type jobDefinition struct {
	id  string
	job Job
}

func (s *Scheduler) snapshotJobs() (configPath, eventLogPath string, definitions []jobDefinition) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reloadLocked()
	configPath = s.configPath
	eventLogPath = s.eventLogPath
	definitions = make([]jobDefinition, 0, len(s.jobs))
	for _, entry := range s.jobs {
		definitions = append(definitions, jobDefinition{id: entry.id, job: entry.job})
	}
	return configPath, eventLogPath, definitions
}

func resolveJobSelector(selector string, definitions []jobDefinition) (string, bool) {
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return "", false
	}
	for _, definition := range definitions {
		if definition.id == selector || definition.job.Executable == selector {
			return definition.id, true
		}
	}
	if number, err := strconv.Atoi(selector); err == nil && number >= 1 && number <= len(definitions) {
		return definitions[number-1].id, true
	}
	return "", false
}

type executionRecord struct {
	view        ExecutionView
	started     *Event
	completed   *Event
	sequence    int
	fallbackKey string
	startedAt   time.Time
	completedAt time.Time
}

func readExecutions(path string, definitions []jobDefinition) ([]ExecutionView, error) {
	if strings.TrimSpace(path) == "" {
		return []ExecutionView{}, nil
	}
	events, err := readLifecycleEvents(path)
	if err != nil {
		return nil, err
	}
	records := make([]*executionRecord, 0)
	byID := map[string]*executionRecord{}
	pendingByFallback := map[string][]*executionRecord{}
	usedIDs := map[string]bool{}
	for sequence, event := range events {
		if event.Event != "started" && event.Event != "completed" {
			continue
		}
		key := event.ExecutionID
		fallbackKey := fallbackEventKey(event)
		if event.Event == "started" {
			record := &executionRecord{
				sequence: sequence, fallbackKey: fallbackKey, started: &event,
			}
			if key == "" {
				key = synthesizedExecutionID(event, sequence, usedIDs)
			}
			if key == "" || usedIDs[key] {
				key = synthesizedExecutionID(event, sequence, usedIDs)
			}
			record.view.ID = key
			usedIDs[key] = true
			byID[key] = record
			if event.ExecutionID == "" {
				pendingByFallback[fallbackKey] = append(pendingByFallback[fallbackKey], record)
			}
			records = append(records, record)
			continue
		}
		record := byID[key]
		if record == nil && key != "" && event.ExecutionID != "" {
			record = &executionRecord{sequence: sequence, fallbackKey: fallbackKey}
			record.view.ID = key
			usedIDs[key] = true
			byID[key] = record
			records = append(records, record)
		}
		if record == nil {
			if queue := pendingByFallback[fallbackKey]; len(queue) > 0 {
				record = queue[0]
				pendingByFallback[fallbackKey] = queue[1:]
			}
		}
		if record == nil {
			id := key
			if id == "" {
				id = synthesizedExecutionID(event, sequence, usedIDs)
			}
			if usedIDs[id] {
				id = synthesizedExecutionID(event, sequence, usedIDs)
			}
			record = &executionRecord{sequence: sequence, fallbackKey: fallbackKey}
			record.view.ID = id
			usedIDs[id] = true
			byID[id] = record
			records = append(records, record)
		}
		record.completed = &event
	}
	for _, record := range records {
		view := &record.view
		if record.started != nil {
			event := *record.started
			view.StartedAt = event.Time
			view.PID = event.PID
			view.Schedule = event.Schedule
			view.Executable = event.Executable
			view.Arguments = append([]string{}, event.Arguments...)
			view.LogPath = event.LogPath
			view.StdoutPath = event.StdoutPath
			view.StderrPath = event.StderrPath
			view.JobID = event.JobID
			record.startedAt = parseEventTime(event.Time)
		}
		if record.completed != nil {
			event := *record.completed
			view.CompletedAt = event.Time
			if view.PID == 0 {
				view.PID = event.PID
			}
			if view.Schedule == "" {
				view.Schedule = event.Schedule
			}
			if view.Executable == "" {
				view.Executable = event.Executable
			}
			if len(view.Arguments) == 0 {
				view.Arguments = append([]string{}, event.Arguments...)
			}
			if view.LogPath == "" {
				view.LogPath = event.LogPath
			}
			if view.StdoutPath == "" {
				view.StdoutPath = event.StdoutPath
			}
			if view.StderrPath == "" {
				view.StderrPath = event.StderrPath
			}
			if view.JobID == "" {
				view.JobID = event.JobID
			}
			view.ExitCode = event.ExitCode
			view.Error = event.Error
			record.completedAt = parseEventTime(event.Time)
		}
		view.Running = record.started != nil && record.completed == nil
		if view.JobID == "" {
			view.JobID = matchExecutionJob(view, definitions)
		}
		if view.StartedAt == "" {
			view.StartedAt = view.CompletedAt
		}
	}
	sort.SliceStable(records, func(left, right int) bool {
		lt, rt := recordSortTime(records[left]), recordSortTime(records[right])
		if !lt.Equal(rt) {
			return lt.After(rt)
		}
		return records[left].sequence > records[right].sequence
	})
	out := make([]ExecutionView, 0, len(records))
	for _, record := range records {
		out = append(out, record.view)
	}
	return out, nil
}

func recordSortTime(record *executionRecord) time.Time {
	if !record.startedAt.IsZero() {
		return record.startedAt
	}
	if !record.completedAt.IsZero() {
		return record.completedAt
	}
	return time.Time{}
}

func matchExecutionJob(view *ExecutionView, definitions []jobDefinition) string {
	reference := parseEventTime(view.StartedAt)
	if reference.IsZero() {
		reference = parseEventTime(view.CompletedAt)
	}
	if reference.IsZero() {
		return ""
	}
	for _, definition := range definitions {
		job := definition.job
		if job.Schedule != view.Schedule || job.Executable != view.Executable {
			continue
		}
		if !sameStrings(InterpolateArguments(job.Arguments, reference), view.Arguments) {
			continue
		}
		if InterpolateTimestamp(job.LogPath, reference) != view.LogPath {
			continue
		}
		return definition.id
	}
	for _, definition := range definitions {
		job := definition.job
		if job.Schedule == view.Schedule && job.Executable == view.Executable {
			return definition.id
		}
	}
	return ""
}

// InterpolateArguments expands ${utcTimestamp} in every configured argument at
// the invocation instant.
func InterpolateArguments(arguments []string, at time.Time) []string {
	out := make([]string, len(arguments))
	for index, argument := range arguments {
		out[index] = InterpolateTimestamp(argument, at)
	}
	return out
}

func sameStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func fallbackEventKey(event Event) string {
	return fmt.Sprintf("%d\x00%s\x00%s\x00%s\x00%s",
		event.PID, event.LogPath, event.Schedule, event.Executable, strings.Join(event.Arguments, "\x1f"))
}

func synthesizedExecutionID(event Event, sequence int, used map[string]bool) string {
	id := ""
	if event.Time != "" && event.PID > 0 {
		id = event.Time + "-" + strconv.Itoa(event.PID)
	}
	if id == "" || used[id] {
		id = fmt.Sprintf("exec-%d", sequence+1)
	}
	for used[id] {
		id += "-x"
	}
	return id
}

func parseEventTime(raw string) time.Time {
	parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}
	}
	return parsed
}

func readLifecycleEvents(path string) ([]Event, error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read scheduled jobs log %s: %w", path, err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	events := []Event{}
	line := 0
	for scanner.Scan() {
		line++
		raw := strings.TrimSpace(scanner.Text())
		if raw == "" {
			continue
		}
		var event Event
		if err := json.Unmarshal([]byte(raw), &event); err != nil {
			return nil, fmt.Errorf("decode scheduled jobs log %s line %d: %w", path, line, err)
		}
		events = append(events, event)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read scheduled jobs log %s: %w", path, err)
	}
	return events, nil
}
