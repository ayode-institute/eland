// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func unfinishedIssueTickets(entries []LaunchEntry, issue string) []LaunchEntry {
	active := make([]LaunchEntry, 0)
	for _, entry := range entries {
		if entry.Issue == issue && !terminalLaunchStatus(entry.Status) {
			active = append(active, entry)
		}
	}
	return active
}

// Two paths for one issue are one admission while the first ticket is
// unfinished. An explicit new attempt supersedes the old ticket in the same
// transition.
func TestLaunchQueueIssueScopedAdmissionAcrossPaths(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	issue := "owner/project#1"
	firstPath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "first.json"), "planned", []string{"delivered"}, nil)
	secondPath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "second.json"), "planned", []string{"delivered"}, nil)

	first, created, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: firstPath, Issue: issue})
	if err != nil || !created {
		t.Fatalf("first enqueue = %+v created=%v err=%v", first, created, err)
	}
	second, created, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: secondPath, Issue: issue})
	if err != nil {
		t.Fatal(err)
	}
	if created || second.Ticket != first.Ticket || second.Path != firstPath {
		t.Fatalf("second path enqueue = %+v created=%v err=%v, want the unfinished ticket %d", second, created, err, first.Ticket)
	}
	if active := unfinishedIssueTickets(queue.Entries(), issue); len(active) != 1 || active[0].Ticket != first.Ticket {
		t.Fatalf("unfinished tickets = %+v, want only ticket %d", active, first.Ticket)
	}

	third, created, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRoute, Path: secondPath, Issue: issue, NewAttempt: true,
	})
	if err != nil || !created {
		t.Fatalf("new attempt = %+v created=%v err=%v", third, created, err)
	}
	if third.Ticket == first.Ticket {
		t.Fatalf("new attempt reused ticket %d", first.Ticket)
	}
	superseded := queue.entries[first.Ticket]
	if superseded.Status != LaunchStatusTerminal || superseded.Terminal == nil ||
		superseded.Terminal.Outcome != OutcomeSuperseded ||
		superseded.Terminal.AuthorizedBy != "policy:superseded" ||
		!strings.Contains(superseded.Terminal.Reason, "ticket") {
		t.Fatalf("superseded ticket = %+v", superseded)
	}
	active := unfinishedIssueTickets(queue.Entries(), issue)
	if len(active) != 1 || active[0].Ticket != third.Ticket || active[0].Path != secondPath {
		t.Fatalf("unfinished tickets after new attempt = %+v", active)
	}
}

