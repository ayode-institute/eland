// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeLaunchLeases struct {
	held map[string]bool
	err  error
}

func (f *fakeLaunchLeases) Held(context.Context) (map[string]bool, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := map[string]bool{}
	for resource := range f.held {
		out[resource] = true
	}
	return out, nil
}

type fakeLaunchStarter struct {
	mu      sync.Mutex
	calls   []HartebeestStart
	result  HartebeestResult
	errs    []error
	running []HartebeestRun
}

func (f *fakeLaunchStarter) State() []HartebeestRun {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]HartebeestRun(nil), f.running...)
}

func (f *fakeLaunchStarter) Start(_ context.Context, request HartebeestStart) (HartebeestResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, request)
	index := len(f.calls) - 1
	if index < len(f.errs) && f.errs[index] != nil {
		return HartebeestResult{}, f.errs[index]
	}
	result := f.result
	if result.PID == 0 {
		result.PID = 1000 + index
	}
	if result.Run == "" && request.Run != "" {
		result.Run = request.Run
	}
	if result.Run == "" && request.Route != "" {
		result.Run = filepath.Dir(request.Route)
	}
	if result.StartedAt == "" {
		result.StartedAt = "2026-12-18T18:00:00Z"
	}
	return result, nil
}

func (f *fakeLaunchStarter) called() []HartebeestStart {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]HartebeestStart(nil), f.calls...)
}

type launchRetirement struct {
	run string
	pid int
}

type retiringLaunchStarter struct {
	*fakeLaunchStarter
	retired []launchRetirement
}

func (f *retiringLaunchStarter) RetireExited(run string, pid int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.retired = append(f.retired, launchRetirement{run: run, pid: pid})
	for index, candidate := range f.running {
		if candidate.Run == run && candidate.PID == pid && candidate.Status != "running" {
			f.running = append(f.running[:index], f.running[index+1:]...)
			return true
		}
	}
	return false
}

func (f *retiringLaunchStarter) retirements() []launchRetirement {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]launchRetirement(nil), f.retired...)
}

func launchClock(t *testing.T) (*time.Time, func() time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)
	return &now, func() time.Time { return now }
}

