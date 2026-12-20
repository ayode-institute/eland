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

func activeIssueTickets(entries []LaunchEntry, issue string) []LaunchEntry {
	active := make([]LaunchEntry, 0)
	for _, entry := range entries {
		if entry.Issue == issue && activeLaunchState(entry.State) {
			active = append(active, entry)
		}
	}
	return active
}

// Two paths for one issue are one admission while the first ticket is active.
// An explicit new attempt supersedes the old ticket in the same transition.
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
		t.Fatalf("second path enqueue = %+v created=%v err=%v, want the active ticket %d", second, created, err, first.Ticket)
	}
	if active := activeIssueTickets(queue.Entries(), issue); len(active) != 1 || active[0].Ticket != first.Ticket {
		t.Fatalf("active tickets = %+v, want only ticket %d", active, first.Ticket)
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
	if superseded.State != LaunchAbandoned || superseded.AbandonedBy != "policy:superseded" ||
		!strings.Contains(superseded.AbandonReason, "ticket") {
		t.Fatalf("superseded ticket = %+v", superseded)
	}
	active := activeIssueTickets(queue.Entries(), issue)
	if len(active) != 1 || active[0].Ticket != third.Ticket || active[0].Path != secondPath {
		t.Fatalf("active tickets after new attempt = %+v", active)
	}
}

// A terminal route settles the issue's other active tickets in the same
// transition: completed when the route completed, abandoned with the decision's
// actor and reason otherwise.
func TestLaunchQueueTerminalSettlesIssueTickets(t *testing.T) {
	for _, tc := range []struct {
		name      string
		workflow  map[string]any
		wantState string
		wantActor string
	}{
		{
			name:      "completed",
			workflow:  map[string]any{"v": 1, "state": "completed"},
			wantState: LaunchCompleted,
		},
		{
			name: "abandoned",
			workflow: map[string]any{
				"v": 1, "state": "abandoned", "abandonedBy": "human:operator",
				"abandonReason": "scope withdrawn", "decidedAt": "2026-12-18T18:00:00Z",
			},
			wantState: LaunchAbandoned,
			wantActor: "human:operator",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			storage := t.TempDir()
			_, now := launchClock(t)
			runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
			writeRawQueue(t, storage,
				map[string]any{"version": 1, "ticket": 1, "idempotencyKey": "run:/a", "kind": "run",
					"path": "/a", "runDir": runDir, "issue": "owner/project#1", "state": "queued",
					"requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
				map[string]any{"version": 1, "ticket": 2, "idempotencyKey": "run:/b", "kind": "run",
					"path": "/b", "runDir": "/b", "issue": "owner/project#1", "state": "needs-human",
					"question": "Continue?", "requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
			)
			queue := openTestQueue(t, storage, now)
			writeWorkflowFile(t, runDir, tc.workflow)
			scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, &fakeLaunchStarter{}, now, 3, 0, 0)
			scheduler.settleExited(queue.entries[1], now())

			for _, ticket := range []uint64{1, 2} {
				entry := queue.entries[ticket]
				if entry.State != tc.wantState {
					t.Fatalf("ticket %d = %+v, want state %s", ticket, entry, tc.wantState)
				}
				if tc.wantActor != "" && entry.AbandonedBy != tc.wantActor {
					t.Fatalf("ticket %d abandonedBy = %q, want %q", ticket, entry.AbandonedBy, tc.wantActor)
				}
			}
			if got := queue.entries[2].Action; got != "settled" {
				t.Fatalf("settled ticket action = %q", got)
			}
			if active := activeIssueTickets(queue.Entries(), "owner/project#1"); len(active) != 0 {
				t.Fatalf("active tickets after terminal route = %+v", active)
			}
		})
	}
}

// An issue whose leaf records a terminal state is refused without an explicit
// re-open; the refusal names the state and the ticket that recorded it.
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
	writeWorkflowFile(t, filepath.Join(storage, "project", "1"), map[string]any{"v": 1, "state": "completed"})
	secondPath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "second.json"), "planned", []string{"delivered"}, nil)
	// The leaf can be terminal before the queue row is settled; the active
	// ticket for the issue is still the ticket that recorded it.
	_, created, err = queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: secondPath, Issue: issue})
	if err == nil || created || !strings.Contains(err.Error(), "ticket 1") {
		t.Fatalf("enqueue against an unsettled terminal leaf = created:%v err:%v", created, err)
	}
	queue.MarkDone(entry.Ticket, "route reached terminal state completed", now())

	_, created, err = queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: secondPath, Issue: issue})
	if err == nil || created {
		t.Fatalf("enqueue after terminal = created:%v err:%v, want a refusal", created, err)
	}
	for _, want := range []string{"completed", "ticket 1", "re-open"} {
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
	if reopened.Ticket == entry.Ticket || reopened.State != LaunchQueued {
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
	writeWorkflowFile(t, filepath.Dir(firstPath), map[string]any{"v": 1, "state": "abandoned",
		"abandonedBy": "human:operator", "abandonReason": "scope withdrawn",
		"decidedAt": "2026-12-18T18:00:00Z"})

	secondPath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "second.json"), "planned", []string{"delivered"}, nil)
	_, created, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: secondPath, Issue: issue})
	if err == nil || created {
		t.Fatalf("enqueue after terminal route state = created:%v err:%v, want a refusal", created, err)
	}
	for _, want := range []string{"abandoned", "ticket 1", "re-open"} {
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
	writeWorkflowFile(t, filepath.Join(storage, "project", "1"), map[string]any{"v": 1, "state": "completed"})

	starter := &fakeLaunchStarter{}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, 0, 0)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls := starter.called(); len(calls) != 0 {
		t.Fatalf("a terminal issue was started: %+v", calls)
	}
	if got := queue.entries[entry.Ticket]; got.State != LaunchCompleted {
		t.Fatalf("ticket = %+v, want completed", got)
	}
	if active := activeIssueTickets(queue.Entries(), issue); len(active) != 0 {
		t.Fatalf("active tickets after terminal scan = %+v", active)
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
// Entries/Status report the settled rows with their terminal state.
func TestLaunchQueueSettlementIsAppendOnlyAndReported(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	writeRawQueue(t, storage,
		map[string]any{"version": 1, "ticket": 1, "idempotencyKey": "run:/a", "kind": "run",
			"path": "/a", "issue": "owner/project#1", "state": "queued",
			"requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
		map[string]any{"version": 1, "ticket": 2, "idempotencyKey": "run:/b", "kind": "run",
			"path": "/b", "issue": "owner/project#1", "state": "failed", "lastError": "refused",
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

	queue.MarkDone(1, "route reached terminal state completed", now())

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
		if got := byTicket[1].State; got != LaunchCompleted {
			t.Fatalf("ticket 1 state = %q, want completed", got)
		}
		if got := byTicket[2].State; got != LaunchCompleted || byTicket[2].Action != "settled" {
			t.Fatalf("ticket 2 = %+v, want a reported settled row", byTicket[2])
		}
	}
}
