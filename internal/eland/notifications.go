// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ayode-institute/eland/internal/notify"
)

// SetNotificationDir enables best-effort issue-transition notifications in dir.
// A blank dir disables notifications. The packets are transient JSON files;
// queue rows and journals remain authoritative.
func (q *LaunchQueue) SetNotificationDir(dir string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	dir = strings.TrimSpace(dir)
	if dir == "" {
		q.notifications = nil
		return nil
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return fmt.Errorf("notification directory %q must be a clean absolute path", dir)
	}
	q.notifications = notify.NewWriter(dir)
	return nil
}

// notifyTransitionLocked writes one transient event for a meaningful queue
// transition. Repeated lease renewals and position-only refreshes do not write.
func (q *LaunchQueue) notifyTransitionLocked(previous, next LaunchEntry) {
	if q.notifications == nil {
		return
	}
	eventType, requiresAction := "", false
	summary, reason := "", ""
	details := map[string]any{"previousStatus": previous.Status}
	switch {
	case next.Status == LaunchStatusTerminal && previous.Status != LaunchStatusTerminal:
		if next.Kind == LaunchKindAuthor || next.Action == "settled" || next.Terminal == nil || next.Terminal.Outcome == OutcomeSuperseded {
			return
		}
		eventType = notify.EventCompleted
		summary = "issue completed"
		if next.Terminal.Outcome != "" {
			summary += ": " + next.Terminal.Outcome
		}
		details["terminal"] = next.Terminal
		details["action"] = next.Action
	case next.Status == LaunchStatusSuspended && next.Suspension != nil:
		suspension := next.Suspension
		material := previous.Status != LaunchStatusSuspended || previous.Suspension == nil || previous.Suspension.Reason != suspension.Reason
		if !material && suspension.Reason != SuspensionLease && suspension.Reason != SuspensionDependency {
			material = previous.Suspension.Question != suspension.Question ||
				previous.Suspension.Finding != suspension.Finding ||
				previous.Suspension.DecisionRef != suspension.DecisionRef ||
				(suspension.Reason == SuspensionFailure && next.Action == autoResumeExhaustedAction && previous.Action != autoResumeExhaustedAction)
		}
		if !material {
			return
		}
		reason = suspension.Reason
		details["suspension"] = suspension
		details["reason"] = suspension.Reason
		details["action"] = next.Action
		if previous.Suspension != nil {
			details["previousReason"] = previous.Suspension.Reason
		}
		switch suspension.Reason {
		case SuspensionQuestion, SuspensionDecision, SuspensionCompletion:
			eventType = notify.EventHumanAttention
			requiresAction = true
			summary = "needs human attention: " + firstNotificationText(suspension.Question, suspension.Finding, suspension.Reason)
		case SuspensionFailure:
			eventType = notify.EventAgentAttention
			requiresAction = true
			summary = "needs agent attention: " + firstNotificationText(suspension.Finding, suspension.Reason)
		default:
			eventType = notify.EventBlocked
			summary = "blocked: " + suspension.Reason
		}
	case previous.Status == LaunchStatusSuspended && next.Status != LaunchStatusSuspended && next.Status != LaunchStatusTerminal:
		eventType = notify.EventResumed
		summary = "resumed"
		if previous.Suspension != nil && previous.Suspension.Reason != "" {
			summary += " from " + previous.Suspension.Reason
			details["previousReason"] = previous.Suspension.Reason
		}
		details["action"] = next.Action
	}
	if eventType == "" {
		return
	}
	refs := map[string]string{}
	if next.LogPath != "" {
		refs["log"] = next.LogPath
	}
	if next.RunDir != "" {
		refs["runDir"] = next.RunDir
	}
	if next.Path != "" {
		refs["path"] = next.Path
	}
	event := notify.Event{
		Version: notify.EventVersion, OccurredAt: next.UpdatedAt, Type: eventType,
		Issue: next.Issue, Ticket: next.Ticket, Kind: next.Kind,
		State: next.State, StateKind: next.StateKind, Reason: reason,
		Summary: summary, RequiresAction: requiresAction, Details: details, Refs: refs,
	}
	if _, err := q.notifications.Write(event); err != nil {
		q.logger.Printf("eland: notification for ticket %d: %v", next.Ticket, err)
	}
}

func firstNotificationText(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return "attention required"
}
