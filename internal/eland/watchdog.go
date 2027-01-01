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
	"strings"
	"time"
)

// WatchdogRequest is one hard-threshold escalation from the monitor: stop the
// live step and park the route ticket with a structured suspension reason.
type WatchdogRequest struct {
	Session            SessionRow
	StateDir           string
	Reason             string
	Detail             string
	Idle               time.Duration
	LastProgressAt     string
	ProgressSeq        uint64
	LastProgressKind   string
	LastProgressDetail string
	OpenTool           string
	OpenToolAgeMs      int64
	TimeoutAt          string
}

// WatchdogResult reports how one escalation ended.
type WatchdogResult struct {
	Ticket  uint64
	Outcome string
	Message string
	Stopped bool
}

// Watchdog is the hard-enforcement seam used by the monitor. Deadline answers
// the active ticket's route maxDuration boundary; Enforce performs the stop and
// queue suspension. Production uses QueueWatchdog; tests inject a recorder.
type Watchdog interface {
	Deadline(session SessionRow) (time.Time, bool)
	Enforce(ctx context.Context, request WatchdogRequest) (WatchdogResult, error)
}

// QueueWatchdog writes a structured watchdog marker for Hartebeest, stops the
// live Klipspringer step, and suspends the queue ticket. The marker guarantees
// Hartebeest records the same idle-timeout/max-duration reason instead of
// collapsing it into a generic failure when the stopped child exits.
type QueueWatchdog struct {
	queue   *LaunchQueue
	stopper StepStopper
	now     func() time.Time
	logger  *log.Logger
}

// NewQueueWatchdog builds the production watchdog for one launch queue.
func NewQueueWatchdog(queue *LaunchQueue, stopper StepStopper, now func() time.Time, logger *log.Logger) *QueueWatchdog {
	if now == nil {
		now = time.Now
	}
	if logger == nil {
		logger = log.Default()
	}
	return &QueueWatchdog{queue: queue, stopper: stopper, now: now, logger: logger}
}

// Deadline returns the active ticket's StartedAt+MaxDuration deadline.
func (w *QueueWatchdog) Deadline(session SessionRow) (time.Time, bool) {
	if w == nil || w.queue == nil {
		return time.Time{}, false
	}
	entry, ok := w.queue.ActiveEntryForIssue(session.Issue)
	if !ok {
		return time.Time{}, false
	}
	return LaunchDeadline(entry)
}

// Enforce writes the marker, stops the live step, and suspends the ticket.
func (w *QueueWatchdog) Enforce(ctx context.Context, request WatchdogRequest) (WatchdogResult, error) {
	result := WatchdogResult{Outcome: "error"}
	if w == nil || w.queue == nil || w.stopper == nil {
		return result, fmt.Errorf("watchdog is not configured")
	}
	if err := writeWatchdogMarker(request); err != nil && w.logger != nil {
		w.logger.Printf("eland: watchdog marker for %s: %v", request.Session.Instance, err)
	}
	outcome, message, err := w.stopper.Stop(ctx, request.Session.ReadyFile, false)
	result.Outcome, result.Message = outcome, message
	if err != nil {
		return result, err
	}
	if outcome != "stopped" && outcome != "forced" {
		return result, fmt.Errorf("watchdog stop outcome %s: %s", outcome, message)
	}
	result.Stopped = true
	ticket, ok := w.queue.SuspendWatchdog(request.Session.Issue, request.Session.Step, request.Reason, request.Detail, w.now())
	if !ok {
		return result, fmt.Errorf("watchdog could not suspend an active ticket for %s", request.Session.Issue)
	}
	result.Ticket = ticket
	return result, nil
}

// writeWatchdogMarker writes <stateDir>/watchdog.json atomically. Hartebeest's
// progress tracker and liveness declaration read it and return its reason as a
// structured timeout stop.
func writeWatchdogMarker(request WatchdogRequest) error {
	stateDir := strings.TrimSpace(request.StateDir)
	if stateDir == "" {
		return nil
	}
	if !filepath.IsAbs(stateDir) || filepath.Clean(stateDir) != stateDir {
		return fmt.Errorf("watchdog state directory %q must be clean and absolute", stateDir)
	}
	marker := map[string]any{
		"v": 1, "ts": formatInstant(time.Now()),
		"instance": request.Session.Instance, "step": request.Session.Step,
		"reason": request.Reason, "detail": request.Detail,
	}
	encoded, err := json.Marshal(marker)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(stateDir, ".watchdog-*.tmp")
	if err != nil {
		return err
	}
	name := temporary.Name()
	if _, err := temporary.Write(append(encoded, '\n')); err != nil {
		temporary.Close()
		_ = os.Remove(name)
		return err
	}
	if err := temporary.Chmod(0o600); err != nil {
		temporary.Close()
		_ = os.Remove(name)
		return err
	}
	if err := temporary.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, filepath.Join(stateDir, "watchdog.json")); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