func openTestQueue(t *testing.T, storage string, now func() time.Time) *LaunchQueue {
	t.Helper()
	queue, err := OpenLaunchQueue(storage, storage, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	return queue
}

func writeLaunchRoute(t *testing.T, path, entry string, terminal []string, spans []map[string]any) string {
	t.Helper()
	document := map[string]any{
		"version": 2, "entry": entry, "terminal": terminal,
		"nodeLeases": spans,
	}
	body, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(body, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeLaunchRun(t *testing.T, dir, entry string, terminal []string, spans []map[string]any) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeLaunchRoute(t, filepath.Join(dir, "route.accepted.json"), entry, terminal, spans)
	planning := map[string]any{
		"stateDir": filepath.Join(dir, "state"), "issueRef": "owner/project#1",
	}
	body, err := json.Marshal(planning)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "planning.json"), append(body, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func enqueueRoute(t *testing.T, queue *LaunchQueue, path string, resources []string) LaunchEntry {
	t.Helper()
	return enqueueRouteForIssue(t, queue, path, "owner/project#1", resources)
}

func enqueueRouteForIssue(t *testing.T, queue *LaunchQueue, path, issue string, resources []string) LaunchEntry {
	t.Helper()
	entry, _, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRoute, Path: path, Issue: issue,
		RequiredResources: resources,
	})
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

func testScheduler(t *testing.T, queue *LaunchQueue, leases LeaseAvailability, starter RouteStarter, now func() time.Time, maxAttempts int, backoff, grace time.Duration) *LaunchScheduler {
	t.Helper()
	scheduler, err := NewLaunchScheduler(queue, leases, starter, time.Minute, maxAttempts, backoff, grace, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	scheduler.processAlive = func(pid int) bool { return pid > 0 }
	return scheduler
}

// FIFO: when both entries are free, the lower ticket starts first.
func TestLaunchQueueFIFO(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	a := enqueueRouteForIssue(t, queue, writeLaunchRoute(t, filepath.Join(t.TempDir(), "a.json"), "planned", []string{"delivered"}, nil), "owner/project#1", nil)
	b := enqueueRouteForIssue(t, queue, writeLaunchRoute(t, filepath.Join(t.TempDir(), "b.json"), "planned", []string{"delivered"}, nil), "owner/project#2", nil)
	starter := &fakeLaunchStarter{}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)

	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls := starter.called(); len(calls) != 1 || calls[0].Route != a.Path {
		t.Fatalf("calls = %+v, want route %s", calls, a.Path)
	}
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := starter.called()
	if len(calls) != 2 || calls[1].Route != b.Path {
		t.Fatalf("calls = %+v, want second route %s", calls, b.Path)
	}
	_ = clock
}

// The oldest eligible entry starts even when an earlier ticket is blocked on a
// different resource.
func TestLaunchQueueStartsOldestEligible(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	blocked := enqueueRouteForIssue(t, queue, writeLaunchRoute(t, filepath.Join(t.TempDir(), "blocked.json"), "planned", []string{"delivered"}, nil), "owner/project#1", []string{"build:global"})
	eligible := enqueueRouteForIssue(t, queue, writeLaunchRoute(t, filepath.Join(t.TempDir(), "eligible.json"), "planned", []string{"delivered"}, nil), "owner/project#2", []string{"stack:development/example/blue"})
	starter := &fakeLaunchStarter{}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{held: map[string]bool{"build:global": true}}, starter, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := starter.called()
	if len(calls) != 1 || calls[0].Route != eligible.Path {
		t.Fatalf("calls = %+v, want the eligible route", calls)
	}
	for _, entry := range queue.Entries() {
		if entry.Ticket == blocked.Ticket {
			if entry.Status != LaunchStatusQueued || len(entry.Blockers) != 1 || entry.Blockers[0] != "build:global" {
				t.Fatalf("blocked entry = %+v", entry)
			}
		}
	}
}

// A held resource keeps the entry pending; releasing it lets the next pass start
// the entry without a new ticket.
func TestLaunchQueueWaitsForARelease(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	entry := enqueueRoute(t, queue, writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil), []string{"build:global"})
	leases := &fakeLaunchLeases{held: map[string]bool{"build:global": true}}
	starter := &fakeLaunchStarter{}
	scheduler := testScheduler(t, queue, leases, starter, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(starter.called()) != 0 {
		t.Fatal("a blocked entry was started")
	}
	leases.held = map[string]bool{}
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := queue.Entries(); len(got) != 1 || got[0].Ticket != entry.Ticket || got[0].Status != LaunchStatusRunning {
		t.Fatalf("entries after release = %+v", got)
	}
	if len(starter.called()) != 1 {
		t.Fatalf("calls = %d, want one", len(starter.called()))
	}
}

// Duplicate enqueue returns the existing active ticket.
func TestLaunchQueueIdempotentEnqueue(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	path := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	first, created, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: path})
	if err != nil || !created {
		t.Fatalf("first enqueue = %+v created=%v err=%v", first, created, err)
	}
	second, created, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: path})
	if err != nil || created || second.Ticket != first.Ticket {
		t.Fatalf("second enqueue = %+v created=%v err=%v, want ticket %d", second, created, err, first.Ticket)
	}
	if entries := queue.Entries(); len(entries) != 1 {
		t.Fatalf("entries = %+v", entries)
	}
}

