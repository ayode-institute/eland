// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"encoding/json"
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

func TestLaunchQueueLegacyRecoveryMapsCanonicalStates(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	writeRawQueue(t, storage,
		map[string]any{"version": 1, "ticket": 1, "idempotencyKey": "run:/a", "kind": "run", "path": "/a", "state": "pending", "requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
		map[string]any{"version": 1, "ticket": 2, "idempotencyKey": "run:/b", "kind": "run", "path": "/b", "state": "running", "requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
		map[string]any{"version": 1, "ticket": 3, "idempotencyKey": "run:/c", "kind": "run", "path": "/c", "state": "lease-pending", "requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
		map[string]any{"version": 1, "ticket": 4, "idempotencyKey": "run:/d", "kind": "run", "path": "/d", "state": "done", "requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
		map[string]any{"version": 1, "ticket": 5, "idempotencyKey": "run:/e", "kind": "run", "path": "/e", "state": "cancelled", "requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
	)
	queue, err := OpenLaunchQueue(storage, storage, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	entries := queue.Status().Entries
	if len(entries) != 5 {
		t.Fatalf("entries = %+v, want every ticket including the settled rows", entries)
	}
	byTicket := map[uint64]LaunchEntry{}
	for _, entry := range entries {
		byTicket[entry.Ticket] = entry
	}
	if e := byTicket[1]; e.State != LaunchQueued || e.LegacyState != "pending" {
		t.Fatalf("ticket 1 = %+v", e)
	}
	if e := byTicket[2]; e.State != LaunchActive || e.Phase != "running" || e.LegacyState != "running" {
		t.Fatalf("ticket 2 = %+v", e)
	}
	if e := byTicket[3]; e.State != LaunchWaitingForLease || e.LegacyState != "lease-pending" {
		t.Fatalf("ticket 3 = %+v", e)
	}
	all := queue.entries
	if all[4].State != LaunchCompleted || all[4].LegacyState != "done" {
		t.Fatalf("ticket 4 = %+v", all[4])
	}
	if all[5].State != LaunchAbandoned || all[5].AuthorityError == "" {
		t.Fatalf("ticket 5 = %+v, want abandoned with an authority error", all[5])
	}
}

func TestCancelRequiresAnAuthorizedActor(t *testing.T) {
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
	if cancelled.State != LaunchAbandoned || cancelled.AbandonedBy != "human:operator" ||
		cancelled.AbandonReason != "scope withdrawn" || cancelled.DecidedAt == "" {
		t.Fatalf("cancelled = %+v", cancelled)
	}
}

func TestNeedsHumanIsNotClaimed(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	entry := enqueueRoute(t, queue, writeLaunchRoute(t, filepath.Join(t.TempDir(), "nh.json"), "planned", []string{"delivered"}, nil), nil)
	queue.MarkNeedsHuman(entry.Ticket, "Which option?", "finding-1", "decision required")
	claimed, ok, err := queue.ClaimNext(now(), map[string]bool{})
	if err != nil || ok {
		t.Fatalf("needs-human was claimed: %+v ok=%t err=%v", claimed, ok, err)
	}
	status := queue.Status().Entries
	if len(status) != 1 || status[0].State != LaunchNeedsHuman || status[0].Question != "Which option?" {
		t.Fatalf("queue = %+v", status)
	}
}

func TestWorkflowSnapshotOverridesQueueState(t *testing.T) {
	for _, tc := range []struct {
		name      string
		document  map[string]any
		wantState string
		wantError string
	}{
		{"completed", map[string]any{"v": 1, "state": "completed"}, LaunchCompleted, ""},
		{"failed", map[string]any{"v": 1, "state": "failed", "lastError": "launch refused"}, LaunchFailed, "launch refused"},
		{"needs-human", map[string]any{"v": 1, "state": "needs-human", "question": "Continue?", "finding": "F1"}, LaunchNeedsHuman, ""},
		{"waiting", map[string]any{"v": 1, "state": "waiting-for-lease", "pendingLease": []string{"build:global"}, "heldBy": "hartebeest:#9", "expiresAt": "2026-12-18T20:00:00Z", "retryCount": 2}, LaunchWaitingForLease, ""},
		{"abandoned", map[string]any{"v": 1, "state": "abandoned", "abandonedBy": "human:operator", "abandonReason": "scope", "decidedAt": "2026-12-18T20:00:00Z"}, LaunchAbandoned, ""},
		{"unauthorized abandoned", map[string]any{"v": 1, "state": "abandoned", "abandonReason": "scope", "decidedAt": "2026-12-18T20:00:00Z"}, LaunchNeedsHuman, "abandonedBy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			storage := t.TempDir()
			clock, now := launchClock(t)
			runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
			queue := openTestQueue(t, storage, now)
			entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1", RequiredResources: []string{"build:global"}})
			if err != nil {
				t.Fatal(err)
			}
			// The writer publishes its terminal record when the run exits, after
			// admission; enqueueing a pre-finished leaf is refused separately.
			writeWorkflowFile(t, runDir, tc.document)
			scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, &fakeLaunchStarter{}, now, 3, time.Second, time.Second)
			scheduler.settleExited(entry, now())
			got := queue.entries[entry.Ticket]
			if got.State != tc.wantState {
				t.Fatalf("state = %q, want %q (%+v)", got.State, tc.wantState, got)
			}
			if tc.wantError != "" && !strings.Contains(got.LastError+got.AuthorityError, tc.wantError) {
				t.Fatalf("error = %q/%q, want %q", got.LastError, got.AuthorityError, tc.wantError)
			}
			if tc.name == "waiting" {
				if len(got.PendingLease) != 1 || got.HeldBy != "hartebeest:#9" || got.RetryCount != 2 {
					t.Fatalf("waiting attributes = %+v", got)
				}
			}
			_ = clock
		})
	}
}

func TestLaunchQueueRecoversCanonicalStatesWithoutDuplicatingALiveRun(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	writeRawQueue(t, storage,
		map[string]any{"version": 1, "ticket": 1, "idempotencyKey": "run:/a", "kind": "run", "path": "/a", "state": "queued", "requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
		map[string]any{"version": 1, "ticket": 2, "idempotencyKey": "run:/b", "kind": "run", "path": "/b", "state": "active", "phase": "running", "pid": 4242, "requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
		map[string]any{"version": 1, "ticket": 3, "idempotencyKey": "run:/c", "kind": "run", "path": "/c", "state": "waiting-for-lease", "requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{"build:global"}},
		map[string]any{"version": 1, "ticket": 4, "idempotencyKey": "run:/d", "kind": "run", "path": "/d", "state": "needs-human", "question": "Continue?", "requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
		map[string]any{"version": 1, "ticket": 5, "idempotencyKey": "run:/e", "kind": "run", "path": "/e", "state": "failed", "lastError": "refused", "requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
	)
	queue, err := OpenLaunchQueue(storage, storage, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	entries := queue.Status().Entries
	if len(entries) != 5 {
		t.Fatalf("entries = %+v, want five active canonical states", entries)
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		seen[entry.State] = true
	}
	for _, want := range []string{LaunchQueued, LaunchActive, LaunchWaitingForLease, LaunchNeedsHuman, LaunchFailed} {
		if !seen[want] {
			t.Fatalf("missing %s in %+v", want, entries)
		}
	}
}

func TestWaitingForDependencyIsAdmittedAndNotClaimed(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "parked.json"), "planned", []string{"delivered"}, nil)
	entry, created, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRoute, Path: route, Issue: "owner/project#2",
		DependsOn: "owner/project#1", WakeWhen: "completed",
	})
	if err != nil || !created {
		t.Fatalf("enqueue = %+v created=%t err=%v", entry, created, err)
	}
	if entry.State != LaunchWaitingForDependency || entry.DependsOn != "owner/project#1" ||
		entry.WakeWhen != LaunchCompleted || entry.ParkedAt != now().UTC().Format(time.RFC3339Nano) {
		t.Fatalf("entry = %+v", entry)
	}
	if claimed, ok, err := queue.ClaimNext(now(), map[string]bool{}); err != nil || ok {
		t.Fatalf("dependency entry was claimed: %+v ok=%t err=%v", claimed, ok, err)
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
		{"owner/project#1", "", "owner/project#1", LaunchCompleted, false},
		{"ticket:4", "abandoned", "ticket:4", LaunchAbandoned, false},
		{"", "completed", "", "", true},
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

func TestDependencyCompletionRequeuesAndStartsTheEntry(t *testing.T) {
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
	starter := &fakeLaunchStarter{}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	queue.MarkDone(dependency.Ticket, "route reached terminal state delivered", now())
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := queue.entries[parked.Ticket]; got.State != LaunchActive {
		t.Fatalf("parked entry = %+v, want active after the dependency completed", got)
	}
	calls := starter.called()
	if len(calls) != 1 || calls[0].Route != second {
		t.Fatalf("starter calls = %+v, want the parked route restarted", calls)
	}
}

func TestAbandonedDependencyAsksForADecision(t *testing.T) {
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
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, &fakeLaunchStarter{}, now, 3, time.Second, time.Second)
	if err := queue.MarkAbandoned(dependency.Ticket, "human:operator", "scope withdrawn", now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := queue.entries[parked.Ticket]
	if got.State != LaunchNeedsHuman || !strings.Contains(got.Finding, "abandoned") {
		t.Fatalf("parked entry = %+v, want needs-human with the dependency reason", got)
	}
}

func TestFailedDependencyFailsTheEntry(t *testing.T) {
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
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, &fakeLaunchStarter{}, now, 3, time.Second, time.Second)
	queue.MarkFailed(dependency.Ticket, "launch refused", now())
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := queue.entries[parked.Ticket]
	if got.State != LaunchFailed || !strings.Contains(got.LastError, "failed") {
		t.Fatalf("parked entry = %+v, want failed with the dependency reason", got)
	}
}

func TestUnrecordedDependencyStaysParked(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "parked.json"), "planned", []string{"delivered"}, nil)
	parked, _, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRoute, Path: route, Issue: "owner/project#2", RequiredResources: []string{},
		DependsOn: "owner/project#99",
	})
	if err != nil {
		t.Fatal(err)
	}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, &fakeLaunchStarter{}, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := queue.entries[parked.Ticket]; got.State != LaunchWaitingForDependency {
		t.Fatalf("parked entry = %+v, want waiting-for-dependency while the dependency is unrecorded", got)
	}
}

func TestDependencyWorkflowRecordResolvesByIssue(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "parked.json"), "planned", []string{"delivered"}, nil)
	parked, _, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRoute, Path: route, Issue: "owner/project#2", RequiredResources: []string{},
		DependsOn: "owner/dependency#7",
	})
	if err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(storage, "dependency", "7", "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{"v": 1, "state": "completed"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "workflow.json"), append(body, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, &fakeLaunchStarter{}, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := queue.entries[parked.Ticket]; got.State != LaunchActive {
		t.Fatalf("parked entry = %+v, want active after the dependency's workflow record completed", got)
	}
}

