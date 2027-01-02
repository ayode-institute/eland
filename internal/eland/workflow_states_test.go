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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeWorkflowFile(t *testing.T, runDir string, document map[string]any) {
	t.Helper()
	stateDir := filepath.Join(runDir, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "workflow.json"), append(body, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeRawQueue(t *testing.T, storage string, rows ...map[string]any) {
	t.Helper()
	path := PendingLeasesPath(storage)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	for _, row := range rows {
		body, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(append(body, '\n')); err != nil {
			t.Fatal(err)
		}
	}
}

func writeDecisionFile(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, "decision.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// One terminal concept: status=terminal and its nested terminal are the only
// completion record. A state name that looks final is never read as one.
func TestWorkflowTerminalMarksTheTicketTerminal(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	queue := openTestQueue(t, storage, now)
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1"})
	if err != nil {
		t.Fatal(err)
	}
	writeWorkflowFile(t, runDir, map[string]any{
		"v": 2, "run": filepath.Base(runDir), "state": "closed", "stateKind": "terminal",
		"status": "terminal",
		"terminal": map[string]any{
			"outcome": OutcomeDelivered, "delivered": true,
			"decidedAt": "2026-12-18T18:00:00Z",
		},
	})
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, &fakeLaunchStarter{}, now, 3, time.Second, time.Second)
	scheduler.settleExited(entry, now())
	got := queue.entries[entry.Ticket]
	if got.Status != LaunchStatusTerminal || got.Terminal == nil {
		t.Fatalf("entry = %+v, want one terminal", got)
	}
	if got.Terminal.Outcome != OutcomeDelivered || !got.Terminal.Delivered {
		t.Fatalf("terminal = %+v", got.Terminal)
	}
	if got.State != "closed" || got.StateKind != StateKindTerminal {
		t.Fatalf("state = %q/%q, want closed/terminal", got.State, got.StateKind)
	}
	if got.Suspension != nil {
		t.Fatalf("terminal entry kept a suspension: %+v", got.Suspension)
	}
}

// A question refusal at a terminal state is status=suspended with a terminal
// state name. The queue must classify by status: the ticket is suspended and
// resumable, never terminal.
func TestSuspendedTerminalStateIsResumableNotTerminal(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	queue := openTestQueue(t, storage, now)
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1"})
	if err != nil {
		t.Fatal(err)
	}
	writeWorkflowFile(t, runDir, map[string]any{
		"v": 2, "run": filepath.Base(runDir), "state": "closed", "stateKind": "terminal",
		"status": "suspended",
		"suspension": map[string]any{
			"reason": SuspensionQuestion, "since": "2026-12-18T18:00:00Z",
			"question": "Deliver with the failing check?", "finding": "check failed",
			"decisionRef": "/run/state/question.json",
		},
	})
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, &fakeLaunchStarter{}, now, 3, time.Second, time.Second)
	scheduler.settleExited(entry, now())
	got := queue.entries[entry.Ticket]
	if got.Status != LaunchStatusSuspended {
		t.Fatalf("entry status = %q, want suspended even though stateKind is terminal", got.Status)
	}
	if got.Terminal != nil {
		t.Fatalf("a suspended ticket carries a terminal: %+v", got.Terminal)
	}
	if got.Suspension == nil || got.Suspension.Reason != SuspensionQuestion || got.Suspension.Question == "" {
		t.Fatalf("suspension = %+v", got.Suspension)
	}
	if got.State != "closed" || got.StateKind != StateKindTerminal {
		t.Fatalf("state = %q/%q, want closed/terminal", got.State, got.StateKind)
	}
	// A suspended ticket is not claimed while it waits for the decision.
	if claimed, ok, err := queue.ClaimNext(now(), map[string]bool{}); err != nil || ok {
		t.Fatalf("suspended ticket was claimed: %+v ok=%t err=%v", claimed, ok, err)
	}

	decision := writeDecisionFile(t, t.TempDir(), `{"v":1,"decision":"answer","question":"Deliver?","answer":"yes"}`+"\n")
	resumed, created, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1", DecisionFile: decision,
	})
	if err != nil {
		t.Fatal(err)
	}
	if created || resumed.Ticket != entry.Ticket {
		t.Fatalf("resume = %+v created=%t, want the existing ticket %d", resumed, created, entry.Ticket)
	}
	if resumed.Status != LaunchStatusQueued || resumed.Suspension != nil || resumed.DecisionFile != decision {
		t.Fatalf("resumed entry = %+v", resumed)
	}
	starter := &fakeLaunchStarter{}
	scheduler = testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := starter.called()
	if len(calls) != 1 || calls[0].DecisionFile != decision || calls[0].Run != runDir {
		t.Fatalf("starter calls = %+v, want the decision file passed to the resume", calls)
	}
}

// A running workflow record whose state kind is terminal is running, not
// terminal: only status decides.
func TestRunningTerminalStateStaysRunning(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	queue := openTestQueue(t, storage, now)
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1"})
	if err != nil {
		t.Fatal(err)
	}
	writeWorkflowFile(t, runDir, map[string]any{
		"v": 2, "run": filepath.Base(runDir), "state": "closed", "stateKind": "terminal",
		"status": "running",
	})
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, &fakeLaunchStarter{}, now, 3, time.Second, time.Second)
	scheduler.applyWorkflowSnapshot(entry, mustWorkflowSnapshot(t, runDir), 4242, now())
	got := queue.entries[entry.Ticket]
	if got.Status != LaunchStatusRunning || got.Terminal != nil {
		t.Fatalf("entry = %+v, want running", got)
	}
	if got.State != "closed" || got.StateKind != StateKindTerminal {
		t.Fatalf("state = %q/%q", got.State, got.StateKind)
	}
}