// A restart loads the durable queue and does not restart a live process.
func TestLaunchQueueRestartKeepsLiveEntry(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	path := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	if _, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: path}); err != nil {
		t.Fatal(err)
	}
	starter := &fakeLaunchStarter{result: HartebeestResult{PID: 4242, Run: filepath.Dir(path)}}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	scheduler.processAlive = func(pid int) bool { return pid == 4242 }
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}

	reopened := openTestQueue(t, storage, now)
	if entries := reopened.Entries(); len(entries) != 1 || entries[0].Status != LaunchStatusRunning || entries[0].PID != 4242 {
		t.Fatalf("reopened entries = %+v", entries)
	}
	secondStarter := &fakeLaunchStarter{}
	second := testScheduler(t, reopened, &fakeLaunchLeases{}, secondStarter, now, 3, time.Second, time.Second)
	second.processAlive = func(pid int) bool { return pid == 4242 }
	if err := second.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls := secondStarter.called(); len(calls) != 0 {
		t.Fatalf("a live entry was started again: %+v", calls)
	}
}

// A failed start retries with backoff and becomes failed after the attempt
// budget is spent.
func TestLaunchQueueStartFailureBacksOffAndFails(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	path := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	if _, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: path}); err != nil {
		t.Fatal(err)
	}
	starter := &fakeLaunchStarter{errs: []error{errors.New("launch refused"), errors.New("launch refused again")}}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 2, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	entries := queue.Entries()
	if len(entries) != 1 || entries[0].Status != LaunchStatusQueued || entries[0].Attempts != 1 || entries[0].NextAttemptAt == "" {
		t.Fatalf("first failure = %+v", entries)
	}
	*clock = clock.Add(2 * time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	entries = queue.Entries()
	if len(entries) != 1 || entries[0].Status != LaunchStatusSuspended || entries[0].Attempts != 2 ||
		entries[0].Suspension == nil || entries[0].Suspension.Reason != SuspensionFailure {
		t.Fatalf("second failure = %+v", entries)
	}
}

// Cancellation is terminal and audited.
func TestLaunchQueueCancelIsTerminalAndAudited(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	entry := enqueueRoute(t, queue, writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil), nil)
	if _, err := queue.Cancel(entry.Ticket, "human:test", "test"); err != nil {
		t.Fatal(err)
	}
	entries := queue.Entries()
	if len(entries) != 1 || entries[0].Ticket != entry.Ticket || entries[0].Status != LaunchStatusTerminal ||
		entries[0].Terminal == nil || entries[0].Terminal.Outcome != OutcomeCancelled {
		t.Fatalf("cancelled entry is absent or active: %+v", entries)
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

// A Hartebeest stop that names a lease is requeued, not marked failed; a later
// pass starts the resume when the blocker clears.
func TestLaunchQueueLeasePendingStopIsRequeued(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	runDir := writeLaunchRun(t, t.TempDir(), "implemented", []string{"delivered"}, []map[string]any{{
		"fromNode": "implemented", "throughNode": "implemented", "leases": []string{"build:global"},
	}})
	if _, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1"}); err != nil {
		t.Fatal(err)
	}
	leases := &fakeLaunchLeases{}
	starter := &fakeLaunchStarter{result: HartebeestResult{PID: 4242, Run: runDir}}
	scheduler := testScheduler(t, queue, leases, starter, now, 3, time.Second, time.Second)
	scheduler.processAlive = func(pid int) bool { return pid == 4242 }
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The process is gone, its durable workflow record says it was suspended in
	// the current state waiting for a lease, and a sibling now holds the key.
	leases.held = map[string]bool{"build:global": true}
	writeWorkflowFile(t, runDir, map[string]any{
		"v": 2, "run": filepath.Base(runDir), "state": "implemented", "stateKind": "work",
		"status": "suspended",
		"suspension": map[string]any{
			"reason": "lease", "since": "2026-12-18T18:00:00Z",
			"lease": map[string]any{
				"pending": []string{"build:global"}, "heldBy": "another route",
				"expiresAt": "2026-12-18T20:00:00Z", "retryCount": 1,
				"ticketId": "tkt_queue", "position": 1, "waitersAhead": 2,
				"ticketExpiresAt": "2026-12-18T19:45:00Z",
			},
		},
	})
	scheduler.processAlive = func(int) bool { return false }
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	entries := queue.Entries()
	if len(entries) != 1 || entries[0].Status != LaunchStatusSuspended || entries[0].Suspension == nil ||
		entries[0].Suspension.Reason != SuspensionLease || entries[0].Suspension.Lease == nil ||
		len(entries[0].Suspension.Lease.Pending) != 1 || entries[0].Suspension.Lease.Pending[0] != "build:global" ||
		entries[0].Suspension.Lease.TicketID != "tkt_queue" || entries[0].Suspension.Lease.Position != 1 ||
		entries[0].Suspension.Lease.WaitersAhead != 2 || entries[0].Suspension.Lease.TicketExpiresAt != "2026-12-18T19:45:00Z" {
		t.Fatalf("lease-pending entry = %+v", entries)
	}
	// Clearing the holder lets the next pass resume it.
	leases.held = map[string]bool{}
	*clock = clock.Add(time.Second)
	scheduler.processAlive = func(int) bool { return false }
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls := starter.called(); len(calls) != 2 {
		t.Fatalf("calls = %d, want the initial start and the resume", len(calls))
	}
}

