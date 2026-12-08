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
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// HartebeestStart selects a Hartebeest run to launch. Exactly one of Run
// (resume an existing route) and Route (start a new run) is required.
type HartebeestStart struct {
	Run     string `json:"run,omitempty"`
	Route   string `json:"route,omitempty"`
	LogPath string `json:"log_path,omitempty"`
}

// HartebeestResult is the successful start response.
type HartebeestResult struct {
	PID       int    `json:"pid"`
	Mode      string `json:"mode"`
	Run       string `json:"run,omitempty"`
	Route     string `json:"route,omitempty"`
	LogPath   string `json:"logPath"`
	StartedAt string `json:"startedAt"`
	Issue     string `json:"issue,omitempty"`
	Leaf      string `json:"leaf,omitempty"`
}

// HartebeestRun is one managed Hartebeest process in list_state.
type HartebeestRun struct {
	Run       string `json:"run,omitempty"`
	Route     string `json:"route,omitempty"`
	Mode      string `json:"mode"`
	PID       int    `json:"pid"`
	LogPath   string `json:"logPath"`
	StartedAt string `json:"startedAt"`
	Status    string `json:"status"`
	ExitError string `json:"exitError,omitempty"`
	State     string `json:"state,omitempty"`
	Step      string `json:"step,omitempty"`
	Agent     string `json:"agent,omitempty"`
	Outcome   string `json:"outcome,omitempty"`
	Issue     string `json:"issue,omitempty"`
	Leaf      string `json:"leaf,omitempty"`
}

// HartebeestStopRequest selects managed runs to stop.
type HartebeestStopRequest struct {
	Runs  []string `json:"runs,omitempty"`
	All   bool     `json:"all,omitempty"`
	Force bool     `json:"force,omitempty"`
}

// HartebeestStopResult is one target's outcome.
type HartebeestStopResult struct {
	Run     string `json:"run,omitempty"`
	Route   string `json:"route,omitempty"`
	PID     int    `json:"pid,omitempty"`
	Outcome string `json:"outcome"`
	Message string `json:"message,omitempty"`
}

type managedHartebeest struct {
	key       string
	mode      string
	run       string
	route     string
	logPath   string
	pid       int
	startedAt time.Time
	leaf      string
	issue     string
	command   *exec.Cmd
	done      chan struct{}
	exitErr   error
}

// HartebeestController owns the Hartebeest runs Eland started. Hartebeest owns
// the Klipspringer steps; Eland observes those steps through the Sassaby _live
// claims, not by launching Klipspringer directly.
type HartebeestController struct {
	monitor      *Monitor
	registry     Registry
	binary       string
	klipspringer string
	host         string
	run          string
	startGrace   time.Duration
	stopTimeout  time.Duration
	logger       *log.Logger

	mu   sync.Mutex
	runs map[string]*managedHartebeest
}

// NewHartebeestController returns the controller for the configured binaries.
func NewHartebeestController(monitor *Monitor, registry Registry, binary, klipspringer, host, run string, startGrace, stopTimeout time.Duration, logger *log.Logger) *HartebeestController {
	if logger == nil {
		logger = log.Default()
	}
	return &HartebeestController{
		monitor: monitor, registry: registry, binary: binary, klipspringer: klipspringer,
		host: host, run: run, startGrace: startGrace, stopTimeout: stopTimeout,
		logger: logger, runs: map[string]*managedHartebeest{},
	}
}

