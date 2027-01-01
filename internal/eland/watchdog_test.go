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

type fakeWatchdog struct {
	deadline    time.Time
	hasDeadline bool
	enforces    []WatchdogRequest
	result      WatchdogResult
	err         error
}

func (f *fakeWatchdog) Deadline(SessionRow) (time.Time, bool) {
	return f.deadline, f.hasDeadline
}

func (f *fakeWatchdog) Enforce(_ context.Context, request WatchdogRequest) (WatchdogResult, error) {
	f.enforces = append(f.enforces, request)
	if f.err != nil {
		return f.result, f.err
	}
	if f.result.Ticket == 0 {
		f.result.Ticket = 7
	}
	if f.result.Outcome == "" {
		f.result.Outcome = "stopped"
	}
	if !f.result.Stopped {
		f.result.Stopped = true
	}
	return f.result, nil
}

func progressRow(instance string, at time.Time, seq uint64, kind, detail, lastProgress string) map[string]any {
	return map[string]any{
		"v": 1, "ts": at.UTC().Format(time.RFC3339Nano),
		"issue": "owner/project#1", "run": "route/run", "host": "target-host",
		"step": "planning-3", "instance": instance, "agent": "agent-planning",
		"progressSeq": seq, "lastProgressAt": lastProgress,
		"lastProgressKind": kind, "lastProgressDetail": detail,
		"idleTimeoutMs": 1200000, "toolTimeoutMs": 3600000,
	}
}

func newWatchdogMonitor(t *testing.T, root, storageRoot string, now *time.Time, steer Steerer, registry Registry, watchdog Watchdog, stopStaleAfter time.Duration) *Monitor {
	t.Helper()
	monitor, err := New(Config{
		Root: root, StorageRoot: storageRoot, Interval: time.Second,
		StaleAfter: 40 * time.Second, ProgressStaleAfter: 20 * time.Minute,
		StopStaleAfter: stopStaleAfter, Cooldown: 10 * time.Minute,
		Steer: steer, Registry: registry, Clock: func() time.Time { return *now },
		Host: "eland-host", Run: "eland/run", Watchdog: watchdog,
	})
	if err != nil {
		t.Fatal(err)
	}
	return monitor
}

// Semantic progress drives classification and hard escalation: stream activity
// in the liveness row cannot prevent the stop; the watchdog receives the
// progress detail and the monitor records the suspension.
func TestMonitorStopsAndSuspendsOnSemanticIdleTimeout(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	stateDir := filepath.Join(t.TempDir(), "state")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	session := sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now)
	session["storage"] = map[string]any{"stateDir": stateDir}
	writeRow(t, filepath.Join(leaf, "@session"), session)
	writeLocalRow(t, stateDir, "liveness.json", livenessRow("instance-1", "working", time.Second, now))
	writeLocalRow(t, stateDir, "supervision.json", supervisionRow("instance-1", true, now))
	// Semantic progress is six minutes old while the liveness heartbeat is fresh.
	writeLocalRow(t, stateDir, "progress.json",
		progressRow("instance-1", now, 4, "tool.completed", "shell", now.Add(-6*time.Minute).Format(time.RFC3339Nano)))
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	watchdog := &fakeWatchdog{}
	monitor := newWatchdogMonitor(t, root, t.TempDir(), &now, steer, registry, watchdog, 5*time.Minute)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(watchdog.enforces) != 1 || watchdog.enforces[0].Reason != SuspensionIdleTimeout {
		t.Fatalf("enforces = %+v", watchdog.enforces)
	}
	request := watchdog.enforces[0]
	if !strings.Contains(request.Detail, "progressSeq 4") || !strings.Contains(request.Detail, "tool.completed") {
		t.Fatalf("enforce detail = %q", request.Detail)
	}
	if len(steer.calls) != 0 {
		t.Fatalf("a hard-stopped instance was also woken: %+v", steer.calls)
	}
	if len(registry.rows) != 1 {
		t.Fatalf("registry rows = %+v", registry.rows)
	}
	row := registry.rows[0]
	if row.Action != "watchdog-suspended" || row.SuspendReason != SuspensionIdleTimeout || row.Ticket != 7 ||
		row.ProgressSeq != 4 || row.LastProgressKind != "tool.completed" {
		t.Fatalf("row = %+v", row)
	}
	if row.Source != "@liveness+@supervision+@progress" {
		t.Fatalf("source = %q", row.Source)
	}
	snapshot := monitor.Snapshot()
	if len(snapshot.Instances) != 1 || snapshot.Instances[0].ProgressSeq != 4 ||
		snapshot.Instances[0].LastProgressKind != "tool.completed" || snapshot.Instances[0].Verdict != string(Stalled) {
		t.Fatalf("snapshot = %+v", snapshot.Instances)
	}
}