func mustWorkflowSnapshot(t *testing.T, runDir string) workflowSnapshot {
	t.Helper()
	snapshot, ok := readWorkflowSnapshot(runDir, "", "")
	if !ok {
		t.Fatalf("no workflow snapshot under %s", runDir)
	}
	return snapshot
}

// A lease suspension is a suspension with its attributes, and it is never
// claimed while it waits.
func TestLeaseSuspensionIsActiveAndNeverClaimed(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	entry := enqueueRoute(t, queue, writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil), nil)
	queue.MarkLeasePending(entry.Ticket, 4242, "planned", StateKindWork,
		[]string{"build:global"}, "hartebeest:#9", "2026-12-18T20:00:00Z", 2, "lease pending",
		LeaseQueueWait{TicketID: "tkt_queue", Position: 1, WaitersAhead: 2, TicketExpiresAt: "2026-12-18T19:45:00Z"})
	got := queue.entries[entry.Ticket]
	if got.Status != LaunchStatusSuspended || got.Suspension == nil || got.Suspension.Reason != SuspensionLease {
		t.Fatalf("entry = %+v, want a lease suspension", got)
	}
	lease := got.Suspension.Lease
	if lease == nil || len(lease.Pending) != 1 || lease.HeldBy != "hartebeest:#9" ||
		lease.ExpiresAt != "2026-12-18T20:00:00Z" || lease.RetryCount != 2 ||
		lease.TicketID != "tkt_queue" || lease.Position != 1 || lease.WaitersAhead != 2 ||
		lease.TicketExpiresAt != "2026-12-18T19:45:00Z" {
		t.Fatalf("lease = %+v", lease)
	}
	if got.State != "planned" || got.StateKind != StateKindWork {
		t.Fatalf("state = %q/%q", got.State, got.StateKind)
	}
	if claimed, ok, err := queue.ClaimNext(now(), map[string]bool{}); err != nil || ok {
		t.Fatalf("lease-suspended ticket was claimed: %+v ok=%t err=%v", claimed, ok, err)
	}
}

// A dependency wait is a dependency suspension; the wake condition is terminal
// or one terminal outcome, and a mismatch asks for a decision.
func TestDependencySuspensionAndWakeConditions(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	first := writeLaunchRoute(t, filepath.Join(t.TempDir(), "first.json"), "planned", []string{"delivered"}, nil)
	second := writeLaunchRoute(t, filepath.Join(t.TempDir(), "second.json"), "planned", []string{"delivered"}, nil)
	dependency := enqueueRoute(t, queue, first, nil)
	parked, _, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRoute, Path: second, Issue: "owner/project#2", RequiredResources: []string{},
		DependsOn: "ticket:1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if parked.Status != LaunchStatusSuspended || parked.Suspension == nil ||
		parked.Suspension.Reason != SuspensionDependency || parked.Suspension.Dependency == nil ||
		parked.Suspension.Dependency.DependsOn != "ticket:1" || parked.Suspension.Dependency.WakeWhen != WakeWhenTerminal {
		t.Fatalf("parked = %+v", parked)
	}
	if claimed, ok, _ := queue.ClaimNext(now(), map[string]bool{}); ok && claimed.Ticket == parked.Ticket {
		t.Fatalf("dependency-suspended ticket was claimed: %+v", claimed)
	}
	queue.MarkTerminal(dependency.Ticket, "closed", StateKindTerminal,
		LaunchTerminal{Outcome: OutcomeDelivered, Delivered: true, DecidedAt: "2026-12-18T18:00:00Z"}, now())
	moved := queue.EvaluateDependencies(func(string) (string, string, bool, error) {
		return LaunchStatusTerminal, OutcomeDelivered, true, nil
	})
	if len(moved) != 1 || moved[0] != parked.Ticket {
		t.Fatalf("moved = %v, want ticket %d", moved, parked.Ticket)
	}
	if got := queue.entries[parked.Ticket]; got.Status != LaunchStatusQueued || got.Suspension != nil {
		t.Fatalf("requeued entry = %+v", got)
	}
}

func TestEnqueueDependencyAutoEnqueuesProducerFromTemplate(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	waitingPath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "waiting.json"), "planned", []string{"delivered"}, nil)
	waiting, created, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRoute, Path: waitingPath, Issue: "owner/project#2",
		RequiredResources: []string{}, DependsOn: "owner/project#1",
		DependencyProducer: &AuthorRequest{
			Title: "dependency title", Description: "dependency description",
			PromptFile: prompt, Cwd: cwd, Config: config, Machine: machine, StateRoot: stateRoot,
		},
	})
	if err != nil || !created {
		t.Fatalf("enqueue waiting ticket: %+v created=%v err=%v", waiting, created, err)
	}
	if waiting.Status != LaunchStatusSuspended || waiting.Suspension == nil ||
		waiting.Suspension.Reason != SuspensionDependency || waiting.Suspension.Dependency == nil ||
		waiting.Suspension.Dependency.DependsOn != "owner/project#1" {
		t.Fatalf("waiting ticket = %+v", waiting)
	}
	var producer *LaunchEntry
	for _, entry := range queue.Entries() {
		if entry.Issue == "owner/project#1" {
			copy := entry
			producer = &copy
		}
	}
	if producer == nil {
		t.Fatalf("producer ticket was not auto-enqueued: %+v", queue.Entries())
	}
	if producer.Kind != LaunchKindAuthor || producer.Status != LaunchStatusQueued || producer.Author == nil ||
		producer.Author.Issue != "owner/project#1" || producer.Author.Cwd != cwd ||
		producer.Author.Title != "dependency title" || producer.Author.Description != "dependency description" {
		t.Fatalf("producer ticket = %+v", *producer)
	}
	claimed, ok, err := queue.ClaimNext(*clock, map[string]bool{})
	if err != nil || !ok || claimed.Ticket != producer.Ticket {
		t.Fatalf("claim = %+v ok=%v err=%v, want producer ticket %d", claimed, ok, err, producer.Ticket)
	}
}

