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
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// envelopeBytes bounds the run-config document Eland will read.
	envelopeBytes = 8 << 20
	// readyBytes bounds the readiness document Eland will read.
	readyBytes = 1 << 20
	// logTailBytes bounds the launch failure detail returned by the tool.
	logTailBytes = 4 << 10
)

var issueRefPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+#[1-9][0-9]*$`)

// StartResult is the successful start response.
type StartResult struct {
	PID           int    `json:"pid"`
	RunConfig     string `json:"runConfig"`
	ReadyFile     string `json:"readyFile"`
	Leaf          string `json:"leaf"`
	Issue         string `json:"issue"`
	Step          string `json:"step"`
	Instance      string `json:"instance,omitempty"`
	Agent         string `json:"agent,omitempty"`
	LiveKey       string `json:"liveKey,omitempty"`
	LogPath       string `json:"logPath"`
	StartedAt     string `json:"startedAt"`
	RegistryError string `json:"registryError,omitempty"`
}

// StopRequest selects the instances to stop. Exactly one of All or a non-empty
// LiveKeys/Instances list is required.
type StopRequest struct {
	LiveKeys  []string `json:"live_keys,omitempty"`
	Instances []string `json:"instances,omitempty"`
	All       bool     `json:"all,omitempty"`
	Force     bool     `json:"force,omitempty"`
}

// StopResult is one target's outcome.
type StopResult struct {
	LiveKey  string `json:"liveKey,omitempty"`
	Issue    string `json:"issue,omitempty"`
	Step     string `json:"step,omitempty"`
	Instance string `json:"instance,omitempty"`
	PID      int    `json:"pid,omitempty"`
	Ready    string `json:"readyFile,omitempty"`
	Outcome  string `json:"outcome"`
	Message  string `json:"message,omitempty"`
}

// InstanceSummary is the lightweight list_instances row.
type InstanceSummary struct {
	LiveKey  string `json:"liveKey,omitempty"`
	Leaf     string `json:"leaf"`
	Issue    string `json:"issue,omitempty"`
	Step     string `json:"step,omitempty"`
	Instance string `json:"instance,omitempty"`
	Agent    string `json:"agent,omitempty"`
	PID      int    `json:"pid,omitempty"`
	AgentPID int    `json:"agentPid,omitempty"`
	Verdict  string `json:"verdict"`
	Ready    string `json:"readyFile,omitempty"`
	Managed  bool   `json:"managed"`
}

type runEnvelope struct {
	Version    int                        `json:"version"`
	Options    map[string]json.RawMessage `json:"options"`
	Parameters map[string]json.RawMessage `json:"parameters"`
}

type readyDocument struct {
	URL       string `json:"url"`
	SessionID string `json:"sessionID"`
	PID       int    `json:"pid"`
	RunDir    string `json:"runDir"`
	Run       string `json:"run"`
}

type managedInstance struct {
	runConfig  string
	readyFile  string
	leaf       string
	issueRef   string
	step       string
	logPath    string
	pid        int
	startedAt  time.Time
	liveKey    string
	instance   string
	agent      string
	targetRun  string
	targetHost string
	sessionID  string
	command    *exec.Cmd
	done       chan struct{}
	exitErr    error
}

// Controller owns the children Eland started and the operator-facing start/stop
// actions. The monitor remains the source of _live health.
type Controller struct {
	monitor      *Monitor
	registry     Registry
	klipspringer string
	startTimeout time.Duration
	stopTimeout  time.Duration
	logger       *log.Logger
	host         string
	run          string

	mu      sync.Mutex
	managed map[string]*managedInstance
}

// NewController returns a controller for one monitor and registry.
func NewController(monitor *Monitor, registry Registry, klipspringer string, startTimeout, stopTimeout time.Duration, host, run string, logger *log.Logger) *Controller {
	if logger == nil {
		logger = log.Default()
	}
	return &Controller{
		monitor: monitor, registry: registry, klipspringer: klipspringer,
		startTimeout: startTimeout, stopTimeout: stopTimeout,
		logger: logger, host: host, run: run,
		managed: map[string]*managedInstance{},
	}
}

