// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRuntimeVersionsFromArgs(t *testing.T) {
	versions := runtimeVersionsFromArgs([]string{
		"/opt/eland/hartebeest/v0.19.0/bin/hartebeest", "run", "--route", "/run/route.accepted.json",
		"--blesbok", "/opt/eland/blesbok/v0.9.1/bin/blesbok",
		"--klipspringer", "/opt/eland/klipspringer/v0.12.1/bin/klipspringer",
	}, func(path string) string {
		return map[string]string{
			"/opt/eland/hartebeest/v0.19.0/bin/hartebeest":     "v0.19.0",
			"/opt/eland/blesbok/v0.9.1/bin/blesbok":            "v0.9.1",
			"/opt/eland/klipspringer/v0.12.1/bin/klipspringer": "v0.12.1",
		}[path]
	})
	if versions.Hartebeest != "v0.19.0" || versions.Blesbok != "v0.9.1" || versions.Klipspringer != "v0.12.1" {
		t.Fatalf("versions = %+v", versions)
	}
	if versions.Display() != "hartebeest v0.19.0, blesbok v0.9.1, klipspringer v0.12.1" {
		t.Fatalf("display = %q", versions.Display())
	}
	if empty := runtimeVersionsFromArgs([]string{"/opt/eland/hartebeest-eland", "plan"}, func(string) string { return "" }); !empty.Empty() {
		t.Fatalf("empty versions = %+v", empty)
	}
}

func TestHartebeestAdoptRecordsRuntimeVersions(t *testing.T) {
	root, _ := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	runDir := writeHartebeestRun(t, leaf)
	registry := &fakeRegistry{}
	controller := testController(t, root, &now, &fakeSteer{}, registry, time.Second)
	hb := NewHartebeestController(controller.monitor, registry, "/bin/true",
		"eland-host", "eland/run", time.Second, 3*time.Second, nil)
	hb.versionOf = func(path string) string {
		return map[string]string{
			"hartebeest":        "v0.19.0",
			"/opt/blesbok":      "v0.9.1",
			"/opt/klipspringer": "v0.12.1",
		}[path]
	}

	command := exec.Command(os.Args[0], "resume", "--run", runDir,
		"--blesbok", "/opt/blesbok", "--klipspringer", "/opt/klipspringer")
	command.Args[0] = "hartebeest"
	command.Env = append(os.Environ(), "ELAND_TEST_CHILD=hartebeest", "ELAND_TEST_RUN_DIR="+runDir)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
	}()

	var adopted []HartebeestRun
	deadline := time.Now().Add(5 * time.Second)
	for {
		var err error
		adopted, err = hb.Adopt()
		if err != nil {
			t.Fatal(err)
		}
		if len(adopted) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("adopted %d runs, want 1", len(adopted))
		}
		time.Sleep(20 * time.Millisecond)
	}
	got := adopted[0]
	if got.RuntimeVersions == nil || got.RuntimeVersions.Hartebeest != "v0.19.0" ||
		got.RuntimeVersions.Blesbok != "v0.9.1" || got.RuntimeVersions.Klipspringer != "v0.12.1" {
		t.Fatalf("adopted runtime versions = %+v", got.RuntimeVersions)
	}
	rendered := renderHartebeest(adopted)
	if !strings.Contains(rendered, "runtime: hartebeest v0.19.0, blesbok v0.9.1, klipspringer v0.12.1") {
		t.Fatalf("rendered = %q", rendered)
	}
	_, _ = hb.Stop(context.Background(), HartebeestStopRequest{All: true, Force: true})
}

func TestHartebeestStartRecordsResolvedHartebeestVersion(t *testing.T) {
	runDir := t.TempDir()
	binary := filepath.Join(t.TempDir(), "hartebeest-wrapper")
	script := "#!/bin/sh\ntrap 'exit 0' INT TERM\nwhile true; do sleep 0.2; done\n"
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	hb := NewHartebeestController(nil, &fakeRegistry{}, binary, "eland-host", "eland/run", 200*time.Millisecond, time.Second, nil)
	hb.versionOf = func(path string) string {
		if strings.Contains(path, "hartebeest") {
			return "v0.19.0"
		}
		return ""
	}
	result, err := hb.Start(context.Background(), HartebeestStart{Run: runDir})
	if err != nil {
		t.Fatal(err)
	}
	if result.RuntimeVersions == nil || result.RuntimeVersions.Hartebeest != "v0.19.0" {
		t.Fatalf("result = %+v", result)
	}
	_, _ = hb.Stop(context.Background(), HartebeestStopRequest{All: true, Force: true})
}

