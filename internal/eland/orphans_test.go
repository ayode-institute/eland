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
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func writeSyntheticProcess(t *testing.T, procRoot string, pid, ppid int, state string, ticks uint64, boot string, args []string) {
	t.Helper()
	dir := filepath.Join(procRoot, strconv.Itoa(pid))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	fields := make([]string, 20)
	for index := range fields {
		fields[index] = "0"
	}
	fields[0] = state
	fields[1] = strconv.Itoa(ppid)
	fields[19] = strconv.FormatUint(ticks, 10)
	stat := fmt.Sprintf("%d (fixture) %s\n", pid, strings.Join(fields, " "))
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(strings.Join(args, "\x00")+"\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	bootDir := filepath.Join(procRoot, "sys", "kernel", "random")
	if err := os.MkdirAll(bootDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bootDir, "boot_id"), []byte(boot+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func removeSyntheticProcess(t *testing.T, procRoot string, pid int) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(procRoot, strconv.Itoa(pid))); err != nil {
		t.Fatal(err)
	}
}

type orphanFixture struct {
	procRoot  string
	runConfig string
	readyFile string
}

// writeOrphanTree builds a synthetic /proc tree with an orphan Klipspringer
// supervisor (pid 200, PPID 1), its guardian (201) and Blesbok child (202), plus
// one unrelated live process (300).
func writeOrphanTree(t *testing.T, readyMode string) orphanFixture {
	t.Helper()
	procRoot := t.TempDir()
	stepDir := t.TempDir()
	runConfig := filepath.Join(stepDir, "launch.json")
	readyFile := filepath.Join(stepDir, "ready.json")
	launch := map[string]any{
		"version": 1,
		"options": map[string]any{
			"issue-ref":  "owner/project#1",
			"step":       "planned-1",
			"ready-file": readyFile,
			"blesbok":    "/opt/blesbok",
		},
		"parameters": map[string]any{},
	}
	encoded, err := json.Marshal(launch)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runConfig, append(encoded, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	const boot = "boot-orphan"
	switch readyMode {
	case "matching":
		ready := map[string]any{
			"url": "http://127.0.0.1:1", "sessionID": "ses_orphan", "pid": 200,
			"supervisor": map[string]any{"pid": 200, "ticksSinceBoot": "1000", "bootId": boot},
		}
		body, _ := json.Marshal(ready)
		if err := os.WriteFile(readyFile, append(body, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	case "mismatch":
		ready := map[string]any{
			"url": "http://127.0.0.1:1", "sessionID": "ses_orphan", "pid": 200,
			"supervisor": map[string]any{"pid": 200, "ticksSinceBoot": "9999", "bootId": boot},
		}
		body, _ := json.Marshal(ready)
		if err := os.WriteFile(readyFile, append(body, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	case "missing":
	}
	writeSyntheticProcess(t, procRoot, 200, 1, "S", 1000, boot,
		[]string{"/opt/eland/klipspringer", "run", "--run-config", runConfig})
	writeSyntheticProcess(t, procRoot, 201, 200, "S", 1001, boot,
		[]string{"/opt/eland/klipspringer", "__guardian", "200", "1000", boot, "--", "/opt/blesbok"})
	writeSyntheticProcess(t, procRoot, 202, 201, "S", 1002, boot,
		[]string{"/opt/eland/blesbok", "-config", "/tmp/config.json"})
	writeSyntheticProcess(t, procRoot, 300, 1, "S", 3000, boot, []string{"/bin/sleep", "30"})
	return orphanFixture{procRoot: procRoot, runConfig: runConfig, readyFile: readyFile}
}

func TestDiscoverOrphansRequiresDeadParentAndMatchingIdentity(t *testing.T) {
	fixture := writeOrphanTree(t, "matching")
	candidates, err := discoverOrphans(fixture.procRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 {
		t.Fatalf("candidates = %+v, want one", candidates)
	}
	got := candidates[0]
	if got.PID != 200 || got.StartTicks != 1000 || got.BootID != "boot-orphan" || got.ParentPID != 1 ||
		got.RunConfig != fixture.runConfig || got.ReadyFile != fixture.readyFile ||
		got.Issue != "owner/project#1" || got.Step != "planned-1" || len(got.Tree) != 2 ||
		got.Tree[0].PID != 201 || got.Tree[1].PID != 202 {
		t.Fatalf("candidate = %+v", got)
	}

	// A ready file whose recorded supervisor identity disagrees refuses the candidate.
	mismatch := writeOrphanTree(t, "mismatch")
	if candidates, err := discoverOrphans(mismatch.procRoot); err != nil || len(candidates) != 0 {
		t.Fatalf("mismatched ready identity candidates = %+v err=%v", candidates, err)
	}
	// Legacy orphan without a ready file is still discoverable, using its /proc identity.
	missing := writeOrphanTree(t, "missing")
	if candidates, err := discoverOrphans(missing.procRoot); err != nil || len(candidates) != 1 || candidates[0].PID != 200 {
		t.Fatalf("missing ready candidates = %+v err=%v", candidates, err)
	}
	// A Klipspringer whose parent Hartebeest is still alive (PPID != 1) is not an orphan.
	alive := writeOrphanTree(t, "matching")
	writeSyntheticProcess(t, alive.procRoot, 400, 450, "S", 4000, "boot-orphan", []string{"/opt/eland/hartebeest", "run"})
	writeSyntheticProcess(t, alive.procRoot, 401, 400, "S", 4001, "boot-orphan",
		[]string{"/opt/eland/klipspringer", "run", "--run-config", alive.runConfig})
	if candidates, err := discoverOrphans(alive.procRoot); err != nil || len(candidates) != 1 || candidates[0].PID != 200 {
		t.Fatalf("live-parent candidates = %+v err=%v, want only the reparented PID 200", candidates, err)
	}
}

func TestCleanupOrphansDryRunAndIdentityScopedStop(t *testing.T) {
	fixture := writeOrphanTree(t, "matching")
	controller := NewController(nil, &fakeRegistry{}, "host", "run", 100*time.Millisecond, nil)
	controller.procRoot = fixture.procRoot
	signals := make([]string, 0)
	controller.signalProcess = func(pid int, sig syscall.Signal) error {
		signals = append(signals, fmt.Sprintf("%d:%s", pid, sig))
		if pid == 200 && sig == syscall.SIGTERM {
			removeSyntheticProcess(t, fixture.procRoot, 200)
			removeSyntheticProcess(t, fixture.procRoot, 201)
			removeSyntheticProcess(t, fixture.procRoot, 202)
		}
		return nil
	}
	dry, err := controller.CleanupOrphans(context.Background(), OrphanCleanupRequest{})
	if err != nil || len(dry) != 1 || dry[0].Outcome != "listed" || len(signals) != 0 {
		t.Fatalf("dry run = %+v err=%v signals=%v", dry, err, signals)
	}
	stopped, err := controller.CleanupOrphans(context.Background(), OrphanCleanupRequest{Apply: true})
	if err != nil || len(stopped) != 1 || stopped[0].Outcome != "stopped" {
		t.Fatalf("stop = %+v err=%v", stopped, err)
	}
	if len(signals) != 1 || signals[0] != fmt.Sprintf("200:%s", syscall.SIGTERM) {
		t.Fatalf("signals = %v, want only the verified root SIGTERM", signals)
	}
	if _, err := os.Stat(filepath.Join(fixture.procRoot, "300")); err != nil {
		t.Fatal("unrelated process was removed")
	}
}

func TestCleanupOrphansForceKillsOnlyVerifiedTreeIdentities(t *testing.T) {
	fixture := writeOrphanTree(t, "matching")
	controller := NewController(nil, &fakeRegistry{}, "host", "run", 30*time.Millisecond, nil)
	controller.procRoot = fixture.procRoot
	events := make([]string, 0)
	controller.signalProcess = func(pid int, sig syscall.Signal) error {
		events = append(events, fmt.Sprintf("%d:%s", pid, sig))
		if sig == syscall.SIGKILL && (pid == 200 || pid == 201 || pid == 202) {
			removeSyntheticProcess(t, fixture.procRoot, pid)
		}
		return nil
	}
	results, err := controller.CleanupOrphans(context.Background(), OrphanCleanupRequest{Apply: true, Force: true})
	if err != nil || len(results) != 1 || results[0].Outcome != "forced" {
		t.Fatalf("force cleanup = %+v err=%v events=%v", results, err, events)
	}
	joined := strings.Join(events, ",")
	if !strings.Contains(joined, fmt.Sprintf("200:%s", syscall.SIGTERM)) ||
		!strings.Contains(joined, fmt.Sprintf("200:%s", syscall.SIGKILL)) ||
		!strings.Contains(joined, fmt.Sprintf("201:%s", syscall.SIGKILL)) ||
		!strings.Contains(joined, fmt.Sprintf("202:%s", syscall.SIGKILL)) {
		t.Fatalf("events = %v", events)
	}
	if strings.Contains(joined, "300:") {
		t.Fatalf("unrelated process was signalled: %v", events)
	}
}

func TestCleanupOrphansRefusesRecycledPidAndLeavesReplacementAlive(t *testing.T) {
	fixture := writeOrphanTree(t, "matching")
	controller := NewController(nil, &fakeRegistry{}, "host", "run", 30*time.Millisecond, nil)
	controller.procRoot = fixture.procRoot
	signals := make([]string, 0)
	controller.signalProcess = func(pid int, sig syscall.Signal) error {
		signals = append(signals, fmt.Sprintf("%d:%s", pid, sig))
		if pid == 200 && sig == syscall.SIGTERM {
			// After the tree identity was captured, the child PID 201 is
			// replaced with a different start-ticks process.
			writeSyntheticProcess(t, fixture.procRoot, 201, 200, "S", 9999, "boot-orphan",
				[]string{"/opt/eland/blesbok", "-replacement"})
		}
		if sig == syscall.SIGKILL && (pid == 200 || pid == 202) {
			removeSyntheticProcess(t, fixture.procRoot, pid)
		}
		return nil
	}
	results, err := controller.CleanupOrphans(context.Background(), OrphanCleanupRequest{Apply: true, Force: true})
	if err != nil || len(results) != 1 || results[0].Outcome != "forced" {
		t.Fatalf("cleanup = %+v err=%v signals=%v", results, err, signals)
	}
	for _, event := range signals {
		if strings.HasPrefix(event, "201:") {
			t.Fatalf("replacement pid 201 was signalled: %v", signals)
		}
	}
	if _, err := os.Stat(filepath.Join(fixture.procRoot, "201")); err != nil {
		t.Fatal("replacement process was removed")
	}

	// A stale root identity is refused before any signal.
	stale := writeOrphanTree(t, "matching")
	controller2 := NewController(nil, &fakeRegistry{}, "host", "run", 30*time.Millisecond, nil)
	controller2.procRoot = stale.procRoot
	called := false
	controller2.signalProcess = func(int, syscall.Signal) error {
		called = true
		return nil
	}
	candidates, err := discoverOrphans(stale.procRoot)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("fixture candidates = %+v err=%v", candidates, err)
	}
	writeSyntheticProcess(t, stale.procRoot, 200, 1, "S", 5555, "boot-orphan",
		[]string{"/opt/eland/klipspringer", "run", "--run-config", stale.runConfig})
	// Apply over the mutated proc tree sees no candidate for PID 200.
	results, err = controller2.CleanupOrphans(context.Background(), OrphanCleanupRequest{Apply: true, PIDs: []int{200}})
	if err != nil || len(results) != 1 || results[0].Outcome == "stopped" || called {
		t.Fatalf("stale cleanup = %+v err=%v called=%v", results, err, called)
	}
}

func TestMCPCleanupOrphansListsOnlyByDefault(t *testing.T) {
	fixture := writeOrphanTree(t, "missing")
	root, _ := newRoot(t)
	now := time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)
	controller := testController(t, root, &now, &fakeSteer{}, &fakeRegistry{}, time.Second)
	controller.procRoot = fixture.procRoot
	signalled := false
	controller.signalProcess = func(int, syscall.Signal) error {
		signalled = true
		return nil
	}
	server := httptest.NewServer(testHandler(t, controller, nil))
	defer server.Close()
	result := toolCall(t, server.URL, "cleanup_orphans", map[string]any{})
	if result.IsError {
		t.Fatalf("cleanup_orphans = %+v", result)
	}
	var payload struct {
		Results []OrphanCleanupResult `json:"results"`
	}
	if err := json.Unmarshal(result.StructuredContent, &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Results) != 1 || payload.Results[0].Outcome != "listed" || payload.Results[0].Orphan.PID != 200 || signalled {
		t.Fatalf("payload = %+v signalled=%v", payload, signalled)
	}
}