// State merges the monitor's _live view with children Eland started.
func (c *Controller) State() StateSnapshot {
	snapshot := c.monitor.Snapshot()
	c.mu.Lock()
	defer c.mu.Unlock()
	matched := map[string]bool{}
	for index := range snapshot.Instances {
		instance := &snapshot.Instances[index]
		if instance.ReadyFile != "" {
			if ready, err := readReady(instance.ReadyFile); err == nil {
				instance.SupervisorPID = ready.PID
			}
		}
		if managed := c.managed[instance.ReadyFile]; managed != nil {
			instance.Managed = true
			if instance.SupervisorPID == 0 {
				instance.SupervisorPID = managed.pid
			}
			matched[managed.readyFile] = true
		}
	}
	for readyFile, managed := range c.managed {
		if matched[readyFile] || !managed.running() {
			continue
		}
		verdict := "starting"
		if managed.readyFile != "" && managed.pid > 0 {
			verdict = "unobservable"
		}
		snapshot.Instances = append(snapshot.Instances, InstanceState{
			LiveKey: managed.liveKey, Leaf: managed.leaf, Issue: managed.issueRef,
			Step: managed.step, Instance: managed.instance, Agent: managed.agent,
			ReadyFile: managed.readyFile, TargetRun: managed.targetRun, TargetHost: managed.targetHost,
			TargetPID: managed.pid, SupervisorPID: managed.pid, Verdict: verdict, Managed: true,
			LastMessage: "started by Eland; waiting for the _live claim",
		})
	}
	sort.Slice(snapshot.Instances, func(left, right int) bool {
		a, b := snapshot.Instances[left], snapshot.Instances[right]
		if a.Issue != b.Issue {
			return a.Issue < b.Issue
		}
		if a.Step != b.Step {
			return a.Step < b.Step
		}
		return a.Instance < b.Instance
	})
	return snapshot
}

// Instances is the lightweight running list.
func (c *Controller) Instances() []InstanceSummary {
	state := c.State()
	instances := make([]InstanceSummary, 0, len(state.Instances))
	for _, instance := range state.Instances {
		pid := instance.SupervisorPID
		if pid == 0 {
			pid = instance.TargetPID
		}
		instances = append(instances, InstanceSummary{
			LiveKey: instance.LiveKey, Leaf: instance.Leaf, Issue: instance.Issue,
			Step: instance.Step, Instance: instance.Instance, Agent: instance.Agent,
			PID: pid, AgentPID: instance.TargetPID, Verdict: instance.Verdict,
			Ready: instance.ReadyFile, Managed: instance.Managed,
		})
	}
	return instances
}