// A starting entry that never produced a pid is stale and is retried/failed
// after the grace period.
func TestLaunchQueueStaleStarting(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	path := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRoute(t, queue, path, nil)
	if _, ok, err := queue.ClaimNext(*clock, map[string]bool{}); err != nil || !ok {
		t.Fatalf("claim = ok:%v err:%v", ok, err)
	}
	*clock = clock.Add(2 * time.Second)
	starter := &fakeLaunchStarter{}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 1, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	entries := queue.Entries()
	if len(entries) != 1 || entries[0].Ticket != entry.Ticket || entries[0].Status != LaunchStatusSuspended ||
		entries[0].Suspension == nil || entries[0].Suspension.Reason != SuspensionFailure {
		t.Fatalf("stale starting entry = %+v", entries)
	}
}

// Every mutation is appended to the Sassaby @pendingLeases collection, and a
// restart recovers the newest row per ticket without a local queue document.
func TestLaunchQueueRecoversFromPendingLeases(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	entry := enqueueRoute(t, queue, writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil), []string{"build:global"})
	body, err := os.ReadFile(PendingLeasesPath(storage))
	if err != nil {
		t.Fatalf("pending leases: %v", err)
	}
	if !strings.Contains(string(body), `"ticket":`) || !strings.Contains(string(body), `"action":"enqueue"`) {
		t.Fatalf("pending leases = %q", body)
	}
	reopened := openTestQueue(t, storage, now)
	entries := reopened.Entries()
	if len(entries) != 1 || entries[0].Ticket != entry.Ticket || entries[0].RequiredResources[0] != "build:global" {
		t.Fatalf("recovered entries = %+v", entries)
	}
}

// Required resources are the span keys that open at the entry state, and the
// trunk lease is never reserved by admission.
func TestLaunchRequiredResources(t *testing.T) {
	dir := t.TempDir()
	route := writeLaunchRoute(t, filepath.Join(dir, "route.json"), "build", []string{"delivered"}, []map[string]any{
		{"fromNode": "build", "throughNode": "test", "leases": []string{"build:global"}},
		{"atNode": "merge", "leases": []string{"merge:development"}},
	})
	resources, err := deriveLaunchResources(LaunchKindRoute, route, "owner/project#1", dir)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(resources, ",") != "build:global" {
		t.Fatalf("resources = %v, want build:global only", resources)
	}
}