func TestEnqueueDependencyUsesExistingActiveProducer(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	producer := authorEntry(t, queue, cwd, prompt, config, machine, stateRoot, "owner/project#1")
	waitingPath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "waiting.json"), "planned", []string{"delivered"}, nil)
	if _, _, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRoute, Path: waitingPath, Issue: "owner/project#2",
		RequiredResources: []string{}, DependsOn: "owner/project#1",
	}); err != nil {
		t.Fatal(err)
	}
	entries := queue.Entries()
	if len(entries) != 2 {
		t.Fatalf("entries = %+v, want existing producer plus waiting ticket", entries)
	}
	var found bool
	for _, entry := range entries {
		if entry.Ticket == producer.Ticket && entry.Status == LaunchStatusQueued {
			found = true
		}
	}
	if !found {
		t.Fatalf("existing producer was not preserved: %+v", entries)
	}
}

func TestEnqueueDependencyRefusesParkWithoutProducerTemplate(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	waitingPath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "waiting.json"), "planned", []string{"delivered"}, nil)
	_, _, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRoute, Path: waitingPath, Issue: "owner/project#2",
		RequiredResources: []string{}, DependsOn: "owner/project#1",
	})
	if err == nil || !strings.Contains(err.Error(), "no active or runnable producer ticket") {
		t.Fatalf("missing-producer error = %v", err)
	}
	if entries := queue.Entries(); len(entries) != 0 {
		t.Fatalf("a ticket was parked without a producer: %+v", entries)
	}
}

func TestEnqueueDependencyAutoEnqueuesRoutePathProducer(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	dependencyPath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "dependency.json"), "planned", []string{"delivered"}, nil)
	waitingPath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "waiting.json"), "planned", []string{"delivered"}, nil)
	waiting, created, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRoute, Path: waitingPath, Issue: "owner/project#2",
		RequiredResources: []string{}, DependsOn: dependencyPath,
	})
	if err != nil || !created {
		t.Fatalf("enqueue waiting ticket: %+v created=%v err=%v", waiting, created, err)
	}
	var producer *LaunchEntry
	for _, entry := range queue.Entries() {
		if entry.Path == dependencyPath {
			copy := entry
			producer = &copy
		}
	}
	if producer == nil || producer.Kind != LaunchKindRoute || producer.Status != LaunchStatusQueued {
		t.Fatalf("producer ticket = %+v, entries=%+v", producer, queue.Entries())
	}
	if waiting.Status != LaunchStatusSuspended || waiting.Suspension == nil || waiting.Suspension.Reason != SuspensionDependency {
		t.Fatalf("waiting ticket = %+v", waiting)
	}
}

func TestAttachDependencyParksExistingTicketAndRequeues(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	routePath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "waiting.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRoute(t, queue, routePath, nil)
	attached, err := queue.AttachDependency(entry.Ticket, "owner/project#9", "")
	if err != nil {
		t.Fatal(err)
	}
	if attached.Ticket != entry.Ticket || attached.Status != LaunchStatusSuspended || attached.Suspension == nil ||
		attached.Suspension.Reason != SuspensionDependency || attached.Suspension.Dependency == nil ||
		attached.Suspension.Dependency.DependsOn != "owner/project#9" ||
		attached.Suspension.Dependency.WakeWhen != WakeWhenTerminal {
		t.Fatalf("attached ticket = %+v", attached)
	}
	if attached.State != entry.State || attached.StateKind != entry.StateKind || attached.PID != 0 {
		t.Fatalf("attached state = %q/%q pid=%d, want preserved %q/%q and pid 0", attached.State, attached.StateKind, attached.PID, entry.State, entry.StateKind)
	}
	if claimed, ok, err := queue.ClaimNext(*clock, map[string]bool{}); err != nil || ok {
		t.Fatalf("dependency-suspended ticket was claimed: %+v ok=%t err=%v", claimed, ok, err)
	}
	moved := queue.EvaluateDependencies(func(ref string) (string, string, bool, error) {
		if ref != "owner/project#9" {
			return "", "", false, nil
		}
		return LaunchStatusTerminal, OutcomeDelivered, true, nil
	})
	if len(moved) != 1 || moved[0] != entry.Ticket {
		t.Fatalf("moved = %v, want ticket %d", moved, entry.Ticket)
	}
	got := queue.entries[entry.Ticket]
	if got.Status != LaunchStatusQueued || got.Suspension != nil || got.Ticket != entry.Ticket || got.Path != routePath {
		t.Fatalf("requeued ticket = %+v", got)
	}
	claimed, ok, err := queue.ClaimNext(*clock, map[string]bool{})
	if err != nil || !ok || claimed.Ticket != entry.Ticket || claimed.Path != routePath {
		t.Fatalf("claim = %+v ok=%t err=%v, want requeued ticket %d", claimed, ok, err, entry.Ticket)
	}
}