// A long-running tool inside its explicit execution budget is healthy; past the
// budget it becomes a structured idle-timeout stop naming the tool.
func TestMonitorRespectsOpenToolExecutionBudget(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	stateDir := filepath.Join(t.TempDir(), "state")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	session := sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now)
	session["storage"] = map[string]any{"stateDir": stateDir}
	writeRow(t, filepath.Join(leaf, "@session"), session)
	writeLocalRow(t, stateDir, "liveness.json", livenessRow("instance-1", "working", time.Second, now))
	writeLocalRow(t, stateDir, "supervision.json", supervisionRow("instance-1", true, now))
	old := now.Add(-40 * time.Minute)
	progress := progressRow("instance-1", now, 2, "turn.completed", "req-1", old.Format(time.RFC3339Nano))
	progress["openTool"] = "api_check_run_specs"
	progress["openToolStartedAt"] = old.Format(time.RFC3339Nano)
	progress["openToolAgeMs"] = (40 * time.Minute).Milliseconds()
	progress["toolTimeoutMs"] = time.Hour.Milliseconds()
	writeLocalRow(t, stateDir, "progress.json", progress)
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	watchdog := &fakeWatchdog{}
	monitor := newWatchdogMonitor(t, root, t.TempDir(), &now, steer, registry, watchdog, 30*time.Minute)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(watchdog.enforces) != 0 || len(steer.calls) != 0 || len(registry.rows) != 0 {
		t.Fatalf("a tool inside budget was acted on: enforces=%+v steer=%+v rows=%+v", watchdog.enforces, steer.calls, registry.rows)
	}
	if snapshot := monitor.Snapshot(); snapshot.Instances[0].Verdict != string(Healthy) || snapshot.Instances[0].OpenTool != "api_check_run_specs" {
		t.Fatalf("snapshot = %+v", snapshot.Instances[0])
	}

	// Past the tool timeout the same call is hard-stopped.
	now = now.Add(30 * time.Minute)
	progress["ts"] = now.Format(time.RFC3339Nano)
	progress["openToolAgeMs"] = (70 * time.Minute).Milliseconds()
	writeLocalRow(t, stateDir, "progress.json", progress)
	writeLocalRow(t, stateDir, "liveness.json", livenessRow("instance-1", "working", time.Second, now))
	writeLocalRow(t, stateDir, "supervision.json", supervisionRow("instance-1", true, now))
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(watchdog.enforces) != 1 || watchdog.enforces[0].Reason != SuspensionIdleTimeout ||
		!strings.Contains(watchdog.enforces[0].Detail, "api_check_run_specs") {
		t.Fatalf("enforces = %+v", watchdog.enforces)
	}
}

// Route maxDuration is a hard deadline even while the step is making continuous
// progress and would otherwise be Healthy.
func TestMonitorEnforcesRouteMaxDurationWhileHealthy(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	stateDir := filepath.Join(t.TempDir(), "state")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	session := sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now)
	session["storage"] = map[string]any{"stateDir": stateDir}
	writeRow(t, filepath.Join(leaf, "@session"), session)
	writeLocalRow(t, stateDir, "liveness.json", livenessRow("instance-1", "working", time.Second, now))
	writeLocalRow(t, stateDir, "supervision.json", supervisionRow("instance-1", true, now))
	writeLocalRow(t, stateDir, "progress.json",
		progressRow("instance-1", now, 12, "artifact.changed", "plan.json", now.Add(-time.Second).Format(time.RFC3339Nano)))
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	watchdog := &fakeWatchdog{deadline: now.Add(-time.Minute), hasDeadline: true}
	monitor := newWatchdogMonitor(t, root, t.TempDir(), &now, steer, registry, watchdog, 30*time.Minute)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(watchdog.enforces) != 1 || watchdog.enforces[0].Reason != SuspensionMaxDuration {
		t.Fatalf("enforces = %+v", watchdog.enforces)
	}
	if len(steer.calls) != 0 {
		t.Fatalf("max-duration step was woken: %+v", steer.calls)
	}
	if len(registry.rows) != 1 || registry.rows[0].Action != "watchdog-suspended" || registry.rows[0].SuspendReason != SuspensionMaxDuration {
		t.Fatalf("rows = %+v", registry.rows)
	}
}

type recordingStopper struct {
	ready []string
}