// A queue entry recovered without its PID adopts the Hartebeest run the
// controller is already managing instead of starting a duplicate.
func TestLaunchQueueAdoptsAnAlreadyRunningRun(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1", RequiredResources: []string{"build:global"}})
	if err != nil {
		t.Fatal(err)
	}
	starter := &fakeLaunchStarter{running: []HartebeestRun{{
		Run: runDir, PID: 4242, Status: "running", Issue: "owner/project#1",
		StartedAt: "2026-12-18T20:00:00Z",
	}}}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls := starter.called(); len(calls) != 0 {
		t.Fatalf("scheduler started a duplicate: %+v", calls)
	}
	got := queue.entries[entry.Ticket]
	if got.Status != LaunchStatusRunning || got.PID != 4242 {
		t.Fatalf("entry = %+v, want the adopted running run", got)
	}
}

func TestResumedTicketIsNotSettledByStaleExitedRun(t *testing.T) {
	t.Run("decision-resume", func(t *testing.T) {
		storage := t.TempDir()
		clock, now := launchClock(t)
		queue := openTestQueue(t, storage, now)
		path := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.accepted.json"), "planned", []string{"delivered"}, nil)
		entry := enqueueRoute(t, queue, path, nil)
		queue.MarkSuspended(entry.Ticket, 0, "reviewed", StateKindHolding, LaunchSuspension{Reason: SuspensionDecision, Since: now().UTC().Format(time.RFC3339Nano)})
		staleStarted := clock.Add(30 * time.Second)
		decision := writeDecisionFile(t, t.TempDir(), `{"decision":"repair"}`)
		*clock = clock.Add(time.Minute)
		resumed, created, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: path, Issue: entry.Issue, DecisionFile: decision})
		if err != nil || created {
			t.Fatalf("resume = %+v created=%v err=%v", resumed, created, err)
		}
		boundary, boundaryOK := parseInstant(resumed.LastAttemptAt)
		if !boundaryOK || !boundary.After(staleStarted) {
			t.Errorf("resume LastAttemptAt = %q, want after stale start %s", resumed.LastAttemptAt, staleStarted)
		}
		starter := &fakeLaunchStarter{running: []HartebeestRun{{
			Run: filepath.Dir(path), PID: 4242, Status: "exited", StartedAt: staleStarted.UTC().Format(time.RFC3339Nano),
		}}}
		scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
		if err := scheduler.Reconcile(context.Background()); err != nil {
			t.Fatal(err)
		}
		got, _ := queue.entryByTicket(entry.Ticket)
		if got.Status != LaunchStatusRunning || got.Suspension != nil {
			t.Errorf("resumed entry = %+v, want the repaired route running, not settled by the stale exit", got)
		}
	})

	t.Run("lease-acquired", func(t *testing.T) {
		storage := t.TempDir()
		clock, now := launchClock(t)
		queue := openTestQueue(t, storage, now)
		path := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.accepted.json"), "planned", []string{"delivered"}, nil)
		entry := enqueueRoute(t, queue, path, nil)
		queue.MarkSuspended(entry.Ticket, 0, "planned", StateKindWork, LaunchSuspension{
			Reason: SuspensionLease, Since: now().UTC().Format(time.RFC3339Nano),
			Lease: &LeaseSuspension{Pending: []string{"build:global"}},
		})
		staleStarted := clock.Add(30 * time.Second)
		*clock = clock.Add(time.Minute)
		moved := queue.ResumeLeaseWaits(map[string]bool{})
		if len(moved) != 1 || moved[0] != entry.Ticket {
			t.Fatalf("ResumeLeaseWaits = %v, want ticket %d", moved, entry.Ticket)
		}
		requeued, _ := queue.entryByTicket(entry.Ticket)
		boundary, boundaryOK := parseInstant(requeued.LastAttemptAt)
		if !boundaryOK || !boundary.After(staleStarted) {
			t.Errorf("lease requeue LastAttemptAt = %q, want after stale start %s", requeued.LastAttemptAt, staleStarted)
		}
		starter := &fakeLaunchStarter{running: []HartebeestRun{{
			Run: filepath.Dir(path), PID: 4242, Status: "exited", StartedAt: staleStarted.UTC().Format(time.RFC3339Nano),
		}}}
		scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
		if err := scheduler.Reconcile(context.Background()); err != nil {
			t.Fatal(err)
		}
		got, _ := queue.entryByTicket(entry.Ticket)
		if got.Status != LaunchStatusRunning || got.PID == 0 || got.Suspension != nil {
			t.Errorf("lease-requeued entry = %+v, want claimed and started", got)
		}
		if calls := starter.called(); len(calls) != 1 || calls[0].Route != path {
			t.Errorf("starter calls = %+v, want one repaired route start", calls)
		}
	})
}