// Start launches one Hartebeest run and returns after the short startup grace.
// The process is not tied to the MCP request and survives an Eland exit.
func (c *HartebeestController) Start(ctx context.Context, request HartebeestStart) (HartebeestResult, error) {
	hasRun := strings.TrimSpace(request.Run) != ""
	hasRoute := strings.TrimSpace(request.Route) != ""
	if hasRun == hasRoute {
		return HartebeestResult{}, fmt.Errorf("start_instance takes exactly one of run or route")
	}
	mode := "run"
	target := ""
	runDir := ""
	if hasRun {
		mode = "resume"
		cleanRun, err := cleanAbsolute(request.Run, "run")
		if err != nil {
			return HartebeestResult{}, err
		}
		info, err := os.Stat(cleanRun)
		if err != nil || !info.IsDir() {
			return HartebeestResult{}, fmt.Errorf("run %q is not a directory", cleanRun)
		}
		runDir = cleanRun
		target = cleanRun
	} else {
		route, err := cleanAbsolute(request.Route, "route")
		if err != nil {
			return HartebeestResult{}, err
		}
		info, err := os.Stat(route)
		if err != nil || !info.Mode().IsRegular() {
			return HartebeestResult{}, fmt.Errorf("route %q is not a regular file", route)
		}
		target = route
		runDir = filepath.Dir(route)
	}
	logPath := request.LogPath
	if logPath == "" {
		if hasRun {
			logPath = filepath.Join(runDir, "eland-hartebeest.log")
		} else {
			logPath = target + ".eland.log"
		}
	}
	logPath, err := cleanAbsolute(logPath, "log_path")
	if err != nil {
		return HartebeestResult{}, err
	}

	c.mu.Lock()
	for _, existing := range c.runs {
		if existing.running() && (existing.run == target || existing.route == target || existing.key == target) {
			c.mu.Unlock()
			return HartebeestResult{}, fmt.Errorf("a Hartebeest run for %q is already running", target)
		}
	}
	c.mu.Unlock()

	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return HartebeestResult{}, fmt.Errorf("open log %q: %w", logPath, err)
	}
	args := []string{mode}
	if hasRun {
		args = append(args, "--run", runDir)
	} else {
		args = append(args, "--route", target)
	}
	args = append(args, "--accept", "evidence")
	if strings.TrimSpace(c.klipspringer) != "" {
		args = append(args, "--klipspringer", c.klipspringer)
	}
	command := exec.Command(c.binary, args...)
	command.Stdout = logFile
	command.Stderr = logFile
	if err := command.Start(); err != nil {
		logFile.Close()
		return HartebeestResult{}, fmt.Errorf("start Hartebeest: %w", err)
	}
	_ = logFile.Close()

	issue, leaf := readHartebeestLeaf(runDir)
	managed := &managedHartebeest{
		key: target, mode: mode, run: runDir, route: func() string {
			if hasRun {
				return ""
			}
			return target
		}(),
		logPath: logPath, pid: command.Process.Pid, startedAt: time.Now().UTC(),
		leaf: leaf, issue: issue, command: command, done: make(chan struct{}),
	}
	c.mu.Lock()
	c.runs[target] = managed
	c.mu.Unlock()
	go c.wait(managed)

	select {
	case <-managed.done:
		reason := c.exitReason(managed, "Hartebeest exited during startup")
		c.failed(managed, reason)
		return HartebeestResult{}, fmt.Errorf("%s", reason)
	case <-ctx.Done():
		c.stopChild(managed, true)
		c.failed(managed, "start canceled: "+ctx.Err().Error())
		return HartebeestResult{}, ctx.Err()
	case <-time.After(c.startGrace):
	}

	message := fmt.Sprintf("Started Hartebeest %s for %s (pid %d)", mode, target, managed.pid)
	if managed.issue != "" {
		message = fmt.Sprintf("Started Hartebeest %s for issue %s (pid %d)", mode, managed.issue, managed.pid)
	}
	if managed.leaf != "" {
		row := InterventionRow{
			V: 1, TS: formatInstant(time.Now()),
			Issue: managed.issue, Run: c.run, Host: c.host,
			Action: "start-issued", Outcome: "issued", Message: message,
			TargetRun: managed.run, TargetPID: managed.pid, Source: "mcp",
			Reason: fmt.Sprintf("%s %s", mode, target),
		}
		if err := c.registry.Append(managed.leaf, row); err != nil {
			c.logger.Printf("eland: append @interventions Hartebeest start for %s: %v", managed.leaf, err)
		}
	}
	// Hartebeest starts a Klipspringer step; refresh the _live view shortly.
	go func() {
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-timer.C:
			if err := c.monitor.Scan(context.Background()); err != nil {
				c.logger.Printf("eland: post-Hartebeest-start scan: %v", err)
			}
		case <-managed.done:
		}
	}()
	return HartebeestResult{
		PID: managed.pid, Mode: mode, Run: managed.run, Route: managed.route,
		LogPath: managed.logPath, StartedAt: formatInstant(managed.startedAt),
		Issue: managed.issue, Leaf: managed.leaf,
	}, nil
}