func TestQueueExposesAndPersistsRuntimeVersions(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRoute(t, queue, route, nil)
	versions := &RuntimeVersions{Hartebeest: "v0.19.0", Blesbok: "v0.9.1", Klipspringer: "v0.12.1"}
	queue.MarkStarted(entry.Ticket, HartebeestResult{
		PID: 4242, Run: filepath.Dir(route), StartedAt: clock.UTC().Format(time.RFC3339Nano),
		RuntimeVersions: versions,
	}, *clock)
	got, ok := queue.entryByTicket(entry.Ticket)
	if !ok || got.RuntimeVersions == nil || !sameRuntimeVersions(got.RuntimeVersions, versions) {
		t.Fatalf("entry = %+v", got)
	}
	rendered := renderLaunchEntry(got)
	if !strings.Contains(rendered, "runtime: hartebeest v0.19.0, blesbok v0.9.1, klipspringer v0.12.1") {
		t.Fatalf("rendered = %q", rendered)
	}
	// The row persists through recovery without tripping DisallowUnknownFields.
	recovered, err := OpenLaunchQueue(storage, storage, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	again, ok := recovered.entryByTicket(entry.Ticket)
	if !ok || again.RuntimeVersions == nil || again.RuntimeVersions.Blesbok != "v0.9.1" {
		t.Fatalf("recovered = %+v", again)
	}
}

func TestMigrateRuntimeRequeuesSuspendedFailureInPlace(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	before, err := os.ReadFile(route)
	if err != nil {
		t.Fatal(err)
	}
	entry := enqueueRoute(t, queue, route, []string{"build:global"})
	oldVersions := &RuntimeVersions{Hartebeest: "v0.18.0", Blesbok: "v0.9.0", Klipspringer: "v0.12.0"}
	queue.MarkStarted(entry.Ticket, HartebeestResult{
		PID: 4242, Run: filepath.Dir(route), StartedAt: clock.UTC().Format(time.RFC3339Nano),
		RuntimeVersions: oldVersions,
	}, *clock)
	queue.MarkSuspended(entry.Ticket, 0, "planned", StateKindWork, LaunchSuspension{
		Reason: SuspensionFailure, Since: clock.UTC().Format(time.RFC3339Nano), Finding: "infrastructure stop",
	})
	original, _ := queue.entryByTicket(entry.Ticket)
	migrated, err := queue.MigrateRuntime(entry.Ticket, MigrateRequest{
		AuthorizedBy: "human:operator", Reason: "pick up the fixed runtime", DecidedAt: "2026-12-18T18:05:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	if migrated.Ticket != entry.Ticket || migrated.Status != LaunchStatusQueued || migrated.Suspension != nil ||
		migrated.PID != 0 || migrated.Action != "migrate-runtime" || migrated.RuntimeVersions != nil {
		t.Fatalf("migrated = %+v", migrated)
	}
	if migrated.RuntimeMigration == nil || migrated.RuntimeMigration.AuthorizedBy != "human:operator" ||
		migrated.RuntimeMigration.Reason != "pick up the fixed runtime" ||
		migrated.RuntimeMigration.At != "2026-12-18T18:05:00Z" ||
		!sameRuntimeVersions(migrated.RuntimeMigration.From, oldVersions) {
		t.Fatalf("migration = %+v", migrated.RuntimeMigration)
	}
	if migrated.Issue != original.Issue || migrated.Path != original.Path || migrated.RunDir != original.RunDir ||
		migrated.DecisionFile != original.DecisionFile || !sameStrings(migrated.RequiredResources, original.RequiredResources) {
		t.Fatalf("migration changed identity fields: before=%+v after=%+v", original, migrated)
	}
	rendered := renderLaunchEntry(migrated)
	if !strings.Contains(rendered, "runtime migration: human:operator") || !strings.Contains(rendered, "from runtime: hartebeest v0.18.0") {
		t.Fatalf("rendered = %q", rendered)
	}
	after, err := os.ReadFile(route)
	if err != nil || string(after) != string(before) {
		t.Fatalf("migration mutated route artifact: %v", err)
	}

	newVersions := &RuntimeVersions{Hartebeest: "v0.19.0", Blesbok: "v0.9.1", Klipspringer: "v0.12.1"}
	starter := &fakeLaunchStarter{result: HartebeestResult{PID: 5555, RuntimeVersions: newVersions}}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := starter.called()
	if len(calls) != 1 || calls[0].Route != route {
		t.Fatalf("starter calls = %+v, want route resume %s", calls, route)
	}
	finished, _ := queue.entryByTicket(entry.Ticket)
	if finished.Status != LaunchStatusRunning || !sameRuntimeVersions(finished.RuntimeVersions, newVersions) ||
		finished.RuntimeMigration == nil || !sameRuntimeVersions(finished.RuntimeMigration.From, oldVersions) {
		t.Fatalf("relaunched entry = %+v", finished)
	}
}

func TestMigrateRuntimeRefusesLiveProcessAndUnsafeStates(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRoute(t, queue, route, nil)

	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	queue.MarkStarted(entry.Ticket, HartebeestResult{PID: cmd.Process.Pid, Run: filepath.Dir(route)}, now())
	if _, err := queue.MigrateRuntime(entry.Ticket, MigrateRequest{AuthorizedBy: "human:operator", Reason: "live"}); err == nil || !strings.Contains(err.Error(), "live Hartebeest process") {
		t.Fatalf("live migration error = %v", err)
	}
	if !processRunning(cmd.Process.Pid) {
		t.Fatal("migration killed a live process")
	}
	// A decision suspension cannot be bypassed by migration.
	queue.MarkSuspended(entry.Ticket, 0, "planned", StateKindWork, LaunchSuspension{
		Reason: SuspensionDecision, Since: now().Format(time.RFC3339Nano), Finding: "needs operator",
	})
	if _, err := queue.MigrateRuntime(entry.Ticket, MigrateRequest{AuthorizedBy: "human:operator", Reason: "bypass"}); err == nil || !strings.Contains(err.Error(), "suspended on decision") {
		t.Fatalf("decision migration error = %v", err)
	}
	// A dependency/parked ticket must wait for its dependency instead of bypassing it.
	queue.MarkSuspended(entry.Ticket, 0, "planned", StateKindWork, LaunchSuspension{
		Reason: SuspensionDependency, Since: now().Format(time.RFC3339Nano),
		Dependency: &DependencySuspension{DependsOn: "owner/dependency#7", WakeWhen: WakeWhenTerminal},
	})
	if _, err := queue.MigrateRuntime(entry.Ticket, MigrateRequest{AuthorizedBy: "human:operator", Reason: "bypass"}); err == nil || !strings.Contains(err.Error(), "suspended on dependency") {
		t.Fatalf("dependency migration error = %v", err)
	}
	// An invalid authority is refused before changing the ticket.
	queue.MarkSuspended(entry.Ticket, 0, "planned", StateKindWork, LaunchSuspension{
		Reason: SuspensionFailure, Since: now().Format(time.RFC3339Nano), Finding: "retry",
	})
	if _, err := queue.MigrateRuntime(entry.Ticket, MigrateRequest{AuthorizedBy: "agent:nobody", Reason: "retry"}); err == nil {
		t.Fatal("non-human/policy migration authority accepted")
	}
}

func TestMCPMigrateQueueEntryAndToolListing(t *testing.T) {
	root, _ := newRoot(t)
	now := time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)
	controller := testController(t, root, &now, &fakeSteer{}, &fakeRegistry{}, time.Second)
	queue, err := OpenLaunchQueue(root, t.TempDir(), func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRoute(t, queue, route, nil)
	queue.MarkSuspended(entry.Ticket, 0, "planned", StateKindWork, LaunchSuspension{
		Reason: SuspensionFailure, Since: now.Format(time.RFC3339Nano), Finding: "stopped",
	})
	server := httptest.NewServer(testHandlerWithQueue(t, controller, nil, queue))
	defer server.Close()
	rpc, status := rpcCall(t, server.URL, "tools/list", nil, testProtocol, "")
	if status != 200 || rpc.Error != nil {
		t.Fatalf("tools/list: %d %+v", status, rpc.Error)
	}
	if !strings.Contains(string(rpc.Result), "migrate_queue_entry") || !strings.Contains(string(rpc.Result), "cleanup_orphans") {
		t.Fatalf("tools/list missing new tools: %s", rpc.Result)
	}
	result := toolCall(t, server.URL, "migrate_queue_entry", map[string]any{
		"ticket": entry.Ticket, "authorized_by": "human:operator", "reason": "new binaries",
	})
	if result.IsError {
		t.Fatalf("migrate_queue_entry = %+v", result)
	}
	var migrated LaunchEntry
	if err := json.Unmarshal(result.StructuredContent, &migrated); err != nil {
		t.Fatal(err)
	}
	if migrated.Status != LaunchStatusQueued || migrated.Action != "migrate-runtime" || migrated.RuntimeMigration == nil {
		t.Fatalf("migrated = %+v", migrated)
	}
}

func TestMigrateRuntimePreservesRunDirectoryAndDecisionFile(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	decision := filepath.Join(t.TempDir(), "decision.json")
	if err := os.WriteFile(decision, []byte(`{"version":1,"kind":"decision","decision":"answer"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	entry, _, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#1", DecisionFile: decision,
	})
	if err != nil {
		t.Fatal(err)
	}
	// A recorded running PID that has already exited is safe to migrate.
	exited := exec.Command("/bin/true")
	if err := exited.Start(); err != nil {
		t.Fatal(err)
	}
	deadPID := exited.Process.Pid
	if err := exited.Wait(); err != nil {
		t.Fatal(err)
	}
	queue.MarkStarted(entry.Ticket, HartebeestResult{PID: deadPID, Run: runDir}, now())
	migrated, err := queue.MigrateRuntime(entry.Ticket, MigrateRequest{
		AuthorizedBy: "human:operator", Reason: "new binaries after exit",
	})
	if err != nil {
		t.Fatal(err)
	}
	if migrated.Ticket != entry.Ticket || migrated.Kind != LaunchKindRun || migrated.Path != runDir ||
		migrated.RunDir != entry.RunDir || migrated.DecisionFile != decision || migrated.PID != 0 ||
		migrated.Status != LaunchStatusQueued {
		t.Fatalf("migrated = %+v, original = %+v", migrated, entry)
	}
	starter := &fakeLaunchStarter{result: HartebeestResult{PID: 7000}}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := starter.called()
	if len(calls) != 1 || calls[0].Run != runDir || calls[0].DecisionFile != decision {
		t.Fatalf("starter calls = %+v, want run %s with decision %s", calls, runDir, decision)
	}
}