// A terminal route settles the issue's other unfinished tickets in the same
// transition. The ticket whose run wrote the terminal keeps the true outcome;
// every other unfinished ticket is superseded.
func TestLaunchQueueTerminalSettlesIssueTickets(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	writeRawQueue(t, storage,
		map[string]any{"version": 2, "ticket": 1, "idempotencyKey": "run:/a", "kind": "run",
			"path": "/a", "runDir": runDir, "issue": "owner/project#1", "status": "queued",
			"requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
		map[string]any{"version": 2, "ticket": 2, "idempotencyKey": "run:/b", "kind": "run",
			"path": "/b", "runDir": "/b", "issue": "owner/project#1", "status": "suspended",
			"state": "planned", "stateKind": "work",
			"suspension": map[string]any{"reason": "question", "question": "Continue?",
				"finding": "waiting for a decision"},
			"requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
	)
	queue := openTestQueue(t, storage, now)
	writeWorkflowFile(t, runDir, map[string]any{
		"v": 2, "run": filepath.Base(runDir), "state": "closed", "stateKind": "terminal",
		"status": "terminal",
		"terminal": map[string]any{
			"outcome": "delivered", "delivered": true, "decidedAt": "2026-12-18T18:00:00Z",
		},
	})
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, &fakeLaunchStarter{}, now, 3, 0, 0)
	scheduler.settleExited(queue.entries[1], now())

	owner := queue.entries[1]
	if owner.Status != LaunchStatusTerminal || owner.Terminal == nil || owner.Terminal.Outcome != OutcomeDelivered {
		t.Fatalf("owner ticket = %+v, want terminal delivered", owner)
	}
	settled := queue.entries[2]
	if settled.Status != LaunchStatusTerminal || settled.Terminal == nil ||
		settled.Terminal.Outcome != OutcomeSuperseded || settled.Action != "settled" {
		t.Fatalf("settled ticket = %+v, want a superseded terminal", settled)
	}
	if active := unfinishedIssueTickets(queue.Entries(), "owner/project#1"); len(active) != 0 {
		t.Fatalf("unfinished tickets after terminal route = %+v", active)
	}
}

// An issue whose leaf records a terminal status is refused without an explicit
// re-open; the refusal names the state, outcome and the ticket that recorded it.
func TestLaunchQueueRefusesEnqueueAfterTerminal(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	issue := "owner/project#1"
	firstPath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "first.json"), "planned", []string{"delivered"}, nil)
	entry, created, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: firstPath, Issue: issue})
	if err != nil || !created {
		t.Fatalf("first enqueue = %+v created=%v err=%v", entry, created, err)
	}
	writeWorkflowFile(t, filepath.Join(storage, "project", "1"), map[string]any{
		"v": 2, "run": "whatever", "state": "closed", "stateKind": "terminal",
		"status": "terminal",
		"terminal": map[string]any{
			"outcome": "delivered", "delivered": true, "decidedAt": "2026-12-18T18:00:00Z",
		},
	})
	secondPath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "second.json"), "planned", []string{"delivered"}, nil)
	// The leaf can be terminal before the queue row is settled; the unfinished
	// ticket for the issue is still the ticket that recorded it.
	_, created, err = queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: secondPath, Issue: issue})
	if err == nil || created || !strings.Contains(err.Error(), "ticket 1") {
		t.Fatalf("enqueue against an unsettled terminal leaf = created:%v err:%v", created, err)
	}
	queue.MarkTerminal(entry.Ticket, "closed", StateKindTerminal,
		LaunchTerminal{Outcome: OutcomeDelivered, Delivered: true, DecidedAt: "2026-12-18T18:00:00Z"}, now())

	_, created, err = queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: secondPath, Issue: issue})
	if err == nil || created {
		t.Fatalf("enqueue after terminal = created:%v err:%v, want a refusal", created, err)
	}
	for _, want := range []string{"closed", "delivered", "ticket 1", "re-open"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal %q does not name %q", err, want)
		}
	}

	reopened, created, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRoute, Path: secondPath, Issue: issue, Reopen: true,
	})
	if err != nil || !created {
		t.Fatalf("re-open = %+v created=%v err=%v", reopened, created, err)
	}
	if reopened.Ticket == entry.Ticket || reopened.Status != LaunchStatusQueued {
		t.Fatalf("reopened entry = %+v", reopened)
	}
}

// A route directory's own state/workflow.json is enough to record a terminal
// leaf even when it has no planning receipt.
func TestLaunchQueueRefusesEnqueueAfterTerminalRouteState(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	issue := "owner/project#1"
	firstPath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "first.json"), "planned", []string{"delivered"}, nil)
	enqueueRouteForIssue(t, queue, firstPath, issue, nil)
	writeWorkflowFile(t, filepath.Dir(firstPath), map[string]any{
		"v": 2, "run": filepath.Base(filepath.Dir(firstPath)), "state": "closed", "stateKind": "terminal",
		"status": "terminal",
		"terminal": map[string]any{
			"outcome": "rejected", "delivered": false, "authorizedBy": "human:operator",
			"reason": "scope withdrawn", "decidedAt": "2026-12-18T18:00:00Z",
		},
	})

	secondPath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "second.json"), "planned", []string{"delivered"}, nil)
	_, created, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: secondPath, Issue: issue})
	if err == nil || created {
		t.Fatalf("enqueue after terminal route state = created:%v err:%v, want a refusal", created, err)
	}
	for _, want := range []string{"closed", "rejected", "ticket 1", "re-open"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal %q does not name %q", err, want)
		}
	}
}