// State lists the managed Hartebeest runs and their latest journal position.
func (c *HartebeestController) State() []HartebeestRun {
	c.mu.Lock()
	defer c.mu.Unlock()
	runs := make([]HartebeestRun, 0, len(c.runs))
	for _, managed := range c.runs {
		status := "running"
		exitError := ""
		if !managed.running() {
			status = "exited"
			if managed.exitErr != nil {
				exitError = managed.exitErr.Error()
			}
		}
		state, step, agent, outcome := latestHartebeestState(managed.run)
		runs = append(runs, HartebeestRun{
			Run: managed.run, Route: managed.route, Mode: managed.mode,
			PID: managed.pid, LogPath: managed.logPath, StartedAt: formatInstant(managed.startedAt),
			Status: status, ExitError: exitError, State: state, Step: step,
			Agent: agent, Outcome: outcome, Issue: managed.issue, Leaf: managed.leaf,
		})
	}
	sort.Slice(runs, func(left, right int) bool { return runs[left].Run < runs[right].Run })
	return runs
}

// Stop stops managed Hartebeest processes. Hartebeest drains its own
// Klipspringer tree on SIGINT.
func (c *HartebeestController) Stop(ctx context.Context, request HartebeestStopRequest) ([]HartebeestStopResult, error) {
	if request.All && len(request.Runs) > 0 {
		return nil, fmt.Errorf("stop_runs takes either all or explicit runs, not both")
	}
	if !request.All && len(request.Runs) == 0 {
		return nil, fmt.Errorf("stop_runs needs runs or all")
	}
	c.mu.Lock()
	targets := []*managedHartebeest{}
	if request.All {
		for _, managed := range c.runs {
			targets = append(targets, managed)
		}
	} else {
		for _, requested := range request.Runs {
			found := (*managedHartebeest)(nil)
			for _, managed := range c.runs {
				if managed.key == requested || managed.run == requested || managed.route == requested {
					found = managed
					break
				}
			}
			if found == nil {
				c.mu.Unlock()
				return nil, fmt.Errorf("no managed Hartebeest run for %q", requested)
			}
			targets = append(targets, found)
		}
	}
	c.mu.Unlock()
	sort.Slice(targets, func(left, right int) bool { return targets[left].key < targets[right].key })
	results := make([]HartebeestStopResult, 0, len(targets))
	for _, managed := range targets {
		if ctx.Err() != nil {
			return results, ctx.Err()
		}
		results = append(results, c.stopOne(managed, request.Force))
	}
	return results, nil
}

func (c *HartebeestController) stopOne(managed *managedHartebeest, force bool) HartebeestStopResult {
	result := HartebeestStopResult{Run: managed.run, Route: managed.route, PID: managed.pid}
	fail := func(outcome, message string) HartebeestStopResult {
		result.Outcome = outcome
		result.Message = message
		c.logStop(managed, "stop-failed", outcome, message)
		return result
	}
	if !managed.running() {
		return fail("not-running", "Hartebeest is already stopped")
	}
	if !hartebeestProcess(managed.pid) {
		return fail("refused", fmt.Sprintf("pid %d is not a running Hartebeest process", managed.pid))
	}
	c.logStop(managed, "stop-issued", "issued",
		fmt.Sprintf("Stopping Hartebeest for %s (pid %d)", managed.key, managed.pid))
	outcome, detail := signalProcessAndWait(managed.pid, c.stopTimeout, force)
	result.Outcome = outcome
	result.Message = detail
	switch outcome {
	case "stopped", "forced":
		c.logStop(managed, "stop-succeeded", outcome,
			fmt.Sprintf("Stopped Hartebeest for %s (pid %d, %s)", managed.key, managed.pid, outcome))
	case "timeout", "error":
		c.logStop(managed, "stop-failed", outcome,
			fmt.Sprintf("Could not stop Hartebeest for %s (pid %d): %s", managed.key, managed.pid, detail))
	}
	return result
}

func (c *HartebeestController) logStop(managed *managedHartebeest, action, outcome, message string) {
	if managed.leaf == "" {
		return
	}
	row := InterventionRow{
		V: 1, TS: formatInstant(time.Now()),
		Issue: managed.issue, Run: c.run, Host: c.host,
		Action: action, Outcome: outcome, Message: message,
		TargetRun: managed.run, TargetPID: managed.pid, Source: "mcp",
		Reason: fmt.Sprintf("%s %s", managed.mode, managed.key),
	}
	if err := c.registry.Append(managed.leaf, row); err != nil {
		c.logger.Printf("eland: append @interventions Hartebeest %s for %s: %v", action, managed.leaf, err)
	}
}

