// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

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
	"sort"
	"strconv"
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
	// ProcessOutcome preserves the signal result when the overall outcome is a
	// lease problem (lease-release-timeout, ...).
	ProcessOutcome string           `json:"processOutcome,omitempty"`
	Message        string           `json:"message,omitempty"`
	Lease          *LeaseStopResult `json:"lease,omitempty"`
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
	monitor       *Monitor
	registry      Registry
	stopTimeout   time.Duration
	logger        *log.Logger
	host          string
	run           string
	leases        LeaseInspector
	stopper       StepStopper
	pauser        StepPauser
	status        InstanceStatusReporter
	procRoot      string
	signalProcess func(int, syscall.Signal) error
}

// NewController returns the Klipspringer view for one monitor and registry.
func NewController(monitor *Monitor, registry Registry, host, run string, stopTimeout time.Duration, logger *log.Logger) *Controller {
	if logger == nil {
		logger = log.Default()
	}
	return &Controller{
		monitor: monitor, registry: registry, stopTimeout: stopTimeout,
		logger: logger, host: host, run: run,
		procRoot: "/proc", signalProcess: syscall.Kill,
	}
}

// SetLeaseInspector attaches the store that answers whether a stopped
// Klipspringer step's route still holds a lease.
func (c *Controller) SetLeaseInspector(inspector LeaseInspector) {
	c.leases = inspector
}

// SetStepStopper attaches the operation that stops a Klipspringer step.
func (c *Controller) SetStepStopper(stopper StepStopper) {
	c.stopper = stopper
}

// SetStepPauser attaches the operation that pauses or resumes a Klipspringer step.
func (c *Controller) SetStepPauser(pauser StepPauser) {
	c.pauser = pauser
}

// SetStatusReporter attaches the collector that reads component status through
// Hartebeest for each live instance.
func (c *Controller) SetStatusReporter(reporter InstanceStatusReporter) {
	c.status = reporter
}

// StepStopper stops the Klipspringer step a ready file names. The production
// implementation invokes Hartebeest, which owns Klipspringer and verifies the
// process before signalling; tests substitute a recorder.
type StepStopper interface {
	Stop(ctx context.Context, readyFile string, force bool) (outcome, message string, err error)
}

// HartebeestStopper runs `hartebeest stop --ready-file <path> [--force]` and
// reads the outcome Hartebeest reports. Eland names Hartebeest only; the run,
// the Klipspringer binary and the process check are Hartebeest's.
type HartebeestStopper struct {
	Binary  string
	Timeout time.Duration
}

type stopReport struct {
	Outcome string `json:"outcome"`
	Message string `json:"message"`
}

// Stop performs one stop and never invents an outcome the wrapper did not report.
func (s HartebeestStopper) Stop(ctx context.Context, readyFile string, force bool) (string, string, error) {
	if strings.TrimSpace(readyFile) == "" {
		return "not-found", "no readyFile recorded for this instance", nil
	}
	if !filepath.IsAbs(readyFile) || filepath.Clean(readyFile) != readyFile {
		return "not-found", fmt.Sprintf("readyFile %q is not a clean absolute path", readyFile), nil
	}
	binary := s.Binary
	if strings.TrimSpace(binary) == "" {
		binary = "hartebeest"
	}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	arguments := []string{"stop", "--ready-file", readyFile, "--timeout", timeout.String()}
	if force {
		arguments = append(arguments, "--force")
	}
	commandCtx, cancel := context.WithTimeout(ctx, timeout+15*time.Second)
	defer cancel()
	output, err := exec.CommandContext(commandCtx, binary, arguments...).Output()
	if err != nil {
		detail := err.Error()
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			detail = strings.TrimSpace(string(exitErr.Stderr))
		}
		return "error", detail, nil
	}
	var report stopReport
	if err := json.Unmarshal(bytes.TrimSpace(output), &report); err != nil {
		return "error", fmt.Sprintf("hartebeest stop answered with %q", strings.TrimSpace(string(output))), nil
	}
	if report.Outcome == "" {
		return "error", "hartebeest stop named no outcome", nil
	}
	return report.Outcome, report.Message, nil
}