// A terminal leaf stops a queued ticket from starting on the next scan; an
// explicit re-open is the one ticket that may still start.
func TestLaunchQueueDoesNotStartAfterTerminalLeaf(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	issue := "owner/project#1"
	firstPath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "first.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, firstPath, issue, nil)
	writeWorkflowFile(t, filepath.Join(storage, "project", "1"), map[string]any{
		"v": 2, "run": filepath.Base(filepath.Dir(firstPath)), "state": "closed", "stateKind": "terminal",
		"status": "terminal",
		"terminal": map[string]any{
			"outcome": "delivered", "delivered": true, "decidedAt": "2026-12-18T18:00:00Z",
		},
	})

	starter := &fakeLaunchStarter{}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, 0, 0)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls := starter.called(); len(calls) != 0 {
		t.Fatalf("a terminal issue was started: %+v", calls)
	}
	if got := queue.entries[entry.Ticket]; got.Status != LaunchStatusTerminal ||
		got.Terminal == nil || got.Terminal.Outcome != OutcomeDelivered {
		t.Fatalf("ticket = %+v, want terminal delivered", got)
	}
	if active := unfinishedIssueTickets(queue.Entries(), issue); len(active) != 0 {
		t.Fatalf("unfinished tickets after terminal scan = %+v", active)
	}

	secondPath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "second.json"), "planned", []string{"delivered"}, nil)
	reopened, created, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRoute, Path: secondPath, Issue: issue, Reopen: true,
	})
	if err != nil || !created {
		t.Fatalf("re-open = %+v created=%v err=%v", reopened, created, err)
	}
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := starter.called()
	if len(calls) != 1 || calls[0].Route != secondPath {
		t.Fatalf("re-opened calls = %+v, want route %s", calls, secondPath)
	}
}

// Settlement appends a new row per ticket; the earlier rows are untouched, and
// Entries/Status report the settled rows with their terminal.
func TestLaunchQueueSettlementIsAppendOnlyAndReported(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	writeRawQueue(t, storage,
		map[string]any{"version": 2, "ticket": 1, "idempotencyKey": "run:/a", "kind": "run",
			"path": "/a", "issue": "owner/project#1", "status": "queued",
			"requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
		map[string]any{"version": 2, "ticket": 2, "idempotencyKey": "run:/b", "kind": "run",
			"path": "/b", "issue": "owner/project#1", "status": "suspended",
			"state": "planned", "stateKind": "work",
			"suspension":  map[string]any{"reason": "failure", "finding": "refused"},
			"requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
	)
	queue := openTestQueue(t, storage, now)
	before, err := os.ReadFile(PendingLeasesPath(storage))
	if err != nil {
		t.Fatal(err)
	}
	beforeLines := strings.Split(strings.TrimSpace(string(before)), "\n")
	if len(beforeLines) != 2 {
		t.Fatalf("before rows = %d", len(beforeLines))
	}

	queue.MarkTerminal(1, "closed", StateKindTerminal,
		LaunchTerminal{Outcome: OutcomeDelivered, Delivered: true, DecidedAt: "2026-12-18T18:00:00Z"}, now())

	after, err := os.ReadFile(PendingLeasesPath(storage))
	if err != nil {
		t.Fatal(err)
	}
	afterLines := strings.Split(strings.TrimSpace(string(after)), "\n")
	if len(afterLines) != 4 {
		t.Fatalf("after rows = %d, want the two original rows plus one per settled ticket", len(afterLines))
	}
	for index, line := range beforeLines {
		if afterLines[index] != line {
			t.Fatalf("row %d was rewritten:\nbefore %s\nafter  %s", index+1, line, afterLines[index])
		}
	}
	if !strings.Contains(afterLines[3], `"action":"settled"`) || !strings.Contains(afterLines[3], `"ticket":2`) {
		t.Fatalf("settlement row = %s", afterLines[3])
	}

	for _, entries := range [][]LaunchEntry{queue.Entries(), queue.Status().Entries} {
		byTicket := map[uint64]LaunchEntry{}
		for _, entry := range entries {
			byTicket[entry.Ticket] = entry
		}
		if got := byTicket[1]; got.Status != LaunchStatusTerminal || got.Terminal == nil || got.Terminal.Outcome != OutcomeDelivered {
			t.Fatalf("ticket 1 = %+v, want terminal delivered", got)
		}
		if got := byTicket[2]; got.Status != LaunchStatusTerminal || got.Terminal == nil ||
			got.Terminal.Outcome != OutcomeSuperseded || got.Action != "settled" {
			t.Fatalf("ticket 2 = %+v, want a reported settled row", got)
		}
	}
}