func TestClaimNextLaunchesRepairedRouteWithDecisionFile(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	path := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.accepted.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRoute(t, queue, path, nil)
	queue.MarkSuspended(entry.Ticket, 0, "reviewed", StateKindHolding, LaunchSuspension{Reason: SuspensionDecision, Since: now().UTC().Format(time.RFC3339Nano)})
	staleStarted := clock.Add(30 * time.Second)
	decision := writeDecisionFile(t, t.TempDir(), `{"decision":"repair"}`)
	*clock = clock.Add(time.Minute)
	if _, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: path, Issue: entry.Issue, DecisionFile: decision}); err != nil {
		t.Fatal(err)
	}
	starter := &fakeLaunchStarter{running: []HartebeestRun{{
		Run: filepath.Dir(path), PID: 4242, Status: "exited", StartedAt: staleStarted.UTC().Format(time.RFC3339Nano),
	}}}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := starter.called()
	if len(calls) != 1 || calls[0].Route != path || calls[0].DecisionFile != decision {
		t.Fatalf("starter calls = %+v, want one call for %s with decision %s", calls, path, decision)
	}
}

func TestOperationSuffixedSuspendedTicketResumesWithoutSuffix(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	path := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.accepted.json"), "planned", []string{"delivered"}, nil)
	entry, created, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRoute, Path: path, Issue: "owner/project#40", Operation: "repair",
	})
	if err != nil || !created {
		t.Fatalf("initial enqueue = %+v created=%v err=%v", entry, created, err)
	}
	queue.MarkSuspended(entry.Ticket, 0, "reviewed", StateKindHolding, LaunchSuspension{Reason: SuspensionDecision, Since: now().UTC().Format(time.RFC3339Nano)})
	decision := writeDecisionFile(t, t.TempDir(), `{"decision":"repair"}`)
	resumed, created, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRoute, Path: path, Issue: "owner/project#40", DecisionFile: decision,
	})
	if err != nil || created {
		t.Fatalf("suffix-free resume = %+v created=%v err=%v", resumed, created, err)
	}
	if resumed.Ticket != entry.Ticket || resumed.IdempotencyKey != entry.IdempotencyKey ||
		resumed.Status != LaunchStatusQueued || resumed.Action != "resume" || resumed.DecisionFile != decision {
		t.Errorf("suffix-free resume = %+v, want ticket %d queued with unchanged key and decision", resumed, entry.Ticket)
	}
	if entries := queue.Entries(); len(entries) != 1 {
		t.Errorf("queue entries = %+v, want the original single ticket", entries)
	}
}

