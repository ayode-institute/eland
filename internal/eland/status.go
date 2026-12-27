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
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ReportedProcess is one Klipspringer child process and its observed liveness.
type ReportedProcess struct {
	PID      int   `json:"pid"`
	Alive    bool  `json:"alive"`
	RSSBytes int64 `json:"rssBytes,omitempty"`
	CPUTicks int64 `json:"cpuTicks,omitempty"`
}

// ReportedAgentStatus is Blesbok's control-authenticated liveness snapshot.
type ReportedAgentStatus struct {
	V              int       `json:"v"`
	TS             string    `json:"ts"`
	State          string    `json:"state"`
	Verdict        string    `json:"verdict"`
	Alive          bool      `json:"alive"`
	Paused         bool      `json:"paused"`
	ActiveRequests int       `json:"activeRequests"`
	PID            int       `json:"pid,omitempty"`
	SessionID      string    `json:"sessionId,omitempty"`
	ProgressSeq    uint64    `json:"progressSeq"`
	LastProgressAt string    `json:"lastProgressAt"`
	IdleMs         int64     `json:"idleMs"`
	LogFailures    int64     `json:"logFailures,omitempty"`
	Model          *ModelRef `json:"model,omitempty"`
}

// ReportedActiveToolCall is one unclosed tool lifecycle call reported by
// Klipspringer status.
type ReportedActiveToolCall struct {
	CallID string `json:"callId"`
	Tool   string `json:"tool,omitempty"`
	Phase  string `json:"phase"`
	TS     string `json:"ts,omitempty"`
}

// ReportedKlipspringerStatus is what `klipspringer status --ready-file` prints.
type ReportedKlipspringerStatus struct {
	ReadyFile       string                     `json:"readyFile"`
	PID             int                        `json:"pid"`
	SessionID       string                     `json:"sessionID"`
	RunDir          string                     `json:"runDir,omitempty"`
	Model           string                     `json:"model,omitempty"`
	Alive           bool                       `json:"alive"`
	Paused          bool                       `json:"paused"`
	PauseState      string                     `json:"pauseState,omitempty"`
	PausePendingOn  []string                   `json:"pausePendingOn,omitempty"`
	Processes       map[string]ReportedProcess `json:"processes,omitempty"`
	ToolsPath       string                     `json:"toolsPath,omitempty"`
	ToolsError      string                     `json:"toolsError,omitempty"`
	ActiveToolCalls []ReportedActiveToolCall   `json:"activeToolCalls,omitempty"`
	Agent           *ReportedAgentStatus       `json:"agent,omitempty"`
	AgentError      string                     `json:"agentError,omitempty"`
}

// ReportedInstanceStatus is what `hartebeest status --ready-file --json` prints.
type ReportedInstanceStatus struct {
	ReadyFile         string                      `json:"readyFile"`
	StepID            string                      `json:"stepId"`
	RunDir            string                      `json:"runDir"`
	State             string                      `json:"state,omitempty"`
	Agent             string                      `json:"agent,omitempty"`
	Outcome           string                      `json:"outcome,omitempty"`
	Reason            string                      `json:"reason,omitempty"`
	Klipspringer      *ReportedKlipspringerStatus `json:"klipspringer,omitempty"`
	KlipspringerError string                      `json:"klipspringerError,omitempty"`
}

// InstanceStatusReporter collects one live instance's status through the
// component that owns it. Eland reaches Klipspringer only through Hartebeest.
type InstanceStatusReporter interface {
	Status(ctx context.Context, readyFile string) (*ReportedInstanceStatus, error)
}

// HartebeestStatusReporter runs `hartebeest status --ready-file <path> --json`.
type HartebeestStatusReporter struct {
	Binary  string
	Timeout time.Duration
}

// Status collects one instance's Hartebeest/Klipspringer/Blesbok status.
func (r HartebeestStatusReporter) Status(ctx context.Context, readyFile string) (*ReportedInstanceStatus, error) {
	if strings.TrimSpace(readyFile) == "" {
		return nil, errors.New("no readyFile recorded for this instance")
	}
	if !filepath.IsAbs(readyFile) || filepath.Clean(readyFile) != readyFile {
		return nil, fmt.Errorf("readyFile %q is not a clean absolute path", readyFile)
	}
	binary := r.Binary
	if strings.TrimSpace(binary) == "" {
		binary = "hartebeest"
	}
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	commandCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	output, err := exec.CommandContext(commandCtx, binary, "status", "--ready-file", readyFile, "--json").Output()
	if err != nil {
		detail := err.Error()
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			detail = strings.TrimSpace(string(exitErr.Stderr))
		}
		return nil, fmt.Errorf("hartebeest status failed: %s", bounded(detail, commandDetail))
	}
	var report ReportedInstanceStatus
	if err := json.Unmarshal(bytes.TrimSpace(output), &report); err != nil {
		return nil, fmt.Errorf("hartebeest status answered with %q", bounded(string(output), commandDetail))
	}
	if report.ReadyFile == "" {
		report.ReadyFile = readyFile
	}
	return &report, nil
}

// mergeReportedStatus folds the fresh Hartebeest/Klipspringer/Blesbok status
// into the monitor snapshot. The component status is fresher than a 30s scan,
// so pause and liveness fields follow it while the monitor's supervision
// context remains the fallback when a field is absent.
func mergeReportedStatus(instance *InstanceState, report *ReportedInstanceStatus) {
	if instance == nil || report == nil {
		return
	}
	instance.Status = report
	if report.State != "" {
		instance.RouteState = report.State
	}
	if report.Outcome != "" {
		instance.RouteOutcome = report.Outcome
	}
	if report.Agent != "" && instance.Agent == "" {
		instance.Agent = report.Agent
	}
	if report.KlipspringerError != "" {
		instance.StatusError = report.KlipspringerError
	}
	klip := report.Klipspringer
	if klip == nil {
		return
	}
	if klip.PID > 0 {
		instance.SupervisorPID = klip.PID
	}
	if klip.SessionID != "" {
		instance.SessionID = klip.SessionID
	}
	if klip.Paused {
		instance.Paused = true
	}
	if klip.PauseState != "" {
		instance.PauseState = klip.PauseState
		instance.PausePendingOn = append([]string(nil), klip.PausePendingOn...)
	}
	if klip.AgentError != "" {
		instance.StatusError = klip.AgentError
	}
	if !klip.Alive {
		instance.Verdict = string(Dead)
	}
	agent := klip.Agent
	if agent == nil {
		if instance.Paused {
			instance.Verdict = string(Paused)
		}
		return
	}
	if agent.State != "" {
		instance.State = agent.State
	}
	if agent.Paused || agent.Verdict == "paused" {
		instance.Paused = true
	}
	if agent.TS != "" {
		instance.LivenessTS = agent.TS
	}
	if agent.LastProgressAt != "" {
		instance.LastProgress = agent.LastProgressAt
	}
	instance.IdleMs = agent.IdleMs
	if agent.SessionID != "" {
		instance.SessionID = agent.SessionID
	}
	if agent.Model != nil {
		value := *agent.Model
		instance.Model = &value
	}
	if !agent.Alive {
		instance.Verdict = string(Dead)
		return
	}
	switch agent.Verdict {
	case "working":
		instance.Verdict = string(Healthy)
	case "paused":
		instance.Verdict = string(Paused)
	case "stalled":
		instance.Verdict = string(Stalled)
	case "dead":
		instance.Verdict = string(Dead)
	}
}
