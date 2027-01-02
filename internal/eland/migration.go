// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MigrateRequest authorises one in-place runtime migration of a queue ticket.
type MigrateRequest struct {
	AuthorizedBy string `json:"authorizedBy"`
	Reason       string `json:"reason"`
	DecidedAt    string `json:"decidedAt,omitempty"`
}

// MigrateRuntime requeues an unfinished ticket in place so the existing run
// directory is relaunched with the current binaries. It never signals a live
// Hartebeest process: a ticket with a live process is refused, and the
// scheduler resumes the unchanged route/run journal, machine digest, decisions
// and evidence when it claims the ticket again.
func (q *LaunchQueue) MigrateRuntime(ticket uint64, request MigrateRequest) (LaunchEntry, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok {
		return LaunchEntry{}, fmt.Errorf("no queue entry for ticket %d", ticket)
	}
	if terminalLaunchStatus(entry.Status) {
		return entry, fmt.Errorf("ticket %d is already terminal", ticket)
	}
	actor, reason, decidedAt, err := q.decisionAuthority(DecideRequest{
		AuthorizedBy: request.AuthorizedBy, Reason: request.Reason, DecidedAt: request.DecidedAt,
	})
	if err != nil {
		return entry, err
	}
	if entry.Kind == LaunchKindAuthor {
		return entry, fmt.Errorf("authoring ticket %d has no route journal to resume; start a new attempt instead", ticket)
	}
	if entry.Kind != LaunchKindRun && entry.Kind != LaunchKindRoute {
		return entry, fmt.Errorf("ticket %d kind %q cannot migrate a runtime", ticket, entry.Kind)
	}
	if entry.PID > 0 {
		if processRunning(entry.PID) {
			return entry, fmt.Errorf("ticket %d is owned by a live Hartebeest process (pid %d); stop it at a safe boundary before migrating", ticket, entry.PID)
		}
	} else if entry.Status == LaunchStatusRunning {
		return entry, fmt.Errorf("ticket %d is still starting with no recorded pid; wait for it to settle before migrating", ticket)
	}
	switch entry.Status {
	case LaunchStatusQueued:
		return entry, fmt.Errorf("ticket %d is already queued for the current runtime", ticket)
	case LaunchStatusSuspended:
		if entry.Suspension == nil {
			return entry, fmt.Errorf("ticket %d is suspended without a suspension record", ticket)
		}
		if strings.TrimSpace(entry.Suspension.DecisionRef) != "" {
			return entry, fmt.Errorf("ticket %d carries a pending decision/escalation at %s; answer it instead of migrating", ticket, entry.Suspension.DecisionRef)
		}
		switch entry.Suspension.Reason {
		case SuspensionFailure, SuspensionIdleTimeout, SuspensionMaxDuration:
		default:
			return entry, fmt.Errorf("ticket %d is suspended on %s; wait for it to resume (or answer its decision) instead of migrating", ticket, entry.Suspension.Reason)
		}
	case LaunchStatusRunning:
		// A running ticket whose recorded Hartebeest process is already gone is
		// at a safe boundary; relaunch its existing run directory in place.
	default:
		return entry, fmt.Errorf("ticket %d status %q cannot migrate a runtime", ticket, entry.Status)
	}
	if strings.TrimSpace(entry.Path) == "" || !filepath.IsAbs(entry.Path) || filepath.Clean(entry.Path) != entry.Path {
		return entry, fmt.Errorf("ticket %d path %q is not a clean absolute path", ticket, entry.Path)
	}
	info, statErr := os.Stat(entry.Path)
	if statErr != nil {
		return entry, fmt.Errorf("ticket %d run artifact %s is missing: %v", ticket, entry.Path, statErr)
	}
	if entry.Kind == LaunchKindRoute && !info.Mode().IsRegular() {
		return entry, fmt.Errorf("ticket %d route %s is not a regular file", ticket, entry.Path)
	}
	if entry.Kind == LaunchKindRun && !info.IsDir() {
		return entry, fmt.Errorf("ticket %d run %s is not a directory", ticket, entry.Path)
	}
	now := q.now().UTC().Format(time.RFC3339Nano)
	entry.RuntimeMigration = &RuntimeMigration{
		AuthorizedBy: actor,
		Reason:       reason,
		At:           decidedAt,
		From:         cloneRuntimeVersions(entry.RuntimeVersions),
	}
	entry.RuntimeVersions = nil
	entry.Status = LaunchStatusQueued
	entry.Suspension = nil
	entry.PID = 0
	entry.Action = "migrate-runtime"
	entry.Blockers = []string{}
	entry.LastError = ""
	entry.NextAttemptAt = ""
	entry.LastAttemptAt = now
	entry.AutoResumeAttempts = 0
	entry.AutoResumeAnchor = ""
	entry.UpdatedAt = now
	if err := q.appendLocked(&entry); err != nil {
		return entry, err
	}
	q.entries[ticket] = entry
	return entry, nil
}

// SetRuntimeVersions records the resolved runtime version set on one ticket and
// appends a row only when it changed, so live/adopted runs surface version skew
// in list_queue without growing the queue on every scan.
func (q *LaunchQueue) SetRuntimeVersions(ticket uint64, versions *RuntimeVersions, at time.Time) {
	if versions == nil || versions.Empty() {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok || terminalLaunchStatus(entry.Status) {
		return
	}
	if sameRuntimeVersions(entry.RuntimeVersions, versions) {
		return
	}
	if at.IsZero() {
		at = q.now()
	}
	entry.RuntimeVersions = cloneRuntimeVersions(versions)
	entry.UpdatedAt = at.UTC().Format(time.RFC3339Nano)
	if err := q.appendLocked(&entry); err != nil {
		q.logger.Printf("eland: launch queue append runtime versions: %v", err)
		return
	}
	q.entries[ticket] = entry
}
