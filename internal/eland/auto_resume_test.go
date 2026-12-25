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

func writeHartebeestJournal(t *testing.T, runDir string, rows ...map[string]any) {
	t.Helper()
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(runDir, "journal.jsonl")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		encoded, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(append(encoded, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func hartebeestStoppedRow(state, stepID, failure string) map[string]any {
	return map[string]any{
		"version": 1, "runId": "owner-project-1", "stepId": stepID, "state": state,
		"outcome": "stopped", "failure": failure, "reason": "agent declared dead",
		"at": "2026-12-18T18:00:00Z",
	}
}

func countQueueRows(t *testing.T, storage string) int {
	t.Helper()
	body, err := os.ReadFile(PendingLeasesPath(storage))
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
		if strings.TrimSpace(line) != "" {
			count++
		}
	}
	return count
}

func suspendInfrastructure(t *testing.T, queue *LaunchQueue, entry LaunchEntry, at time.Time) {
	t.Helper()
	queue.MarkSuspended(entry.Ticket, 0, "implementing", StateKindWork, LaunchSuspension{
		Reason: SuspensionFailure, Since: at.UTC().Format(time.RFC3339Nano),
		Finding: "reply refused: agent declared dead",
	})
}

// A transient infrastructure stop is requeued by the daemon watchdog after its
// bounded backoff; work failures and missing journals are not.
func TestAutoResumeInfrastructureFailure(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1"})
	if err != nil {
		t.Fatal(err)
	}
	writeHartebeestJournal(t, runDir,
		map[string]any{"version": 1, "outcome": "progress", "stepId": "implementing-1", "at": "2026-12-18T17:59:59Z"},
		hartebeestStoppedRow("implementing", "implementing-1", failureInfrastructure),
		map[string]any{"version": 1, "outcome": "decision", "at": "2026-12-18T18:00:01Z"},
	)
	suspendInfrastructure(t, queue, entry, *clock)
	if moved := queue.AutoResumeInfrastructure(*clock, 3, 15*time.Second); len(moved) != 0 {
		t.Fatalf("auto-resumed before the base backoff: %v", moved)
	}
	*clock = clock.Add(14 * time.Second)
	if moved := queue.AutoResumeInfrastructure(*clock, 3, 15*time.Second); len(moved) != 0 {
		t.Fatalf("auto-resumed one second early: %v", moved)
	}
	*clock = clock.Add(time.Second)
	moved := queue.AutoResumeInfrastructure(*clock, 3, 15*time.Second)
	if len(moved) != 1 || moved[0] != entry.Ticket {
		t.Fatalf("auto-resume moved = %v, want ticket %d", moved, entry.Ticket)
	}
	got, _ := queue.entryByTicket(entry.Ticket)
	if got.Status != LaunchStatusQueued || got.Suspension != nil || got.Action != autoResumeAction ||
		got.AutoResumeAttempts != 1 || got.AutoResumeAnchor != "implementing/implementing-1" ||
		got.LastAttemptAt != clock.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("auto-resumed entry = %+v", got)
	}

	// A work-caused failure at a later step is not auto-resumed.
	entry = got
	writeHartebeestJournal(t, runDir, hartebeestStoppedRow("reviewing", "reviewing-1", "work"))
	*clock = clock.Add(time.Hour)
	suspendInfrastructure(t, queue, entry, *clock)
	if moved := queue.AutoResumeInfrastructure(*clock, 3, 15*time.Second); len(moved) != 0 {
		t.Fatalf("a work failure was auto-resumed: %v", moved)
	}
}

func TestAutoResumeRequiresInfrastructureClassification(t *testing.T) {
	for name, rows := range map[string][]map[string]any{
		"missing journal": nil,
		"work failure":    {hartebeestStoppedRow("implementing", "implementing-1", "work")},
		"unclassified":    {hartebeestStoppedRow("implementing", "implementing-1", "")},
		"moved past stop": {
			hartebeestStoppedRow("implementing", "implementing-1", failureInfrastructure),
			map[string]any{"version": 1, "outcome": "completed", "stepId": "implementing-1", "state": "implementing"},
			map[string]any{"version": 1, "outcome": "routed", "fromState": "implementing", "toState": "reviewing"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			storage := t.TempDir()
			clock, now := launchClock(t)
			queue := openTestQueue(t, storage, now)
			runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
			entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1"})
			if err != nil {
				t.Fatal(err)
			}
			if rows != nil {
				writeHartebeestJournal(t, runDir, rows...)
			}
			suspendInfrastructure(t, queue, entry, *clock)
			*clock = clock.Add(time.Hour)
			if moved := queue.AutoResumeInfrastructure(*clock, 3, 15*time.Second); len(moved) != 0 {
				t.Fatalf("auto-resume moved = %v, want none", moved)
			}
			got, _ := queue.entryByTicket(entry.Ticket)
			if got.Status != LaunchStatusSuspended || got.Action == autoResumeAction {
				t.Fatalf("entry changed = %+v", got)
			}
		})
	}
}

func TestAutoResumeBackoffBudgetAndExpiry(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1"})
	if err != nil {
		t.Fatal(err)
	}
	writeHartebeestJournal(t, runDir, hartebeestStoppedRow("implementing", "implementing-1", failureInfrastructure))

	expectMove := func(wait time.Duration, wantAttempts int) {
		t.Helper()
		suspendInfrastructure(t, queue, entry, *clock)
		if moved := queue.AutoResumeInfrastructure(*clock, 3, 15*time.Second); len(moved) != 0 {
			t.Fatalf("moved before backoff %s", wait)
		}
		*clock = clock.Add(wait - time.Second)
		if moved := queue.AutoResumeInfrastructure(*clock, 3, 15*time.Second); len(moved) != 0 {
			t.Fatalf("moved one second before backoff %s", wait)
		}
		*clock = clock.Add(time.Second)
		moved := queue.AutoResumeInfrastructure(*clock, 3, 15*time.Second)
		if len(moved) != 1 || moved[0] != entry.Ticket {
			t.Fatalf("moved = %v, want ticket %d after %s", moved, entry.Ticket, wait)
		}
		got, _ := queue.entryByTicket(entry.Ticket)
		if got.AutoResumeAttempts != wantAttempts || got.Status != LaunchStatusQueued {
			t.Fatalf("after %s entry = %+v", wait, got)
		}
		entry = got
	}
	expectMove(15*time.Second, 1)
	// Return the ticket to the suspended state between simulated failures; the
	// next auto-resume is written by the scheduler in production.
	expectMove(60*time.Second, 2)
	expectMove(240*time.Second, 3)

	// The fourth infrastructure stop at the same state/step exhausts the budget
	// and leaves one exhaustion row, not another launch.
	suspendInfrastructure(t, queue, entry, *clock)
	rowsBefore := countQueueRows(t, storage)
	if moved := queue.AutoResumeInfrastructure(*clock, 3, 15*time.Second); len(moved) != 0 {
		t.Fatalf("auto-resumed past the attempt budget: %v", moved)
	}
	got, _ := queue.entryByTicket(entry.Ticket)
	if got.Status != LaunchStatusSuspended || got.Action != autoResumeExhaustedAction || got.AutoResumeAttempts != 3 {
		t.Fatalf("exhausted entry = %+v", got)
	}
	rowsAfter := countQueueRows(t, storage)
	if rowsAfter != rowsBefore+1 {
		t.Fatalf("exhaustion rows = %d, want %d", rowsAfter-rowsBefore, 1)
	}
	if moved := queue.AutoResumeInfrastructure(*clock, 3, 15*time.Second); len(moved) != 0 || countQueueRows(t, storage) != rowsAfter {
		t.Fatalf("repeated exhaustion changed state or rows")
	}

	// A fresh state/step has its own budget.
	writeHartebeestJournal(t, runDir, hartebeestStoppedRow("reviewing", "reviewing-1", failureInfrastructure))
	*clock = clock.Add(15 * time.Second)
	if moved := queue.AutoResumeInfrastructure(*clock, 3, 15*time.Second); len(moved) != 1 {
		t.Fatalf("a fresh step was not auto-resumed: %v", moved)
	}
	got, _ = queue.entryByTicket(entry.Ticket)
	if got.AutoResumeAttempts != 1 || got.AutoResumeAnchor != "reviewing/reviewing-1" {
		t.Fatalf("fresh step entry = %+v", got)
	}
}

// The scheduler watchdog resumes the same run in place, with no operator
// decision file, and never starts an authoring ticket from a failure.
func TestSchedulerAutoResumesInfrastructureStopInPlace(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1"})
	if err != nil {
		t.Fatal(err)
	}
	writeHartebeestJournal(t, runDir, hartebeestStoppedRow("implementing", "implementing-1", failureInfrastructure))
	suspendInfrastructure(t, queue, entry, *clock)
	starter := &fakeLaunchStarter{}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	scheduler.SetAutoResumePolicy(3, 15*time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls := starter.called(); len(calls) != 0 {
		t.Fatalf("started before backoff: %+v", calls)
	}
	*clock = clock.Add(15 * time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := starter.called()
	if len(calls) != 1 || calls[0].Run != runDir || calls[0].DecisionFile != "" {
		t.Fatalf("starter calls = %+v, want one in-place resume of %s", calls, runDir)
	}
	got, _ := queue.entryByTicket(entry.Ticket)
	if got.Status != LaunchStatusRunning || got.AutoResumeAttempts != 1 || got.AutoResumeAnchor != "implementing/implementing-1" {
		t.Fatalf("entry after watchdog = %+v", got)
	}
}

func TestSchedulerAutoResumeCanBeDisabled(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1"})
	if err != nil {
		t.Fatal(err)
	}
	writeHartebeestJournal(t, runDir, hartebeestStoppedRow("implementing", "implementing-1", failureInfrastructure))
	suspendInfrastructure(t, queue, entry, *clock)
	starter := &fakeLaunchStarter{}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	scheduler.SetAutoResumePolicy(0, 15*time.Second)
	*clock = clock.Add(time.Hour)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls := starter.called(); len(calls) != 0 {
		t.Fatalf("disabled watchdog started a run: %+v", calls)
	}
}

// A manual resume starts a fresh auto-resume budget and clears the anchor.
func TestResumeResetsAutoResumeBudget(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1"})
	if err != nil {
		t.Fatal(err)
	}
	writeHartebeestJournal(t, runDir, hartebeestStoppedRow("implementing", "implementing-1", failureInfrastructure))
	suspendInfrastructure(t, queue, entry, *clock)
	*clock = clock.Add(15 * time.Second)
	if moved := queue.AutoResumeInfrastructure(*clock, 3, 15*time.Second); len(moved) != 1 {
		t.Fatalf("first auto-resume moved = %v", moved)
	}
	entry, _ = queue.entryByTicket(entry.Ticket)
	*clock = clock.Add(time.Minute)
	queue.MarkSuspended(entry.Ticket, 0, "implementing", StateKindWork, LaunchSuspension{
		Reason: SuspensionFailure, Since: clock.UTC().Format(time.RFC3339Nano), Finding: "stopped again",
	})
	decision := writeDecisionFile(t, t.TempDir(), `{"decision":"repair"}`)
	resumed, created, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: entry.Issue, DecisionFile: decision})
	if err != nil || created {
		t.Fatalf("manual resume = %+v created=%v err=%v", resumed, created, err)
	}
	if resumed.AutoResumeAttempts != 0 || resumed.AutoResumeAnchor != "" {
		t.Fatalf("manual resume kept auto-resume budget: %+v", resumed)
	}
}

type recordingInterventions struct {
	leaves []string
	rows   []InterventionRow
}

func (r *recordingInterventions) Append(leaf string, row InterventionRow) error {
	r.leaves = append(r.leaves, leaf)
	r.rows = append(r.rows, row)
	return nil
}

func TestAutoResumeRecordsInterventionRows(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	recorder := &recordingInterventions{}
	queue.SetInterventions(recorder)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1"})
	if err != nil {
		t.Fatal(err)
	}
	writeHartebeestJournal(t, runDir, hartebeestStoppedRow("implementing", "implementing-1", failureInfrastructure))
	suspendInfrastructure(t, queue, entry, *clock)
	*clock = clock.Add(15 * time.Second)
	if moved := queue.AutoResumeInfrastructure(*clock, 1, 15*time.Second); len(moved) != 1 {
		t.Fatalf("first auto-resume moved = %v", moved)
	}
	if len(recorder.rows) != 1 {
		t.Fatalf("intervention rows = %+v, want one", recorder.rows)
	}
	row := recorder.rows[0]
	wantLeaf := derivedRegistryLeaf(storage, "owner/project#1")
	if recorder.leaves[0] != wantLeaf || row.Action != "auto-resume-issued" || row.Outcome != "issued" ||
		!strings.Contains(row.Message, "implementing/implementing-1") || row.TargetRun != runDir {
		t.Fatalf("intervention row = %+v leaf=%q", row, recorder.leaves[0])
	}

	entry, _ = queue.entryByTicket(entry.Ticket)
	suspendInfrastructure(t, queue, entry, *clock)
	if moved := queue.AutoResumeInfrastructure(*clock, 1, 15*time.Second); len(moved) != 0 {
		t.Fatalf("over-budget auto-resume moved = %v", moved)
	}
	if len(recorder.rows) != 2 || recorder.rows[1].Action != "auto-resume-exhausted" ||
		recorder.rows[1].Outcome != "exhausted" || !strings.Contains(recorder.rows[1].Message, "reply refused") {
		t.Fatalf("exhaustion intervention row = %+v", recorder.rows)
	}
}