func TestRecoveredRunningTicketStillSettlesFromExitedRun(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "reviewed", []string{"delivered"}, nil)
	writeWorkflowFile(t, runDir, map[string]any{
		"v": 2, "run": filepath.Base(runDir), "state": "reviewed", "stateKind": StateKindHolding,
		"status":     LaunchStatusSuspended,
		"suspension": map[string]any{"reason": SuspensionDecision, "since": "2026-12-18T18:00:30Z"},
	})
	writeRawQueue(t, storage, map[string]any{
		"version": launchRecordVersion, "ticket": 1, "idempotencyKey": LaunchKindRun + ":" + runDir,
		"kind": LaunchKindRun, "path": runDir, "runDir": runDir, "issue": "owner/project#40",
		"requiredResources": []string{}, "status": LaunchStatusRunning, "state": "reviewed", "stateKind": StateKindHolding,
		"requestedAt": "2026-12-18T18:00:00Z", "updatedAt": "2026-12-18T18:00:00Z",
		"attempts": 1, "blockers": []string{}, "action": "starting",
	})
	queue := openTestQueue(t, storage, now)
	starter := &retiringLaunchStarter{fakeLaunchStarter: &fakeLaunchStarter{running: []HartebeestRun{{
		Run: runDir, PID: 4242, Status: "exited", StartedAt: "2026-12-18T18:00:30Z",
	}}}}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ := queue.entryByTicket(1)
	if got.Status != LaunchStatusSuspended || got.Suspension == nil || got.Suspension.Reason != SuspensionDecision {
		t.Errorf("recovered entry = %+v, want settlement from its own exited run", got)
	}
	retired := starter.retirements()
	if len(retired) != 1 || retired[0] != (launchRetirement{run: runDir, pid: 4242}) {
		t.Errorf("retirements = %+v, want exact run %s pid 4242", retired, runDir)
	}
	if runs := starter.State(); len(runs) != 0 {
		t.Errorf("managed runs after settlement = %+v, want the exited run retired", runs)
	}
}

func TestRouteAdmissionDoesNotReserveFutureSpansOrMerge(t *testing.T) {
	dir := t.TempDir()
	route := writeLaunchRoute(t, filepath.Join(dir, "route.json"), "triaged", []string{"delivered"}, []map[string]any{
		{"atNode": "feature-reviewing", "leases": []string{"stack:development/api/blue"}},
		{"atNode": "api-checking", "leases": []string{"partition:development/blue", "partition:development/green"}},
		{"atNode": "merging", "leases": []string{"ayode-institute/repo/merge:development"}},
	})
	resources, err := deriveLaunchResources(LaunchKindRoute, route, "owner/project#1", dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(resources) != 0 {
		t.Fatalf("future spans reserved at admission: %v", resources)
	}
	merged := normalizeResources([]string{
		"ayode-institute/repo/merge:development",
		"merge:development",
		"build:global",
	})
	if strings.Join(merged, ",") != "build:global" {
		t.Fatalf("merge lease reserved: %v", merged)
	}
}

// The lease snapshot parser carries the queue ticket detail Hartebeest records
// while pending, alongside the pending keys and blockers.
func TestReadLaunchLeaseSnapshotCarriesQueueTicket(t *testing.T) {
	runDir := t.TempDir()
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "planning.json"), []byte(`{"stateDir":`+strconv.Quote(stateDir)+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	body := `{"v":1,"state":"lease-pending","pending":{"keys":["build:global"],"ticketId":"tkt_queue","position":1,"waitersAhead":2,"ticketExpiresAt":"2026-12-18T19:45:00Z","blockers":[{"resource":"build:global","leaseId":"lse_other"}]}}`
	if err := os.WriteFile(filepath.Join(stateDir, "lease.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot, ok := readLaunchLeaseSnapshot(runDir, "owner/project#1", "")
	if !ok || snapshot.Pending == nil {
		t.Fatalf("snapshot = %+v ok=%v", snapshot, ok)
	}
	if snapshot.Pending.TicketID != "tkt_queue" || snapshot.Pending.Position != 1 ||
		snapshot.Pending.WaitersAhead != 2 || snapshot.Pending.TicketExpiresAt != "2026-12-18T19:45:00Z" {
		t.Fatalf("pending queue fields = %+v", snapshot.Pending)
	}
	if len(snapshot.Keys) != 1 || snapshot.Keys[0] != "build:global" {
		t.Fatalf("snapshot keys = %v", snapshot.Keys)
	}
}