func (c *HartebeestController) failed(managed *managedHartebeest, reason string) {
	message := fmt.Sprintf("Failed to start Hartebeest %s for %s: %s", managed.mode, managed.key, reason)
	if managed.leaf != "" {
		_ = c.registry.Append(managed.leaf, InterventionRow{
			V: 1, TS: formatInstant(time.Now()),
			Issue: managed.issue, Run: c.run, Host: c.host,
			Action: "start-failed", Outcome: "failed", Message: message,
			TargetRun: managed.run, TargetPID: managed.pid, Source: "mcp", Reason: reason,
		})
	}
	c.mu.Lock()
	if current := c.runs[managed.key]; current == managed {
		delete(c.runs, managed.key)
	}
	c.mu.Unlock()
}

func (c *HartebeestController) wait(managed *managedHartebeest) {
	err := managed.command.Wait()
	c.mu.Lock()
	managed.exitErr = err
	close(managed.done)
	c.mu.Unlock()
}

func (c *HartebeestController) exitReason(managed *managedHartebeest, prefix string) string {
	c.mu.Lock()
	err := managed.exitErr
	c.mu.Unlock()
	tail := readTail(managed.logPath, logTailBytes)
	if err != nil {
		return fmt.Sprintf("%s: %v\n%s", prefix, err, tail)
	}
	if strings.TrimSpace(tail) != "" {
		return fmt.Sprintf("%s\n%s", prefix, tail)
	}
	return prefix
}

func (c *HartebeestController) stopChild(managed *managedHartebeest, force bool) {
	if managed == nil || managed.pid <= 0 {
		return
	}
	_, _ = signalProcessAndWait(managed.pid, c.stopTimeout, force)
}

func (m *managedHartebeest) running() bool {
	select {
	case <-m.done:
		return false
	default:
		return processRunning(m.pid)
	}
}

func hartebeestProcess(pid int) bool {
	body, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return false
	}
	args := strings.Split(strings.TrimRight(string(body), "\x00"), "\x00")
	binary, mode := false, false
	for _, arg := range args {
		if strings.Contains(strings.ToLower(filepath.Base(arg)), "hartebeest") {
			binary = true
		}
		if arg == "run" || arg == "resume" {
			mode = true
		}
	}
	return binary && mode
}

// readHartebeestLeaf reads the run's leaf record. A version 2 record carries the
// canonical ref; an older record is joined with the selection artifact.
func readHartebeestLeaf(runDir string) (string, string) {
	body, err := os.ReadFile(filepath.Join(runDir, "registry-leaf.json"))
	if err != nil {
		return "", ""
	}
	var record struct {
		Version int    `json:"version"`
		Project string `json:"project"`
		Issue   int    `json:"issue"`
		Ref     string `json:"ref"`
		Leaf    string `json:"leaf"`
	}
	if json.Unmarshal(body, &record) != nil || record.Leaf == "" {
		return "", ""
	}
	if record.Ref != "" {
		return record.Ref, record.Leaf
	}
	repository := ""
	number := 0
	matches, _ := filepath.Glob(filepath.Join(runDir, "steps", "*", "issue.selected.json"))
	sort.Strings(matches)
	for _, match := range matches {
		selectedRepository, selectedNumber, err := readSelection(match)
		if err == nil {
			repository, number = selectedRepository, selectedNumber
			break
		}
	}
	if repository == "" || number == 0 {
		return "", record.Leaf
	}
	return fmt.Sprintf("%s#%d", repository, number), record.Leaf
}

type selectionFile struct {
	Repository string `json:"repository"`
	Issues     []struct {
		Number   int  `json:"number"`
		Selected bool `json:"selected"`
	} `json:"issues"`
}

func readSelection(path string) (string, int, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return "", 0, err
	}
	var selection selectionFile
	if err := json.Unmarshal(body, &selection); err != nil {
		return "", 0, err
	}
	for _, issue := range selection.Issues {
		if issue.Selected {
			return selection.Repository, issue.Number, nil
		}
	}
	return "", 0, fmt.Errorf("selection names no issue")
}

func latestHartebeestState(runDir string) (state, step, agent, outcome string) {
	lines := tailLines(filepath.Join(runDir, "journal.jsonl"), recordWindow)
	for index := len(lines) - 1; index >= 0; index-- {
		var row struct {
			State   string `json:"state"`
			StepID  string `json:"stepId"`
			Agent   string `json:"agent"`
			Outcome string `json:"outcome"`
		}
		if json.Unmarshal([]byte(lines[index]), &row) != nil {
			continue
		}
		if row.State == "" && row.StepID == "" {
			continue
		}
		return row.State, row.StepID, row.Agent, row.Outcome
	}
	return "", "", "", ""
}