func TestAttachDependencyRejectsLiveSelfAndTerminalTickets(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	routePath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "waiting.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, routePath, "owner/project#1", nil)
	if _, err := queue.AttachDependency(entry.Ticket, "owner/project#1", ""); err == nil || !strings.Contains(err.Error(), "names the entry itself") {
		t.Fatalf("self issue dependency error = %v", err)
	}
	if _, err := queue.AttachDependency(entry.Ticket, fmt.Sprintf("ticket:%d", entry.Ticket), ""); err == nil || !strings.Contains(err.Error(), "names the entry itself") {
		t.Fatalf("self ticket dependency error = %v", err)
	}
	queue.MarkRunning(entry.Ticket, os.Getpid(), "planned", StateKindWork)
	if _, err := queue.AttachDependency(entry.Ticket, "owner/project#9", ""); err == nil || !strings.Contains(err.Error(), "live Hartebeest process") {
		t.Fatalf("live ticket dependency error = %v", err)
	}
	if got := queue.entries[entry.Ticket]; got.Status != LaunchStatusRunning || got.Suspension != nil {
		t.Fatalf("live ticket changed: %+v", got)
	}
	queue.MarkRunning(entry.Ticket, 999999999, "planned", StateKindWork)
	attached, err := queue.AttachDependency(entry.Ticket, "owner/project#9", OutcomeDelivered)
	if err != nil {
		t.Fatalf("dead recorded pid refused: %v", err)
	}
	if attached.PID != 0 || attached.Suspension == nil || attached.Suspension.Dependency == nil ||
		attached.Suspension.Dependency.WakeWhen != OutcomeDelivered {
		t.Fatalf("attached ticket = %+v", attached)
	}
	if _, err := queue.AttachDependency(9999, "owner/project#9", ""); err == nil || !strings.Contains(err.Error(), "no queue entry") {
		t.Fatalf("missing ticket dependency error = %v", err)
	}
	queue.MarkTerminal(entry.Ticket, "closed", StateKindTerminal,
		LaunchTerminal{Outcome: OutcomeDelivered, Delivered: true, DecidedAt: "2026-12-31T20:00:00Z"}, now())
	if _, err := queue.AttachDependency(entry.Ticket, "owner/project#9", ""); err == nil || !strings.Contains(err.Error(), "already terminal") {
		t.Fatalf("terminal ticket dependency error = %v", err)
	}
}

func TestAttachDependencyReplacesPriorSuspension(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	routePath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "waiting.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRoute(t, queue, routePath, nil)
	queue.MarkSuspended(entry.Ticket, 0, "planned", StateKindWork, LaunchSuspension{
		Reason: SuspensionFailure, Finding: "earlier stop",
	})
	attached, err := queue.AttachDependency(entry.Ticket, "owner/project#9", "")
	if err != nil {
		t.Fatal(err)
	}
	if attached.Status != LaunchStatusSuspended || attached.Suspension == nil ||
		attached.Suspension.Reason != SuspensionDependency || attached.Suspension.Dependency == nil ||
		attached.Suspension.Finding != "" {
		t.Fatalf("attached ticket = %+v", attached)
	}
}

func TestDependencyOutcomeMismatchAsksForADecision(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	first := writeLaunchRoute(t, filepath.Join(t.TempDir(), "first.json"), "planned", []string{"delivered"}, nil)
	second := writeLaunchRoute(t, filepath.Join(t.TempDir(), "second.json"), "planned", []string{"delivered"}, nil)
	dependency := enqueueRoute(t, queue, first, nil)
	parked, _, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRoute, Path: second, Issue: "owner/project#2", RequiredResources: []string{},
		DependsOn: "ticket:1", WakeWhen: OutcomeDelivered,
	})
	if err != nil {
		t.Fatal(err)
	}
	queue.MarkTerminal(dependency.Ticket, "closed", StateKindTerminal,
		LaunchTerminal{Outcome: OutcomeCancelled, AuthorizedBy: "human:operator", Reason: "withdrawn", DecidedAt: "2026-12-18T18:00:00Z"}, now())
	queue.EvaluateDependencies(func(string) (string, string, bool, error) {
		return LaunchStatusTerminal, OutcomeCancelled, true, nil
	})
	got := queue.entries[parked.Ticket]
	if got.Status != LaunchStatusSuspended || got.Suspension == nil || got.Suspension.Reason != SuspensionDecision {
		t.Fatalf("entry = %+v, want a decision suspension", got)
	}
	if !strings.Contains(got.Suspension.Finding, OutcomeCancelled) {
		t.Fatalf("finding = %q", got.Suspension.Finding)
	}
}

// A missing workflow record is not a completion: the ticket suspends with
// reason=failure and is never marked done.
func TestMissingWorkflowSuspendsTheTicket(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	queue := openTestQueue(t, storage, now)
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1"})
	if err != nil {
		t.Fatal(err)
	}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, &fakeLaunchStarter{}, now, 3, time.Second, time.Second)
	scheduler.settleExited(entry, now())
	got := queue.entries[entry.Ticket]
	if got.Status != LaunchStatusSuspended || got.Suspension == nil || got.Suspension.Reason != SuspensionFailure {
		t.Fatalf("entry = %+v, want a failure suspension", got)
	}
	if got.Terminal != nil {
		t.Fatalf("a missing workflow record marked the ticket terminal: %+v", got.Terminal)
	}
}

