// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// PauseRequest selects the Klipspringer steps to pause or resume.
type PauseRequest struct {
	LiveKeys  []string `json:"live_keys,omitempty"`
	Instances []string `json:"instances,omitempty"`
	All       bool     `json:"all,omitempty"`
}

// PauseResult is one Klipspringer target's pause/resume outcome.
type PauseResult struct {
	LiveKey  string `json:"liveKey,omitempty"`
	Issue    string `json:"issue,omitempty"`
	Step     string `json:"step,omitempty"`
	Instance string `json:"instance,omitempty"`
	PID      int    `json:"pid,omitempty"`
	Ready    string `json:"readyFile,omitempty"`
	Outcome  string `json:"outcome"`
	Message  string `json:"message,omitempty"`
}

// StepPauser holds or releases the Klipspringer step its ready file names.
type StepPauser interface {
	SetPaused(ctx context.Context, readyFile string, paused bool) (outcome, message string, err error)
}

// HartebeestPauser runs `hartebeest pause|resume --ready-file <path>`. Hartebeest
// owns Klipspringer and calls the Blesbok liveness control.
type HartebeestPauser struct {
	Binary  string
	Timeout time.Duration
}

// SetPaused runs the matching Hartebeest control command and never invents an
// outcome the wrapper did not report.
func (p HartebeestPauser) SetPaused(ctx context.Context, readyFile string, paused bool) (string, string, error) {
	action, outcome := "resume", "resumed"
	if paused {
		action, outcome = "pause", "paused"
	}
	if strings.TrimSpace(readyFile) == "" {
		return "not-found", "no readyFile recorded for this instance", nil
	}
	if !filepath.IsAbs(readyFile) || filepath.Clean(readyFile) != readyFile {
		return "not-found", fmt.Sprintf("readyFile %q is not a clean absolute path", readyFile), nil
	}
	binary := p.Binary
	if strings.TrimSpace(binary) == "" {
		binary = "hartebeest"
	}
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	commandCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	output, err := exec.CommandContext(commandCtx, binary, action, "--ready-file", readyFile).CombinedOutput()
	if err != nil {
		detail := strings.TrimSpace(string(output))
		if detail == "" {
			detail = err.Error()
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return "refused", bounded(detail, commandDetail), nil
		}
		return "error", bounded(detail, commandDetail), nil
	}
	return outcome, bounded(string(output), commandDetail), nil
}

// SetPaused pauses or resumes selected Klipspringer steps and records the
// intervention on each issue leaf.
func (c *Controller) SetPaused(ctx context.Context, request PauseRequest, paused bool) ([]PauseResult, error) {
	if request.All && (len(request.LiveKeys) > 0 || len(request.Instances) > 0) {
		return nil, fmt.Errorf("pause_instances/resume_instances takes either all or explicit targets, not both")
	}
	if !request.All && len(request.LiveKeys) == 0 && len(request.Instances) == 0 {
		return nil, fmt.Errorf("pause_instances/resume_instances needs live_keys, instances, or all")
	}
	targets, err := c.stopTargets(StopRequest{LiveKeys: request.LiveKeys, Instances: request.Instances, All: request.All})
	if err != nil {
		return nil, err
	}
	results := make([]PauseResult, 0, len(targets))
	for _, target := range targets {
		if ctx.Err() != nil {
			return results, ctx.Err()
		}
		results = append(results, c.pauseOne(ctx, target, paused))
	}
	return results, nil
}

func (c *Controller) pauseOne(ctx context.Context, target stopTarget, paused bool) PauseResult {
	action, success, verb, successVerb := "resume", "resumed", "Resume", "Resumed"
	if paused {
		action, success, verb, successVerb = "pause", "paused", "Pause", "Paused"
	}
	result := PauseResult{
		LiveKey: target.liveKey, Issue: target.issue, Step: target.step,
		Instance: target.instance, PID: target.pid, Ready: target.readyFile,
	}
	fail := func(outcome, message string) PauseResult {
		result.Outcome, result.Message = outcome, message
		_ = c.registry.Append(target.leaf, c.controlRow(target, action+"-failed", outcome,
			fmt.Sprintf("Could not %s Klipspringer for issue %s at %s (pid %d): %s", action, target.issue, target.step, target.pid, message)))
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
	if c.pauser == nil {
		return fail("error", "no step pauser configured")
	}
	if err := c.registry.Append(target.leaf, c.controlRow(target, action+"-issued", "issued",
		fmt.Sprintf("%s the step for issue %s at %s (pid %d)", verb, target.issue, target.step, ready.PID))); err != nil {
		c.logger.Printf("eland: append @interventions %s for %s: %v", action, target.leaf, err)
	}
	processOutcome, message, pauseErr := c.pauser.SetPaused(ctx, target.readyFile, paused)
	if pauseErr != nil {
		processOutcome, message = "error", pauseErr.Error()
	}
	result.Outcome, result.Message = processOutcome, message
	if processOutcome == success {
		_ = c.registry.Append(target.leaf, c.controlRow(target, action+"-succeeded", success,
			fmt.Sprintf("%s Klipspringer for issue %s at %s (pid %d)", successVerb, target.issue, target.step, target.pid)))
	} else {
		_ = c.registry.Append(target.leaf, c.controlRow(target, action+"-failed", processOutcome,
			fmt.Sprintf("Could not %s Klipspringer for issue %s at %s (pid %d): %s", action, target.issue, target.step, target.pid, message)))
	}
	return result
}
