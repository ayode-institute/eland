// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func staleDecisionWorkflow(run, at string) map[string]any {
	return map[string]any{
		"v": 2, "run": run, "ts": at,
		"state": "disposition", "stateKind": StateKindHolding, "status": "suspended",
		"suspension": map[string]any{
			"reason": SuspensionDecision, "since": at, "finding": "budget exhausted",
		},
	}
}

// An authoring ticket has no route workflow of its own: the leaf snapshot from a
// superseded route must never suspend it or emit a human-attention event.
func TestSchedulerAuthoringTicketIgnoresStaleLeafWorkflowSnapshot(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	notifyDir := filepath.Join(t.TempDir(), "daemon-notification")
	if err := queue.SetNotificationDir(notifyDir); err != nil {
		t.Fatal(err)
	}
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	writeWorkflowFile(t, filepath.Join(storage, "project", "1"), staleDecisionWorkflow("previous-route-run", "2026-12-18T17:59:00Z"))
	entry := authorEntry(t, queue, cwd, prompt, config, machine, stateRoot, "owner/project#1")

	starter := &fakeLaunchStarter{result: HartebeestResult{PID: 4242, Run: cwd}}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	scheduler.processAlive = func(pid int) bool { return pid == 4242 }
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ := queue.entryByTicket(entry.Ticket)
	if got.Status != LaunchStatusRunning || got.Suspension != nil {
		t.Fatalf("authoring ticket after live reconcile = %+v, want running without suspension", got)
	}
	if events := notificationEvents(t, notifyDir); len(events) != 0 {
		t.Fatalf("authoring ticket emitted stale notifications: %+v", events)
	}
}

// A new route ticket must not inherit a stale leaf snapshot whose timestamp
// predates the ticket attempt, even when its run name happens to match.
func TestSchedulerRouteTicketIgnoresStaleLeafWorkflowTimestamp(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	runDir := filepath.Join(t.TempDir(), "new-run")
	writeWorkflowFile(t, filepath.Join(storage, "project", "2"), staleDecisionWorkflow("new-run", "2026-12-18T17:59:00Z"))
	entry := enqueueRouteForIssue(t, queue, writeLaunchRoute(t, filepath.Join(runDir, "route.accepted.json"), "planned", []string{"delivered"}, nil), "owner/project#2", nil)

	starter := &fakeLaunchStarter{result: HartebeestResult{PID: 4242, Run: runDir}}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	scheduler.processAlive = func(pid int) bool { return pid == 4242 }
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ := queue.entryByTicket(entry.Ticket)
	if got.Status != LaunchStatusRunning || got.Suspension != nil {
		t.Fatalf("route ticket after live reconcile = %+v, want running without suspension", got)
	}
}

// A new route ticket must also reject a leaf snapshot that belongs to another
// run, even when its timestamp is newer than the ticket request.
func TestSchedulerRouteTicketIgnoresLeafWorkflowFromAnotherRun(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	runDir := filepath.Join(t.TempDir(), "new-run")
	writeWorkflowFile(t, filepath.Join(storage, "project", "3"), staleDecisionWorkflow("previous-route-run", "2026-12-18T18:01:00Z"))
	entry := enqueueRouteForIssue(t, queue, writeLaunchRoute(t, filepath.Join(runDir, "route.accepted.json"), "planned", []string{"delivered"}, nil), "owner/project#3", nil)

	starter := &fakeLaunchStarter{result: HartebeestResult{PID: 4242, Run: runDir}}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	scheduler.processAlive = func(pid int) bool { return pid == 4242 }
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ := queue.entryByTicket(entry.Ticket)
	if got.Status != LaunchStatusRunning || got.Suspension != nil {
		t.Fatalf("route ticket after live reconcile = %+v, want running without suspension", got)
	}
}

// A suspension whose since predates the current ticket attempt is inherited
// history, not a fresh human-attention event.
func TestNotificationSuppressesStaleSuspensionSince(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	notifyDir := filepath.Join(t.TempDir(), "daemon-notification")
	if err := queue.SetNotificationDir(notifyDir); err != nil {
		t.Fatal(err)
	}
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, filepath.Join(runDir, "route.accepted.json"), "owner/project#4", nil)

	queue.MarkSuspended(entry.Ticket, 0, "disposition", StateKindHolding, LaunchSuspension{
		Reason:  SuspensionDecision,
		Since:   "2026-12-18T17:00:00Z",
		Finding: "inherited stale decision",
	})
	if events := notificationEvents(t, notifyDir); len(events) != 0 {
		t.Fatalf("stale suspension emitted %+v, want no event", events)
	}

	queue.MarkSuspended(entry.Ticket, 0, "disposition", StateKindHolding, LaunchSuspension{
		Reason:  SuspensionDecision,
		Since:   "2026-12-18T18:00:30Z",
		Finding: "fresh decision",
	})
	events := notificationEvents(t, notifyDir)
	if len(events) != 1 || events[0].Type != "issue.human_attention" || events[0].Ticket != entry.Ticket {
		t.Fatalf("fresh suspension events = %+v, want one human-attention event", events)
	}
}