func TestWaitingForDependencyRecoveryPreservesItsAttributes(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	writeRawQueue(t, storage,
		map[string]any{"version": 1, "ticket": 1, "idempotencyKey": "run:/a", "kind": "run", "path": "/a",
			"state": "waiting-for-dependency", "dependsOn": "owner/project#9", "wakeWhen": "completed",
			"parkedAt": "2026-12-18T17:00:00Z", "requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
		map[string]any{"version": 1, "ticket": 2, "idempotencyKey": "run:/b", "kind": "run", "path": "/b",
			"state": "lease pending", "requestedAt": "2026-12-18T18:00:00Z", "blockers": []string{}},
	)
	queue, err := OpenLaunchQueue(storage, storage, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	entry := queue.entries[1]
	if entry.State != LaunchWaitingForDependency || entry.DependsOn != "owner/project#9" ||
		entry.WakeWhen != LaunchCompleted || entry.ParkedAt != "2026-12-18T17:00:00Z" {
		t.Fatalf("dependency row = %+v", entry)
	}
	legacy := queue.entries[2]
	if legacy.State != LaunchWaitingForLease || legacy.LegacyState != "lease pending" {
		t.Fatalf("legacy lease row = %+v", legacy)
	}
}

func TestDependencyCannotNameTheEntryItself(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "parked.json"), "planned", []string{"delivered"}, nil)
	if _, _, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRoute, Path: route, Issue: "owner/project#2",
		DependsOn: "owner/project#2",
	}); err == nil || !strings.Contains(err.Error(), "itself") {
		t.Fatalf("a self-dependency was accepted: %v", err)
	}
}

func TestDependencyWaitWithoutADependencyAsksForADecision(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	entry := enqueueRoute(t, queue, writeLaunchRoute(t, filepath.Join(t.TempDir(), "parked.json"), "planned", []string{"delivered"}, nil), nil)
	queue.MarkWaitingForDependency(entry.Ticket, 0, "", "", "", "writer recorded a dependency wait")
	got := queue.entries[entry.Ticket]
	if got.State != LaunchNeedsHuman || got.Question == "" || got.Finding == "" {
		t.Fatalf("entry = %+v, want needs-human with the missing dependency named", got)
	}
}

func TestCancelAbandonsAParkedDependency(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "parked.json"), "planned", []string{"delivered"}, nil)
	entry, _, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRoute, Path: route, Issue: "owner/project#2",
		DependsOn: "owner/project#1",
	})
	if err != nil {
		t.Fatal(err)
	}
	cancelled, err := queue.Cancel(entry.Ticket, "human:operator", "scope withdrawn")
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.State != LaunchAbandoned || cancelled.AbandonedBy != "human:operator" {
		t.Fatalf("cancelled = %+v", cancelled)
	}
}