// Start launches one Klipspringer run from a run-config envelope and waits for
// the named ready file. The child is intentionally not tied to the request
// context: an MCP client disconnect does not kill an instance.
func (c *Controller) Start(ctx context.Context, runConfig, logPath string) (StartResult, error) {
	configPath, err := cleanAbsolute(runConfig, "run_config")
	if err != nil {
		return StartResult{}, err
	}
	info, err := os.Stat(configPath)
	if err != nil || !info.Mode().IsRegular() {
		return StartResult{}, fmt.Errorf("run_config %q is not a regular file", configPath)
	}
	body, err := os.ReadFile(configPath)
	if err != nil || len(body) > envelopeBytes {
		return StartResult{}, fmt.Errorf("run_config %q cannot be read", configPath)
	}
	var envelope runEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil || envelope.Version != 1 || envelope.Options == nil || envelope.Parameters == nil {
		return StartResult{}, fmt.Errorf("run_config %q is not a version 1 envelope", configPath)
	}
	sassabyRoot, ok := stringOption(envelope.Options, "sassaby-root")
	if !ok || sassabyRoot != c.monitor.cfg.Root {
		return StartResult{}, fmt.Errorf("run_config sassaby-root must equal Eland's root %q", c.monitor.cfg.Root)
	}
	leaf, ok := stringOption(envelope.Options, "registry-leaf")
	if !ok {
		return StartResult{}, fmt.Errorf("run_config has no registry-leaf")
	}
	leaf, err = cleanAbsolute(leaf, "registry-leaf")
	if err != nil {
		return StartResult{}, err
	}
	if !within(c.monitor.cfg.Root, leaf) {
		return StartResult{}, fmt.Errorf("registry-leaf %q is outside the Sassaby root", leaf)
	}
	issueRef, ok := stringOption(envelope.Options, "issue-ref")
	if !ok || !issueRefPattern.MatchString(issueRef) {
		return StartResult{}, fmt.Errorf("run_config issue-ref must be owner/repository#number")
	}
	step, ok := stringOption(envelope.Options, "step")
	if !ok || strings.TrimSpace(step) == "" {
		return StartResult{}, fmt.Errorf("run_config has no step")
	}
	readyFile, ok := stringOption(envelope.Options, "ready-file")
	if !ok {
		return StartResult{}, fmt.Errorf("run_config has no ready-file")
	}
	readyFile, err = cleanAbsolute(readyFile, "ready-file")
	if err != nil {
		return StartResult{}, err
	}
	for _, instance := range c.monitor.Snapshot().Instances {
		if instance.ReadyFile == readyFile && instance.Verdict != "dead" {
			return StartResult{}, fmt.Errorf("ready file %q is already in use by instance %s", readyFile, instance.Instance)
		}
	}
	if existing, ok := readSessionByReadyFile(leaf, readyFile); ok && existing.Instance != "" {
		return StartResult{}, fmt.Errorf("ready file %q is already in use by instance %s", readyFile, existing.Instance)
	}
	if logPath == "" {
		logPath = configPath + ".log"
	}
	logPath, err = cleanAbsolute(logPath, "log_path")
	if err != nil {
		return StartResult{}, err
	}

	c.mu.Lock()
	for _, existing := range c.managed {
		if existing.running() && (existing.readyFile == readyFile || existing.runConfig == configPath) {
			c.mu.Unlock()
			return StartResult{}, fmt.Errorf("an instance for this run_config or ready-file is already running")
		}
	}
	c.mu.Unlock()

	// A stale readiness document from a previous run would make this start look
	// ready before the new child exists. The document is transient; remove it.
	if removeErr := os.Remove(readyFile); removeErr != nil && !os.IsNotExist(removeErr) {
		return StartResult{}, fmt.Errorf("clear stale ready file %q: %w", readyFile, removeErr)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return StartResult{}, fmt.Errorf("open log %q: %w", logPath, err)
	}
	command := exec.Command(c.klipspringer, "run", "--run-config", configPath)
	command.Stdout = logFile
	command.Stderr = logFile
	if err := command.Start(); err != nil {
		logFile.Close()
		return StartResult{}, fmt.Errorf("start Klipspringer: %w", err)
	}
	_ = logFile.Close()
	managed := &managedInstance{
		runConfig: configPath, readyFile: readyFile, leaf: leaf, issueRef: issueRef,
		step: step, logPath: logPath, pid: command.Process.Pid, startedAt: time.Now().UTC(),
		command: command, done: make(chan struct{}),
	}
	c.mu.Lock()
	c.managed[readyFile] = managed
	c.mu.Unlock()
	go c.wait(managed)

	// Wait for readiness without tying the child's life to the request.
	deadline := time.Now().Add(c.startTimeout)
	for {
		if ready, readyErr := readReady(readyFile); readyErr == nil {
			return c.started(managed, ready)
		}
		select {
		case <-managed.done:
			reason := c.exitReason(managed, "Klipspringer exited before readiness")
			c.failed(managed, reason)
			return StartResult{}, fmt.Errorf("%s", reason)
		case <-ctx.Done():
			c.stopChild(managed, true)
			c.failed(managed, "start canceled: "+ctx.Err().Error())
			return StartResult{}, ctx.Err()
		default:
		}
		if time.Now().After(deadline) {
			reason := fmt.Sprintf("Klipspringer did not write %s within %s", readyFile, c.startTimeout)
			c.stopChild(managed, true)
			c.failed(managed, reason)
			return StartResult{}, fmt.Errorf("%s", reason)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (c *Controller) started(managed *managedInstance, ready readyDocument) (StartResult, error) {
	session, haveSession := readSessionByReadyFile(managed.leaf, managed.readyFile)
	c.mu.Lock()
	managed.targetRun = ready.Run
	managed.targetHost = c.host
	managed.sessionID = ready.SessionID
	if haveSession {
		managed.liveKey = session.LiveKey
		managed.instance = session.Instance
		managed.agent = session.Agent
		if session.Run != "" {
			managed.targetRun = session.Run
		}
		if session.Host != "" {
			managed.targetHost = session.Host
		}
	}
	c.mu.Unlock()

	message := fmt.Sprintf("Started Klipspringer for issue %s at %s (pid %d)", managed.issueRef, managed.step, managed.pid)
	row := InterventionRow{
		V: 1, TS: formatInstant(time.Now()),
		Issue: managed.issueRef, Run: c.run, Host: c.host,
		Step: managed.step, Instance: managed.instance, Agent: managed.agent,
		Action: "start-issued", Outcome: "issued", Message: message,
		TargetRun: managed.targetRun, TargetHost: managed.targetHost, TargetPID: managed.pid,
		TargetSessionID: managed.sessionID, ReadyFile: managed.readyFile, Source: "mcp",
		Reason: managed.runConfig,
	}
	registryError := ""
	if err := c.registry.Append(managed.leaf, row); err != nil {
		registryError = err.Error()
		c.logger.Printf("eland: append @interventions start for %s: %v", managed.leaf, err)
	}
	result := StartResult{
		PID: managed.pid, RunConfig: managed.runConfig, ReadyFile: managed.readyFile,
		Leaf: managed.leaf, Issue: managed.issueRef, Step: managed.step,
		Instance: managed.instance, Agent: managed.agent, LiveKey: managed.liveKey,
		LogPath: managed.logPath, StartedAt: formatInstant(managed.startedAt),
		RegistryError: registryError,
	}
	// Populate the _live view promptly instead of waiting for the next tick.
	go func() {
		if err := c.monitor.Scan(context.Background()); err != nil {
			c.logger.Printf("eland: post-start scan: %v", err)
		}
	}()
	return result, nil
}

// Stop stops one or more selected instances. It signals the Klipspringer
// supervisor pid from the instance's ready file, never the agent pid.
func (c *Controller) Stop(ctx context.Context, request StopRequest) ([]StopResult, error) {
	if request.All && (len(request.LiveKeys) > 0 || len(request.Instances) > 0) {
		return nil, fmt.Errorf("stop_instances takes either all or explicit targets, not both")
	}
	if !request.All && len(request.LiveKeys) == 0 && len(request.Instances) == 0 {
		return nil, fmt.Errorf("stop_instances needs live_keys, instances, or all")
	}
	targets, err := c.stopTargets(request)
	if err != nil {
		return nil, err
	}
	results := make([]StopResult, 0, len(targets))
	for _, target := range targets {
		if ctx.Err() != nil {
			return results, ctx.Err()
		}
		results = append(results, c.stopOne(target, request.Force))
	}
	return results, nil
}

type stopTarget struct {
	leaf       string
	issue      string
	step       string
	instance   string
	agent      string
	liveKey    string
	readyFile  string
	pid        int
	targetRun  string
	targetHost string
	sessionID  string
}

func (c *Controller) stopTargets(request StopRequest) ([]stopTarget, error) {
	state := c.State()
	c.mu.Lock()
	defer c.mu.Unlock()
	targets := map[string]stopTarget{}
	add := func(instance InstanceState, managed *managedInstance) {
		key := instance.ReadyFile
		if managed != nil {
			key = managed.readyFile
		}
		if key == "" {
			key = instance.LiveKey + "\x00" + instance.Instance
		}
		if key == "\x00" {
			key = instance.Leaf + "\x00" + instance.Step
		}
		if _, exists := targets[key]; exists {
			return
		}
		target := stopTarget{
			leaf: instance.Leaf, issue: instance.Issue, step: instance.Step,
			instance: instance.Instance, agent: instance.Agent, liveKey: instance.LiveKey,
			readyFile: instance.ReadyFile, pid: instance.TargetPID,
			targetRun: instance.TargetRun, targetHost: instance.TargetHost,
		}
		if managed != nil {
			target.leaf = managed.leaf
			target.issue = managed.issueRef
			target.step = managed.step
			target.instance = managed.instance
			target.agent = managed.agent
			target.liveKey = managed.liveKey
			target.readyFile = managed.readyFile
			target.pid = managed.pid
			target.targetRun = managed.targetRun
			target.targetHost = managed.targetHost
			target.sessionID = managed.sessionID
		}
		targets[key] = target
	}
	if request.All {
		for _, instance := range state.Instances {
			add(instance, c.managed[instance.ReadyFile])
		}
		for _, managed := range c.managed {
			if !managed.running() {
				continue
			}
			add(InstanceState{Leaf: managed.leaf, Issue: managed.issueRef, Step: managed.step,
				Instance: managed.instance, Agent: managed.agent, LiveKey: managed.liveKey,
				ReadyFile: managed.readyFile, TargetPID: managed.pid,
				TargetRun: managed.targetRun, TargetHost: managed.targetHost}, managed)
		}
	} else {
		for _, key := range request.LiveKeys {
			found := false
			for _, instance := range state.Instances {
				if instance.LiveKey == key {
					add(instance, c.managed[instance.ReadyFile])
					found = true
					break
				}
			}
			if found {
				continue
			}
			for _, managed := range c.managed {
				if managed.liveKey == key {
					add(InstanceState{}, managed)
					found = true
					break
				}
			}
			if !found {
				return nil, fmt.Errorf("no running instance for live key %q", key)
			}
		}
		for _, id := range request.Instances {
			found := false
			for _, instance := range state.Instances {
				if instance.Instance == id {
					add(instance, c.managed[instance.ReadyFile])
					found = true
					break
				}
			}
			if found {
				continue
			}
			for _, managed := range c.managed {
				if managed.instance == id {
					add(InstanceState{}, managed)
					found = true
					break
				}
			}
			if !found {
				return nil, fmt.Errorf("no running instance for instance %q", id)
			}
		}
	}
	ordered := make([]stopTarget, 0, len(targets))
	for _, target := range targets {
		ordered = append(ordered, target)
	}
	sort.Slice(ordered, func(left, right int) bool {
		if ordered[left].issue != ordered[right].issue {
			return ordered[left].issue < ordered[right].issue
		}
		if ordered[left].step != ordered[right].step {
			return ordered[left].step < ordered[right].step
		}
		return ordered[left].instance < ordered[right].instance
	})
	return ordered, nil
}

func (c *Controller) stopOne(target stopTarget, force bool) StopResult {
	result := StopResult{
		LiveKey: target.liveKey, Issue: target.issue, Step: target.step,
		Instance: target.instance, PID: target.pid, Ready: target.readyFile,
	}
	fail := func(outcome, message string) StopResult {
		result.Outcome = outcome
		result.Message = message
		_ = c.registry.Append(target.leaf, c.controlRow(target, "stop-failed", outcome, message))
		return result
	}
	if target.readyFile == "" && target.pid == 0 {
		return fail("not-found", "no readyFile or supervisor pid recorded for this instance")
	}
	ready, err := readReady(target.readyFile)
	if err != nil {
		// A child Eland just started may still be before readiness. Its pid is
		// known, so a stop can still reach it; the ready file is not required.
		if target.pid > 0 && klipspringerProcess(target.pid) {
			ready = readyDocument{PID: target.pid}
		} else {
			return fail("not-found", "ready file is unreadable: "+err.Error())
		}
	}
	target.pid = ready.PID
	result.PID = ready.PID
	if ready.PID <= 0 {
		return fail("not-found", "ready file names no supervisor pid")
	}
	if !klipspringerProcess(ready.PID) {
		return fail("refused", fmt.Sprintf("pid %d is not a running Klipspringer process", ready.PID))
	}
	c.monitor.Suppress(target.readyFile, time.Now().Add(c.stopTimeout+5*time.Second))
	if err := c.registry.Append(target.leaf, c.controlRow(target, "stop-issued", "issued",
		fmt.Sprintf("Stopping Klipspringer for issue %s at %s (pid %d)", target.issue, target.step, ready.PID))); err != nil {
		c.logger.Printf("eland: append @interventions stop for %s: %v", target.leaf, err)
	}
	outcome, detail := c.signalAndWait(ready.PID, force)
	result.Outcome = outcome
	result.Message = detail
	switch outcome {
	case "stopped", "forced":
		_ = c.registry.Append(target.leaf, c.controlRow(target, "stop-succeeded", outcome,
			fmt.Sprintf("Stopped Klipspringer for issue %s at %s (pid %d, %s)", target.issue, target.step, ready.PID, outcome)))
	case "timeout", "error", "refused":
		_ = c.registry.Append(target.leaf, c.controlRow(target, "stop-failed", outcome,
			fmt.Sprintf("Could not stop Klipspringer for issue %s at %s (pid %d): %s", target.issue, target.step, ready.PID, detail)))
	}
	return result
}

func (c *Controller) controlRow(target stopTarget, action, outcome, message string) InterventionRow {
	return InterventionRow{
		V: 1, TS: formatInstant(time.Now()),
		Issue: target.issue, Run: c.run, Host: c.host,
		Step: target.step, Instance: target.instance, Agent: target.agent,
		Action: action, Outcome: outcome, Message: message,
		TargetRun: target.targetRun, TargetHost: target.targetHost, TargetPID: target.pid,
		TargetSessionID: target.sessionID, ReadyFile: target.readyFile, Source: "mcp",
	}
}

func (c *Controller) signalAndWait(pid int, force bool) (string, string) {
	if err := syscall.Kill(pid, syscall.SIGINT); err != nil {
		return "error", err.Error()
	}
	deadline := time.Now().Add(c.stopTimeout)
	for time.Now().Before(deadline) {
		if !processRunning(pid) {
			return "stopped", ""
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !force {
		return "timeout", fmt.Sprintf("pid %d is still running after %s", pid, c.stopTimeout)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		return "error", err.Error()
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !processRunning(pid) {
			return "forced", ""
		}
		time.Sleep(100 * time.Millisecond)
	}
	return "timeout", fmt.Sprintf("pid %d survived SIGKILL", pid)
}

func (c *Controller) stopChild(managed *managedInstance, force bool) {
	if managed == nil || managed.pid <= 0 {
		return
	}
	_, _ = c.signalAndWait(managed.pid, force)
}

func (c *Controller) failed(managed *managedInstance, reason string) {
	message := fmt.Sprintf("Failed to start Klipspringer for issue %s at %s: %s", managed.issueRef, managed.step, reason)
	_ = c.registry.Append(managed.leaf, InterventionRow{
		V: 1, TS: formatInstant(time.Now()),
		Issue: managed.issueRef, Run: c.run, Host: c.host,
		Step: managed.step, Action: "start-failed", Outcome: "failed",
		Message: message, Reason: reason, TargetRun: managed.targetRun, TargetHost: managed.targetHost,
		TargetPID: managed.pid, ReadyFile: managed.readyFile, Source: "mcp",
	})
	c.mu.Lock()
	if current := c.managed[managed.readyFile]; current == managed {
		delete(c.managed, managed.readyFile)
	}
	c.mu.Unlock()
}

func (c *Controller) wait(managed *managedInstance) {
	err := managed.command.Wait()
	c.mu.Lock()
	managed.exitErr = err
	close(managed.done)
	c.mu.Unlock()
}

func (c *Controller) exitReason(managed *managedInstance, prefix string) string {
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

func (m *managedInstance) running() bool {
	select {
	case <-m.done:
		return false
	default:
		return processRunning(m.pid)
	}
}

func stringOption(options map[string]json.RawMessage, name string) (string, bool) {
	raw, present := options[name]
	if !present {
		return "", false
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return "", false
	}
	return value, true
}

func cleanAbsolute(value, name string) (string, error) {
	if !filepath.IsAbs(value) || filepath.Clean(value) != value {
		return "", fmt.Errorf("%s %q must be a clean absolute path", name, value)
	}
	return value, nil
}

func readReady(path string) (readyDocument, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return readyDocument{}, err
	}
	if len(body) > readyBytes {
		return readyDocument{}, fmt.Errorf("ready file is too large")
	}
	var ready readyDocument
	if err := json.Unmarshal(body, &ready); err != nil {
		return readyDocument{}, err
	}
	if ready.URL == "" || ready.SessionID == "" || ready.PID <= 0 {
		return readyDocument{}, fmt.Errorf("ready file has no url, sessionID and pid")
	}
	return ready, nil
}

func readTail(path string, limit int64) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return ""
	}
	start := info.Size() - limit
	if start < 0 {
		start = 0
	}
	if _, err := file.Seek(start, io.SeekStart); err != nil {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(file, limit))
	if err != nil {
		return ""
	}
	return string(body)
}

func klipspringerProcess(pid int) bool {
	body, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return false
	}
	args := strings.Split(strings.TrimRight(string(body), "\x00"), "\x00")
	binary, run := false, false
	for _, arg := range args {
		if strings.EqualFold(filepath.Base(arg), "klipspringer") {
			binary = true
		}
		if arg == "run" {
			run = true
		}
	}
	return binary && run
}

func processRunning(pid int) bool {
	body, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	text := string(body)
	end := strings.LastIndex(text, ")")
	if end < 0 {
		return false
	}
	fields := strings.Fields(text[end+1:])
	return len(fields) > 0 && fields[0] != "Z"
}