func (r *recordingStopper) Stop(_ context.Context, readyFile string, _ bool) (string, string, error) {
	r.ready = append(r.ready, readyFile)
	return "stopped", "", nil
}

// The production watchdog writes Hartebeest's structured marker, stops the live
// step, and parks the active queue ticket with the same reason.
func TestQueueWatchdogWritesMarkerStopsAndSuspendsTicket(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	entry, _, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRoute, Path: route, Issue: "owner/project#1", MaxDuration: "2h",
	})
	if err != nil {
		t.Fatal(err)
	}
	queue.MarkStarted(entry.Ticket, HartebeestResult{PID: 4242, Run: filepath.Dir(route),
		StartedAt: now().Format(time.RFC3339Nano)}, now())
	stateDir := filepath.Join(t.TempDir(), "state")
	session := SessionRow{Issue: "owner/project#1", Step: "planning-3", Instance: "instance-1", ReadyFile: "/state/ready.json"}
	stopper := &recordingStopper{}
	watchdog := NewQueueWatchdog(queue, stopper, now, nil)

	deadline, ok := watchdog.Deadline(session)
	if !ok || !deadline.Equal(now().Add(2*time.Hour)) {
		t.Fatalf("deadline = %s %v, want start+2h", deadline, ok)
	}
	result, err := watchdog.Enforce(context.Background(), WatchdogRequest{
		Session: session, StateDir: stateDir, Reason: SuspensionIdleTimeout,
		Detail: "no semantic progress for 30m",
	})
	if err != nil || !result.Stopped || result.Ticket != entry.Ticket {
		t.Fatalf("Enforce = %+v, %v", result, err)
	}
	if len(stopper.ready) != 1 || stopper.ready[0] != "/state/ready.json" {
		t.Fatalf("stopper called with %v", stopper.ready)
	}
	body, err := os.ReadFile(filepath.Join(stateDir, "watchdog.json"))
	if err != nil {
		t.Fatal(err)
	}
	var marker map[string]any
	if err := json.Unmarshal(body, &marker); err != nil {
		t.Fatal(err)
	}
	if marker["reason"] != SuspensionIdleTimeout || marker["instance"] != "instance-1" ||
		!strings.Contains(marker["detail"].(string), "no semantic progress") {
		t.Fatalf("marker = %+v", marker)
	}
	updated, ok := queue.Lookup(fmt.Sprintf("ticket:%d", entry.Ticket))
	if !ok || updated.Status != LaunchStatusSuspended || updated.Suspension == nil ||
		updated.Suspension.Reason != SuspensionIdleTimeout || updated.Action != "watchdog-stop" ||
		!strings.Contains(updated.Suspension.Finding, "no semantic progress") {
		t.Fatalf("ticket = %+v", updated)
	}
	if updated.PID != 4242 {
		t.Fatalf("watchdog suspension dropped the pid: %+v", updated)
	}
}

// While Hartebeest is still catching up, a running workflow record must not
// overwrite the structured watchdog suspension and turn the stop into a generic
// failure (or restart it as running).
func TestSchedulerPreservesWatchdogSuspensionUntilWorkflowCatchesUp(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	route := filepath.Join(runDir, "route.accepted.json")
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRoute, Path: route, Issue: "owner/project#1"})
	if err != nil {
		t.Fatal(err)
	}
	queue.MarkStarted(entry.Ticket, HartebeestResult{PID: 4242, Run: runDir, StartedAt: now().Format(time.RFC3339Nano)}, now())
	if ticket, ok := queue.SuspendWatchdog("owner/project#1", "planned-1", SuspensionIdleTimeout, "semantic idle", now()); !ok || ticket != entry.Ticket {
		t.Fatalf("SuspendWatchdog = %d %v", ticket, ok)
	}
	workflow := map[string]any{
		"v": 2, "ts": now().Add(time.Second).UTC().Format(time.RFC3339Nano),
		"run": filepath.Base(runDir), "state": "planned", "stateKind": "work",
		"status": "running", "step": "planned-1", "instance": "planned-1",
	}
	body, err := json.Marshal(workflow)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(runDir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "state", "workflow.json"), append(body, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, &fakeLaunchStarter{}, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	updated, _ := queue.Lookup(fmt.Sprintf("ticket:%d", entry.Ticket))
	if updated.Status != LaunchStatusSuspended || updated.Suspension == nil ||
		updated.Suspension.Reason != SuspensionIdleTimeout || updated.Action != "watchdog-stop" {
		t.Fatalf("watchdog suspension overwritten: %+v", updated)
	}
}
