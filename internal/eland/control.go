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
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

const (
	readyBytes   = 1 << 20
	logTailBytes = 4 << 10
)

// StopRequest selects the Klipspringer steps to stop.
type StopRequest struct {
	LiveKeys  []string `json:"live_keys,omitempty"`
	Instances []string `json:"instances,omitempty"`
	All       bool     `json:"all,omitempty"`
	Force     bool     `json:"force,omitempty"`
}

// StopResult is one Klipspringer target's outcome.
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
}

type readyDocument struct {
	URL       string `json:"url"`
	SessionID string `json:"sessionID"`
	PID       int    `json:"pid"`
	RunDir    string `json:"runDir"`
	Run       string `json:"run"`
}

// Controller exposes the Klipspringer _live view and the step stop operation.
// Hartebeest owns starting and resuming runs; Eland does not launch Klipspringer.
type Controller struct {
	monitor     *Monitor
	registry    Registry
	stopTimeout time.Duration
	logger      *log.Logger
	host        string
	run         string
}

// NewController returns the Klipspringer view for one monitor and registry.
func NewController(monitor *Monitor, registry Registry, host, run string, stopTimeout time.Duration, logger *log.Logger) *Controller {
	if logger == nil {
		logger = log.Default()
	}
	return &Controller{
		monitor: monitor, registry: registry, stopTimeout: stopTimeout,
		logger: logger, host: host, run: run,
	}
}

// State enriches the monitor's instances with the supervisor pid from each ready
// file. The agent pid and the Klipspringer supervisor pid are different facts.
func (c *Controller) State() StateSnapshot {
	snapshot := c.monitor.Snapshot()
	for index := range snapshot.Instances {
		instance := &snapshot.Instances[index]
		if instance.ReadyFile == "" {
			continue
		}
		if ready, err := readReady(instance.ReadyFile); err == nil {
			instance.SupervisorPID = ready.PID
		}
	}
	return snapshot
}

// Instances is the lightweight running Klipspringer list.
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
			Ready: instance.ReadyFile,
		})
	}
	return instances
}

// Stop stops selected Klipspringer steps. Hartebeest still owns the route; a
// stopped step is recorded there as a stopped step.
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
	targets := map[string]stopTarget{}
	add := func(instance InstanceState) {
		key := instance.ReadyFile
		if key == "" {
			key = instance.LiveKey + "\x00" + instance.Instance
		}
		if _, exists := targets[key]; exists {
			return
		}
		targets[key] = stopTarget{
			leaf: instance.Leaf, issue: instance.Issue, step: instance.Step,
			instance: instance.Instance, agent: instance.Agent, liveKey: instance.LiveKey,
			readyFile: instance.ReadyFile, pid: instance.TargetPID,
			targetRun: instance.TargetRun, targetHost: instance.TargetHost,
		}
	}
	if request.All {
		for _, instance := range state.Instances {
			add(instance)
		}
	} else {
		for _, key := range request.LiveKeys {
			found := false
			for _, instance := range state.Instances {
				if instance.LiveKey == key {
					add(instance)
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
					add(instance)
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
	if target.readyFile == "" {
		return fail("not-found", "no readyFile recorded for this instance")
	}
	ready, err := readReady(target.readyFile)
	if err != nil {
		return fail("not-found", "ready file is unreadable: "+err.Error())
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
	outcome, detail := signalProcessAndWait(ready.PID, c.stopTimeout, force)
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

func signalProcessAndWait(pid int, timeout time.Duration, force bool) (string, string) {
	if err := syscall.Kill(pid, syscall.SIGINT); err != nil {
		return "error", err.Error()
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !processRunning(pid) {
			return "stopped", ""
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !force {
		return "timeout", fmt.Sprintf("pid %d is still running after %s", pid, timeout)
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
