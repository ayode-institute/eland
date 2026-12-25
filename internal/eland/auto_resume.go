// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Auto-resume actions recorded on queue rows. They are admission actions, not
// machine states.
const (
	autoResumeAction          = "auto-resume"
	autoResumeExhaustedAction = "auto-resume-exhausted"
)

// failureInfrastructure is Hartebeest's journal classification for a stop the
// harness or infrastructure caused. It is not charged against the work budget;
// an absent failure class is work.
const failureInfrastructure = "infrastructure"

// hartebeestStop is the latest significant journal transition of one run. Only
// the fields needed to classify a stopped run are decoded.
type hartebeestStop struct {
	State   string `json:"state"`
	StepID  string `json:"stepId"`
	Outcome string `json:"outcome"`
	Failure string `json:"failure"`
}

// latestHartebeestStop reads the newest journal transition that ends or routes
// a visit. A completion or routing row after a stop means the run moved on, so
// an older stop is not current and the run is not auto-resumed from it.
func latestHartebeestStop(runDir string) (hartebeestStop, bool) {
	if strings.TrimSpace(runDir) == "" {
		return hartebeestStop{}, false
	}
	lines := tailLines(filepath.Join(runDir, "journal.jsonl"), recordWindow)
	for index := len(lines) - 1; index >= 0; index-- {
		var row hartebeestStop
		if json.Unmarshal([]byte(lines[index]), &row) != nil {
			continue
		}
		switch row.Outcome {
		case "stopped":
			return row, true
		case "completed", "routed":
			return hartebeestStop{}, false
		}
	}
	return hartebeestStop{}, false
}

// autoResumeDelay returns the wait before the next automatic resume after
// attempts have already been spent. It grows by four each time so a repeated
// failure cannot hammer the run: base, 4*base, 16*base.
func autoResumeDelay(base time.Duration, attempts int) time.Duration {
	delay := base
	for index := 0; index < attempts; index++ {
		if delay > 24*time.Hour/4 {
			return 24 * time.Hour
		}
		delay *= 4
	}
	return delay
}

// AutoResumeInfrastructure requeues suspended tickets whose run stopped for a
// transient infrastructure failure. It is the daemon-owned watchdog pass: it
// uses only the queue's own rows and Hartebeest's public journal failure class,
// never a client session. A ticket keeps a bounded per-state/step budget; when
// that budget is spent the ticket remains suspended and one action row records
// exhaustion for an operator. A work-caused failure, missing journal or an
// authoring ticket is left untouched.
func (q *LaunchQueue) AutoResumeInfrastructure(now time.Time, maxAttempts int, backoff time.Duration) []uint64 {
	if maxAttempts <= 0 {
		return nil
	}
	if backoff <= 0 {
		backoff = 15 * time.Second
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	tickets := make([]uint64, 0, len(q.entries))
	for ticket := range q.entries {
		tickets = append(tickets, ticket)
	}
	sort.Slice(tickets, func(i, j int) bool { return tickets[i] < tickets[j] })
	moved := make([]uint64, 0)
	for _, ticket := range tickets {
		entry, ok := q.entries[ticket]
		if !ok || entry.Status != LaunchStatusSuspended || entry.PID > 0 ||
			entry.Suspension == nil || entry.Suspension.Reason != SuspensionFailure {
			continue
		}
		if entry.Kind != LaunchKindRun && entry.Kind != LaunchKindRoute {
			continue
		}
		runDir := strings.TrimSpace(entry.RunDir)
		if runDir == "" {
			runDir = launchRunDir(entry.Kind, entry.Path)
		}
		stop, ok := latestHartebeestStop(runDir)
		if !ok || stop.Failure != failureInfrastructure {
			continue
		}
		if stop.State == "" && stop.StepID == "" {
			continue
		}
		anchor := stop.State + "/" + stop.StepID
		attempts := entry.AutoResumeAttempts
		if entry.AutoResumeAnchor != anchor {
			attempts = 0
		}
		if attempts >= maxAttempts {
			if entry.Action == autoResumeExhaustedAction {
				continue
			}
			entry.AutoResumeAnchor = anchor
			entry.AutoResumeAttempts = attempts
			entry.Action = autoResumeExhaustedAction
			if err := q.appendLocked(&entry); err != nil {
				q.logger.Printf("eland: auto-resume exhausted append for ticket %d: %v", ticket, err)
				continue
			}
			q.entries[ticket] = entry
			q.logger.Printf("eland: auto-resume exhausted for ticket %d at %s after %d attempt(s)", ticket, anchor, attempts)
			q.recordAutoResumeIntervention(entry, "auto-resume-exhausted", "exhausted",
				fmt.Sprintf("auto-resume exhausted for ticket %d at %s after %d attempt(s): %s", ticket, anchor, attempts, suspensionFinding(entry)), now)
			continue
		}
		since, ok := parseInstant(entry.Suspension.Since)
		if !ok {
			since, ok = parseInstant(entry.UpdatedAt)
		}
		if !ok {
			since = now
		}
		if now.Before(since.Add(autoResumeDelay(backoff, attempts))) {
			continue
		}
		entry.AutoResumeAnchor = anchor
		entry.AutoResumeAttempts = attempts + 1
		entry.Status = LaunchStatusQueued
		entry.Suspension = nil
		entry.Action = autoResumeAction
		entry.PID = 0
		entry.DecisionFile = ""
		entry.Blockers = []string{}
		entry.LastError = ""
		entry.NextAttemptAt = ""
		entry.LastAttemptAt = now.UTC().Format(time.RFC3339Nano)
		if err := q.appendLocked(&entry); err != nil {
			q.logger.Printf("eland: auto-resume append for ticket %d: %v", ticket, err)
			continue
		}
		q.entries[ticket] = entry
		moved = append(moved, ticket)
		q.logger.Printf("eland: auto-resume ticket %d at %s (attempt %d/%d)", ticket, anchor, attempts+1, maxAttempts)
		q.recordAutoResumeIntervention(entry, "auto-resume-issued", "issued",
			fmt.Sprintf("auto-resumed ticket %d at %s (attempt %d/%d)", ticket, anchor, attempts+1, maxAttempts), now)
	}
	return moved
}

func suspensionFinding(entry LaunchEntry) string {
	if entry.Suspension == nil {
		return ""
	}
	return entry.Suspension.Finding
}

// recordAutoResumeIntervention writes a best-effort @interventions row for an
// automatic watchdog action. The queue row is already authoritative; a missing
// or unwritable issue leaf is logged and never changes recovery.
func (q *LaunchQueue) recordAutoResumeIntervention(entry LaunchEntry, action, outcome, message string, now time.Time) {
	if q.interventions == nil || strings.TrimSpace(entry.Issue) == "" {
		return
	}
	leaf := q.projectionLeaf(entry.Issue)
	if leaf == "" {
		return
	}
	row := InterventionRow{
		V: 1, TS: formatInstant(now), Issue: entry.Issue,
		Action: action, Outcome: outcome, Message: message,
		TargetRun: entry.RunDir, Source: "launch-queue",
	}
	if err := q.interventions.Append(leaf, row); err != nil {
		q.logger.Printf("eland: append @interventions %s for ticket %d: %v", action, entry.Ticket, err)
	}
}