func TestUnreadableWorkflowSuspendsTheTicket(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"invalid json", "{"},
		{"version one", `{"v":1,"run":"run-1","state":"completed","status":"completed"}`},
		{"unknown status", `{"v":2,"run":"run-1","state":"planned","stateKind":"work","status":"done"}`},
		{"unknown field", `{"v":2,"run":"run-1","state":"planned","stateKind":"work","status":"running","phase":"running"}`},
		{"unauthorised non-delivery", `{"v":2,"run":"run-1","state":"closed","stateKind":"terminal","status":"terminal","terminal":{"outcome":"rejected","delivered":false}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			storage := t.TempDir()
			_, now := launchClock(t)
			runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
			if err := os.WriteFile(filepath.Join(runDir, "state", "workflow.json"), []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			queue := openTestQueue(t, storage, now)
			entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1"})
			if err != nil {
				t.Fatal(err)
			}
			scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, &fakeLaunchStarter{}, now, 3, time.Second, time.Second)
			scheduler.settleExited(entry, now())
			got := queue.entries[entry.Ticket]
			if got.Status != LaunchStatusSuspended || got.Suspension == nil || got.Suspension.Reason != SuspensionFailure {
				t.Fatalf("entry = %+v, want a failure suspension", got)
			}
		})
	}
}

// A terminal workflow whose run is still recorded as running at exit is a
// failure suspension, never a completion.
func TestRunningWorkflowAtExitSuspendsTheTicket(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	queue := openTestQueue(t, storage, now)
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1"})
	if err != nil {
		t.Fatal(err)
	}
	writeWorkflowFile(t, runDir, map[string]any{
		"v": 2, "run": filepath.Base(runDir), "state": "implemented", "stateKind": "work", "status": "running",
	})
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, &fakeLaunchStarter{}, now, 3, time.Second, time.Second)
	scheduler.settleExited(entry, now())
	got := queue.entries[entry.Ticket]
	if got.Status != LaunchStatusSuspended || got.Suspension == nil || got.Suspension.Reason != SuspensionFailure {
		t.Fatalf("entry = %+v, want a failure suspension", got)
	}
}

func TestValidateDependency(t *testing.T) {
	for _, tc := range []struct {
		dependsOn, wakeWhen string
		wantDependsOn       string
		wantWakeWhen        string
		wantErr             bool
	}{
		{"", "", "", "", false},
		{"owner/project#1", "", "owner/project#1", WakeWhenTerminal, false},
		{"ticket:4", OutcomeCancelled, "ticket:4", OutcomeCancelled, false},
		{"ticket:4", WakeWhenTerminal, "ticket:4", WakeWhenTerminal, false},
		{"", "terminal", "", "", true},
		{"owner/project#1", "active", "", "", true},
	} {
		dependsOn, wakeWhen, err := ValidateDependency(tc.dependsOn, tc.wakeWhen)
		if (err != nil) != tc.wantErr {
			t.Fatalf("ValidateDependency(%q, %q) error = %v, want %v", tc.dependsOn, tc.wakeWhen, err, tc.wantErr)
		}
		if err != nil {
			continue
		}
		if dependsOn != tc.wantDependsOn || wakeWhen != tc.wantWakeWhen {
			t.Fatalf("ValidateDependency(%q, %q) = %q, %q; want %q, %q",
				tc.dependsOn, tc.wakeWhen, dependsOn, wakeWhen, tc.wantDependsOn, tc.wantWakeWhen)
		}
	}
}

func TestCancelWritesOneTerminal(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	entry := enqueueRoute(t, queue, writeLaunchRoute(t, filepath.Join(t.TempDir(), "cancel.json"), "planned", []string{"delivered"}, nil), nil)
	for _, tc := range []struct{ actor, reason string }{
		{"", ""}, {"agent:me", "done"}, {"human:operator", ""},
	} {
		if _, err := queue.Cancel(entry.Ticket, tc.actor, tc.reason); err == nil {
			t.Fatalf("cancel %+v was accepted", tc)
		}
	}
	cancelled, err := queue.Cancel(entry.Ticket, "human:operator", "scope withdrawn")
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.Status != LaunchStatusTerminal || cancelled.Terminal == nil {
		t.Fatalf("cancelled = %+v, want one terminal", cancelled)
	}
	terminal := cancelled.Terminal
	if terminal.Outcome != OutcomeCancelled || terminal.Delivered ||
		terminal.AuthorizedBy != "human:operator" || terminal.Reason != "scope withdrawn" || terminal.DecidedAt == "" {
		t.Fatalf("terminal = %+v", terminal)
	}
	if cancelled.State != closedState || cancelled.StateKind != StateKindTerminal {
		t.Fatalf("state = %q/%q, want closed/terminal", cancelled.State, cancelled.StateKind)
	}
	if cancelled.Suspension != nil {
		t.Fatalf("cancelled ticket kept a suspension: %+v", cancelled.Suspension)
	}
	if _, err := queue.Cancel(entry.Ticket, "human:test", "test"); err == nil {
		t.Fatal("a terminal ticket was cancelled twice")
	}
	history, err := os.ReadFile(PendingLeasesPath(storage))
	if err != nil || !strings.Contains(string(history), `"action":"cancel"`) ||
		!strings.Contains(string(history), `"outcome":"cancelled"`) {
		t.Fatalf("history = %q err=%v", history, err)
	}
}

// A version-1 row is refused: this reader has no legacy mapping.
func TestQueueRefusesLegacyRows(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	writeRawQueue(t, storage,
		map[string]any{"version": 1, "ticket": 1, "idempotencyKey": "run:/a", "kind": "run",
			"path": "/a", "state": "completed", "requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
	)
	if _, err := OpenLaunchQueue(storage, storage, now, nil); err == nil {
		t.Fatal("a version-1 queue row was accepted")
	}
}

// A suspended row recovered from the log keeps its suspension and is not
// claimed; a terminal row keeps its terminal.
func TestQueueRecoversVersionTwoSuspensionAndTerminal(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	writeRawQueue(t, storage,
		map[string]any{"version": 2, "ticket": 1, "idempotencyKey": "run:/a", "kind": "run",
			"path": "/a", "issue": "owner/project#1", "status": "suspended",
			"state": "closed", "stateKind": "terminal",
			"suspension": map[string]any{"reason": "question", "since": "2026-12-18T17:00:00Z",
				"question": "Continue?", "finding": "F1", "decisionRef": "/state/question.json"},
			"requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
		map[string]any{"version": 2, "ticket": 2, "idempotencyKey": "run:/b", "kind": "run",
			"path": "/b", "issue": "owner/project#2", "status": "terminal",
			"state": "closed", "stateKind": "terminal",
			"terminal": map[string]any{"outcome": "delivered", "delivered": true,
				"decidedAt": "2026-12-18T18:00:00Z"},
			"requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
	)
	queue, err := OpenLaunchQueue(storage, storage, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	entry := queue.entries[1]
	if entry.Status != LaunchStatusSuspended || entry.Suspension == nil ||
		entry.Suspension.Reason != SuspensionQuestion || entry.Suspension.Question != "Continue?" ||
		entry.State != "closed" || entry.StateKind != StateKindTerminal {
		t.Fatalf("suspended row = %+v", entry)
	}
	terminal := queue.entries[2]
	if terminal.Status != LaunchStatusTerminal || terminal.Terminal == nil || terminal.Terminal.Outcome != OutcomeDelivered {
		t.Fatalf("terminal row = %+v", terminal)
	}
	if claimed, ok, _ := queue.ClaimNext(now(), map[string]bool{}); ok {
		t.Fatalf("a suspended or terminal ticket was claimed: %+v", claimed)
	}
}

// Hartebeest's resume invocation receives the queue's decision reference.
func TestDecisionFileIsPassedToHartebeestResume(t *testing.T) {
	runDir := writeLaunchRun(t, t.TempDir(), "planned", []string{"delivered"}, nil)
	decision := writeDecisionFile(t, t.TempDir(), `{"v":1,"decision":"answer","question":"Q","answer":"A"}`+"\n")
	argsFile := filepath.Join(t.TempDir(), "args")
	script := filepath.Join(t.TempDir(), "hartebeest")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsFile + "\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	controller := NewHartebeestController(nil, &fakeRegistry{}, script,
		"host", "run", 50*time.Millisecond, time.Second, nil)
	controller.SetLeaseInspector(filepath.Dir(runDir), nil)
	_, _ = controller.Start(context.Background(), HartebeestStart{Run: runDir, DecisionFile: decision})
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("the fake hartebeest never ran: %v", err)
	}
	arguments := strings.Split(strings.TrimSpace(string(raw)), "\n")
	found := false
	for index := 0; index+1 < len(arguments); index++ {
		if arguments[index] == "--decision-file" && arguments[index+1] == decision {
			found = true
		}
	}
	if !found {
		t.Fatalf("resume args = %q, want --decision-file %s", arguments, decision)
	}
	if arguments[0] != "resume" {
		t.Fatalf("mode = %q, want resume", arguments[0])
	}
}

// A decision file is only meaningful for a resume.
func TestDecisionFileIsRefusedForANewRun(t *testing.T) {
	runDir := writeLaunchRun(t, t.TempDir(), "planned", []string{"delivered"}, nil)
	decision := writeDecisionFile(t, t.TempDir(), `{}`+"\n")
	queue := openTestQueue(t, t.TempDir(), func() time.Time { return time.Now() })
	if _, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, DecisionFile: decision}); err != nil {
		t.Fatal(err)
	}
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	if _, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: route, DecisionFile: decision}); err == nil {
		t.Fatal("a decision file was accepted for a new route")
	}
}

// The human-readable render exposes the new fields rather than a bare state.
func TestRenderLaunchEntryExposesTheModel(t *testing.T) {
	suspended := renderLaunchEntry(LaunchEntry{
		Ticket: 9, Kind: LaunchKindRun, Path: "/run", Status: LaunchStatusSuspended,
		State: "disposition", StateKind: StateKindHolding,
		Suspension: &LaunchSuspension{
			Reason: SuspensionDecision, Since: "2026-12-18T18:00:00Z",
			Question: "Continue?", Finding: "blocking finding", DecisionRef: "/state/decision.json",
		},
	})
	for _, want := range []string{
		"ticket 9: suspended", "state: disposition (holding)", "suspended: decision",
		"question: Continue?", "finding: blocking finding", "decision: /state/decision.json",
	} {
		if !strings.Contains(suspended, want) {
			t.Fatalf("suspended render %q does not contain %q", suspended, want)
		}
	}
	terminal := renderLaunchEntry(LaunchEntry{
		Ticket: 10, Kind: LaunchKindRoute, Path: "/route.json", Status: LaunchStatusTerminal,
		State: "closed", StateKind: StateKindTerminal,
		Terminal: &LaunchTerminal{
			Outcome: OutcomeCancelled, Delivered: false, AuthorizedBy: "human:operator",
			Reason: "scope withdrawn", DecidedAt: "2026-12-18T20:00:00Z",
		},
	})
	for _, want := range []string{
		"ticket 10: terminal", "state: closed (terminal)", "outcome: cancelled",
		"delivered: false", "authorized by: human:operator", "terminal reason: scope withdrawn",
		"decided at: 2026-12-18T20:00:00Z",
	} {
		if !strings.Contains(terminal, want) {
			t.Fatalf("terminal render %q does not contain %q", terminal, want)
		}
	}
}

func TestValidateTerminalCompletionContract(t *testing.T) {
	for _, tc := range []struct {
		name     string
		terminal LaunchTerminal
		wantErr  bool
	}{
		{"delivered", LaunchTerminal{Outcome: OutcomeDelivered, Delivered: true}, false},
		{"delivered without delivered flag", LaunchTerminal{Outcome: OutcomeDelivered}, true},
		{"non-delivery authorised", LaunchTerminal{
			Outcome: OutcomeCancelled, AuthorizedBy: "human:operator",
			Reason: "scope withdrawn", DecidedAt: "2026-12-18T20:00:00Z",
		}, false},
		{"non-delivery unauthorised", LaunchTerminal{Outcome: OutcomeCancelled}, true},
		{"agent is not an authority", LaunchTerminal{
			Outcome: OutcomeRejected, AuthorizedBy: "agent:me",
			Reason: "no", DecidedAt: "2026-12-18T20:00:00Z",
		}, true},
		{"delivered with non-delivery outcome", LaunchTerminal{Outcome: OutcomeRejected, Delivered: true}, true},
		{"unknown outcome", LaunchTerminal{Outcome: "done", Delivered: true}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateTerminal(tc.terminal)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidateTerminal(%+v) error = %v, want error %t", tc.terminal, err, tc.wantErr)
			}
		})
	}
}

// A lease-suspended ticket whose Hartebeest process is still alive is not
// requeued beside it: that process retries the lease itself.
func TestResumeLeaseWaitsLeavesALiveProcessAlone(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	entry := enqueueRoute(t, queue, writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil), nil)
	queue.MarkLeasePending(entry.Ticket, 4242, "planned", StateKindWork,
		[]string{"build:global"}, "", "", 0, "lease pending")
	if moved := queue.ResumeLeaseWaits(map[string]bool{}); len(moved) != 0 {
		t.Fatalf("a live lease wait was requeued: %v", moved)
	}
	got := queue.entries[entry.Ticket]
	if got.Status != LaunchStatusSuspended || got.Suspension == nil || got.Suspension.Reason != SuspensionLease {
		t.Fatalf("entry = %+v, want the lease suspension intact", got)
	}
}

// A suspended route resumes with the authorised decision, not as a new route.
func TestDecisionFileResumesASuspendedRoute(t *testing.T) {
	queue := openTestQueue(t, t.TempDir(), func() time.Time { return time.Now() })
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"closed"}, nil)
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: route})
	if err != nil {
		t.Fatal(err)
	}
	queue.MarkSuspended(entry.Ticket, 0, "planned", StateKindWork, LaunchSuspension{
		Reason: SuspensionQuestion, Question: "Which option?", Finding: "needs a decision",
	})
	decision := writeDecisionFile(t, t.TempDir(), `{"v":1,"decision":"answer","question":"Which option?","answer":"A"}`+"\n")
	resumed, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: route, DecisionFile: decision})
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Status != LaunchStatusQueued || resumed.Suspension != nil || resumed.DecisionFile != decision {
		t.Fatalf("resumed = %+v, want a queued route carrying the decision file", resumed)
	}
}

// A route resume passes the decision file to `hartebeest run --route`.
func TestDecisionFileIsPassedToHartebeestRouteRun(t *testing.T) {
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"closed"}, nil)
	decision := writeDecisionFile(t, t.TempDir(), `{"v":1,"decision":"answer","question":"Q","answer":"A"}`+"\n")
	argsFile := filepath.Join(t.TempDir(), "args")
	script := filepath.Join(t.TempDir(), "hartebeest")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsFile + "\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	controller := NewHartebeestController(nil, &fakeRegistry{}, script,
		"host", "run", 50*time.Millisecond, time.Second, nil)
	controller.SetLeaseInspector(filepath.Dir(route), nil)
	_, _ = controller.Start(context.Background(), HartebeestStart{Route: route, DecisionFile: decision})
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("the fake hartebeest never ran: %v", err)
	}
	arguments := strings.Split(strings.TrimSpace(string(raw)), "\n")
	found := false
	for index := 0; index+1 < len(arguments); index++ {
		if arguments[index] == "--decision-file" && arguments[index+1] == decision {
			found = true
		}
	}
	if !found || arguments[0] != "run" {
		t.Fatalf("route args = %q, want run --decision-file %s", arguments, decision)
	}
}

// A non-delivery terminal with no decidedAt is completed with the queue clock's
// instant; validation must run after that fill, not before it.
func TestMarkTerminalFillsTheDecisionInstant(t *testing.T) {
	queue := openTestQueue(t, t.TempDir(), func() time.Time { return time.Now() })
	runDir := writeLaunchRun(t, t.TempDir(), "planned", []string{"closed"}, nil)
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir})
	if err != nil {
		t.Fatal(err)
	}
	queue.MarkTerminal(entry.Ticket, "closed", StateKindTerminal, LaunchTerminal{
		Outcome: OutcomeWithdrawn, Delivered: false,
		AuthorizedBy: "human:operator", Reason: "scope withdrawn",
	}, queue.now())
	got := queue.entries[entry.Ticket]
	if got.Status != LaunchStatusTerminal || got.Terminal == nil || got.Terminal.DecidedAt == "" {
		t.Fatalf("terminal = %+v, want a completed terminal with decidedAt", got.Terminal)
	}
}

// A suspension recorded before any machine state (authoring refusal or a
// missing workflow) must survive queue recovery unchanged; Oribi must accept
// the same shape.
func TestSuspendedTicketWithNoStateSurvivesRecovery(t *testing.T) {
	storage := t.TempDir()
	writeRawQueue(t, storage, map[string]any{
		"version": 2, "ticket": 1, "idempotencyKey": "author:/checkout:prompt",
		"kind": LaunchKindAuthor, "path": "/checkout", "issue": "owner/project#1",
		"status": LaunchStatusSuspended,
		"suspension": map[string]any{
			"reason": SuspensionDecision, "since": "2026-12-21T10:00:00Z",
			"question": "The route planner refused the request; inspect the refusal.",
			"finding":  "scope not executable",
		},
		"requestedAt": "2026-12-21T09:00:00Z", "blockers": []string{},
	})
	queue, err := OpenLaunchQueue(storage, "", time.Now, nil)
	if err != nil {
		t.Fatalf("recovery refused a suspended ticket with no state: %v", err)
	}
	entry := queue.entries[1]
	if entry.Status != LaunchStatusSuspended || entry.State != "" || entry.Suspension == nil {
		t.Fatalf("recovered = %+v, want the same state-less suspension", entry)
	}
}

func TestLeaseQueueSuspensionValidation(t *testing.T) {
	valid := LaunchSuspension{
		Reason: SuspensionLease, Since: "2026-12-18T18:00:00Z",
		Lease: &LeaseSuspension{
			Pending: []string{"build:global"}, TicketID: "tkt_queue", Position: 1,
			WaitersAhead: 2, TicketExpiresAt: "2026-12-18T18:15:00Z",
		},
	}
	if err := ValidateSuspension(valid); err != nil {
		t.Fatalf("valid queue suspension refused: %v", err)
	}
	for name, mutate := range map[string]func(*LeaseSuspension){
		"bad ticket expiry": func(lease *LeaseSuspension) { lease.TicketExpiresAt = "soon" },
		"negative position": func(lease *LeaseSuspension) { lease.Position = -1 },
		"negative waiters":  func(lease *LeaseSuspension) { lease.WaitersAhead = -1 },
	} {
		lease := *valid.Lease
		mutate(&lease)
		bad := valid
		bad.Lease = &lease
		if err := ValidateSuspension(bad); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
}

// Hartebeest's machine-declared suspending edge writes a dependency suspension
// at the state where it parked (disposition); Eland imports it as a dependency
// wait without changing state/stateKind or reclaiming the ticket until the
// dependency reaches its wake condition.
func TestDependencyParkedWorkflowIsImportedInPlace(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "disposition", []string{"delivered"}, nil)
	queue := openTestQueue(t, storage, now)
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1"})
	if err != nil {
		t.Fatal(err)
	}
	writeWorkflowFile(t, runDir, map[string]any{
		"v": 2, "run": filepath.Base(runDir), "state": "disposition", "stateKind": StateKindHolding,
		"status": "suspended",
		"suspension": map[string]any{
			"reason": SuspensionDependency, "since": now().Format(time.RFC3339Nano),
			"finding":    "waiting for the external tool",
			"dependency": map[string]any{"dependsOn": "owner/dependency#7", "wakeWhen": WakeWhenTerminal},
		},
	})
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, &fakeLaunchStarter{}, now, 3, time.Second, time.Second)
	scheduler.applyWorkflowSnapshot(entry, mustWorkflowSnapshot(t, runDir), 0, now())
	got := queue.entries[entry.Ticket]
	if got.Status != LaunchStatusSuspended || got.State != "disposition" || got.StateKind != StateKindHolding ||
		got.Suspension == nil || got.Suspension.Reason != SuspensionDependency ||
		got.Suspension.Dependency == nil || got.Suspension.Dependency.DependsOn != "owner/dependency#7" ||
		got.Suspension.Dependency.WakeWhen != WakeWhenTerminal {
		t.Fatalf("parked entry = %+v, want a dependency suspension at disposition", got)
	}
	if got.PID != 0 || got.Terminal != nil {
		t.Fatalf("parked entry process/terminal = pid %d terminal %+v", got.PID, got.Terminal)
	}
	if claimed, ok, err := queue.ClaimNext(now(), map[string]bool{}); err != nil || ok {
		t.Fatalf("dependency-parked ticket was claimed: %+v ok=%t err=%v", claimed, ok, err)
	}
	if moved := queue.EvaluateDependencies(func(string) (string, string, bool, error) {
		return LaunchStatusTerminal, OutcomeDelivered, true, nil
	}); len(moved) != 1 || moved[0] != entry.Ticket {
		t.Fatalf("moved = %v, want ticket %d after dependency terminal", moved, entry.Ticket)
	}
	if got := queue.entries[entry.Ticket]; got.Status != LaunchStatusQueued || got.Suspension != nil ||
		got.State != "disposition" || got.StateKind != StateKindHolding {
		t.Fatalf("requeued entry = %+v, want queued at disposition", got)
	}
}