// State enriches the monitor's instances with the supervisor pid from each ready
// file and, when a status reporter is attached and a context is supplied, the
// live Hartebeest/Klipspringer/Blesbok status. The agent pid and the Klipspringer
// supervisor pid are different facts.
func (c *Controller) State(contexts ...context.Context) StateSnapshot {
	snapshot := c.monitor.Snapshot()
	var ctx context.Context
	if len(contexts) > 0 {
		ctx = contexts[0]
	}
	for index := range snapshot.Instances {
		instance := &snapshot.Instances[index]
		if instance.ReadyFile == "" {
			continue
		}
		if ready, err := readReady(instance.ReadyFile); err == nil {
			instance.SupervisorPID = ready.PID
		}
		if control, found := readLatestControl(instance.Leaf, instance.Instance); found {
			instance.ControlState = control.State
			instance.ControlPendingOn = append([]string(nil), control.PendingOn...)
		}
		if ctx == nil || c.status == nil {
			continue
		}
		report, err := c.status.Status(ctx, instance.ReadyFile)
		if err != nil {
			instance.StatusError = bounded(err.Error(), commandDetail)
			continue
		}
		mergeReportedStatus(instance, report)
	}
	return snapshot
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
		results = append(results, c.stopOne(ctx, target, request.Force))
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
	stateDir   string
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
			stateDir: instance.StateDir,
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

func (c *Controller) stopOne(ctx context.Context, target stopTarget, force bool) StopResult {
	result := StopResult{
		LiveKey: target.liveKey, Issue: target.issue, Step: target.step,
		Instance: target.instance, PID: target.pid, Ready: target.readyFile,
	}
	snapshot, _ := readLeaseSnapshotFile(target.stateDir)
	processOutcome, message := "", ""
	setFailure := func(outcome, detail string) {
		processOutcome, message = outcome, detail
	}
	switch {
	case target.readyFile == "":
		setFailure("not-found", "no readyFile recorded for this instance")
	default:
		ready, err := readReady(target.readyFile)
		if err != nil {
			setFailure("not-found", "ready file is unreadable: "+err.Error())
			break
		}
		target.pid = ready.PID
		result.PID = ready.PID
		switch {
		case ready.PID <= 0:
			setFailure("not-found", "ready file names no supervisor pid")
		case c.stopper == nil:
			setFailure("error", "no step stopper configured")
		default:
			if err := c.registry.Append(target.leaf, c.controlRow(target, "stop-issued", "issued",
				fmt.Sprintf("Stopping the step for issue %s at %s (pid %d)", target.issue, target.step, ready.PID))); err != nil {
				c.logger.Printf("eland: append @interventions stop for %s: %v", target.leaf, err)
			}
			var stopErr error
			processOutcome, message, stopErr = c.stopper.Stop(ctx, target.readyFile, force)
			if stopErr != nil {
				processOutcome, message = "error", stopErr.Error()
			}
			// A refusal never touched the process; leaving it suppressed would
			// hide a step Eland did not stop from the monitor for the window.
			if processOutcome != "refused" && processOutcome != "not-found" && processOutcome != "error" {
				c.monitor.Suppress(target.readyFile, time.Now().Add(c.stopTimeout+5*time.Second))
			}
		}
	}
	lease := verifyStopLease(ctx, c.leases, snapshot, processOutcome)
	result.Lease = lease
	result.ProcessOutcome = processOutcome
	result.Outcome, result.Message = applyLeaseResult(processOutcome, message, lease)
	if result.Outcome == processOutcome {
		result.ProcessOutcome = ""
	}
	switch processOutcome {
	case "stopped", "forced":
		_ = c.registry.Append(target.leaf, c.controlRow(target, "stop-succeeded", processOutcome,
			fmt.Sprintf("Stopped Klipspringer for issue %s at %s (pid %d, %s)", target.issue, target.step, target.pid, processOutcome)))
	case "timeout", "error", "refused", "not-found":
		_ = c.registry.Append(target.leaf, c.controlRow(target, "stop-failed", processOutcome,
			fmt.Sprintf("Could not stop Klipspringer for issue %s at %s (pid %d): %s", target.issue, target.step, target.pid, message)))
	}
	if lease != nil {
		_ = c.registry.Append(target.leaf, c.controlRow(target, leaseAction(lease.Outcome), lease.Outcome, leaseMessage(lease)))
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

// processIdentity is the Linux identity (PID + start ticks + boot id) of one
// managed process. A recycled PID that now names a replacement process does not
// match it and is never signalled.
type processIdentity struct {
	PID        int
	StartTicks uint64
	BootID     string
}

func readProcessIdentity(pid int) (processIdentity, error) {
	return readProcessIdentityFrom("/proc", pid)
}

func readProcessIdentityFrom(procRoot string, pid int) (processIdentity, error) {
	if strings.TrimSpace(procRoot) == "" {
		procRoot = "/proc"
	}
	if pid <= 0 {
		return processIdentity{}, fmt.Errorf("pid %d is not a process", pid)
	}
	data, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return processIdentity{}, err
	}
	text := string(data)
	end := strings.LastIndexByte(text, ')')
	if end < 0 {
		return processIdentity{}, fmt.Errorf("malformed stat for pid %d", pid)
	}
	fields := strings.Fields(text[end+1:])
	if len(fields) < 20 {
		return processIdentity{}, fmt.Errorf("short stat for pid %d", pid)
	}
	ticks, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return processIdentity{}, fmt.Errorf("non-numeric start ticks for pid %d", pid)
	}
	boot, err := os.ReadFile(filepath.Join(procRoot, "sys", "kernel", "random", "boot_id"))
	if err != nil || strings.TrimSpace(string(boot)) == "" {
		return processIdentity{}, fmt.Errorf("read boot id: %v", err)
	}
	return processIdentity{PID: pid, StartTicks: ticks, BootID: strings.TrimSpace(string(boot))}, nil
}

func (p processIdentity) matches() bool {
	return p.matchesAt("/proc")
}

func (p processIdentity) matchesAt(procRoot string) bool {
	if p.PID <= 0 || p.StartTicks == 0 || strings.TrimSpace(p.BootID) == "" {
		return false
	}
	if strings.TrimSpace(procRoot) == "" {
		procRoot = "/proc"
	}
	current, err := readProcessIdentityFrom(procRoot, p.PID)
	if err != nil || current.StartTicks != p.StartTicks || current.BootID != p.BootID {
		return false
	}
	data, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(p.PID), "stat"))
	if err != nil {
		return false
	}
	text := string(data)
	end := strings.LastIndexByte(text, ')')
	if end < 0 || end+2 >= len(text) {
		return false
	}
	switch text[end+2] {
	case 'Z', 'X', 'x':
		return false
	}
	return true
}

// signalProcessAndWait signals only a process that still matches the recorded
// identity. If the recorded process exited and its PID was reused, the
// replacement is left untouched and the outcome is reported as stopped.
func signalProcessAndWait(identity processIdentity, timeout time.Duration, force bool) (string, string) {
	if !identity.matches() {
		return "refused", fmt.Sprintf("pid %d is not the recorded process", identity.PID)
	}
	if err := syscall.Kill(identity.PID, syscall.SIGINT); err != nil {
		return "error", err.Error()
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !identity.matches() {
			return "stopped", ""
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !force {
		return "timeout", fmt.Sprintf("pid %d is still running after %s", identity.PID, timeout)
	}
	if !identity.matches() {
		return "stopped", ""
	}
	if err := syscall.Kill(identity.PID, syscall.SIGKILL); err != nil {
		return "error", err.Error()
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !identity.matches() {
			return "forced", ""
		}
		time.Sleep(100 * time.Millisecond)
	}
	return "timeout", fmt.Sprintf("pid %d survived SIGKILL", identity.PID)
}
