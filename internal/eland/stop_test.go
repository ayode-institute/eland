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
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeHeldLease(t *testing.T, stateDir string) {
	t.Helper()
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"v":1,"state":"held","leaseId":"lse_427","keys":["build:global","stack:development/x/blue"],"expiresAt":"2026-12-18T20:01:33Z"}`
	if err := os.WriteFile(filepath.Join(stateDir, "lease.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func startHartebeestChild(t *testing.T, runDir string, ignoreInterrupt bool) *exec.Cmd {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "signal-ready")
	command := exec.Command(os.Args[0], "resume", "--run", runDir)
	command.Args[0] = "hartebeest"
	command.Env = append(os.Environ(), "ELAND_TEST_CHILD=hartebeest", "ELAND_TEST_RUN_DIR="+runDir,
		"ELAND_TEST_SIGNAL_READY="+marker)
	if ignoreInterrupt {
		command.Env = append(command.Env, "ELAND_TEST_IGNORE_INT=1")
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
	})
	waitFor(t, func() bool { return hartebeestProcess(command.Process.Pid) })
	waitFor(t, func() bool {
		_, err := os.Stat(marker)
		return err == nil
	})
	return command
}

func startKlipspringerChild(t *testing.T, readyFile, marker string) *exec.Cmd {
	t.Helper()
	command := exec.Command(os.Args[0], "run")
	command.Args[0] = "klipspringer"
	command.Env = append(os.Environ(), "ELAND_TEST_CHILD=klipspringer", "ELAND_TEST_READY="+readyFile,
		"ELAND_TEST_SIGNAL_READY="+marker)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
	})
	for _, path := range []string{readyFile, marker} {
		waitFor(t, func() bool {
			_, err := os.Stat(path)
			return err == nil
		})
	}
	return command
}

// fakeStepStopper performs the stop locally; the production stopper asks
// Hartebeest, which owns Klipspringer.
type fakeStepStopper struct{ timeout time.Duration }

func (f fakeStepStopper) Stop(_ context.Context, readyFile string, force bool) (string, string, error) {
	ready, err := readReady(readyFile)
	if err != nil {
		return "not-found", err.Error(), nil
	}
	timeout := f.timeout
	if timeout <= 0 {
		timeout = time.Second
	}
	identity, identityErr := readProcessIdentity(ready.PID)
	if identityErr != nil {
		return "not-found", identityErr.Error(), nil
	}
	outcome, message := signalProcessAndWait(identity, timeout, force)
	return outcome, message, nil
}

func waitFor(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the test child")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A stopped Hartebeest whose lease is still in Kudu is not a clean stop: the
// result names the stale lease instead of reporting success.
func TestHartebeestStopReportsAStaleLease(t *testing.T) {
	runDir := t.TempDir()
	stateDir := filepath.Join(runDir, "state")
	writeHeldLease(t, stateDir)
	if err := os.WriteFile(filepath.Join(runDir, "planning.json"), []byte(`{"stateDir":"`+stateDir+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	child := startHartebeestChild(t, runDir, false)
	controller := NewHartebeestController(nil, &fakeRegistry{}, "/bin/true",
		"host", "run", time.Second, time.Second, nil)
	controller.SetLeaseInspector("", &fakeLeaseInspector{status: &LeaseStatus{LeaseID: "lse_427", Valid: true}})
	identity, identityErr := readProcessIdentity(child.Process.Pid)
	if identityErr != nil {
		t.Fatal(identityErr)
	}
	managed := &managedHartebeest{
		key: "run", run: runDir, pid: child.Process.Pid, identity: identity, done: make(chan struct{}),
	}
	result := controller.stopOne(context.Background(), managed, false)
	if result.Outcome != "lease-release-timeout" || result.ProcessOutcome != "stopped" {
		t.Fatalf("result = %+v, want a stopped process with a stale lease", result)
	}
	if result.Lease == nil || result.Lease.ExpiresAt == "" || len(result.Lease.Resources) != 2 {
		t.Fatalf("lease detail = %+v", result.Lease)
	}
}

// SIGKILL cannot run the writer's release path, so a forced stop that held a
// lease reports the TTL fallback rather than a release it cannot prove.
func TestHartebeestForcedStopReportsABypassedRelease(t *testing.T) {
	runDir := t.TempDir()
	stateDir := filepath.Join(runDir, "state")
	writeHeldLease(t, stateDir)
	if err := os.WriteFile(filepath.Join(runDir, "planning.json"), []byte(`{"stateDir":"`+stateDir+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	child := startHartebeestChild(t, runDir, true)
	controller := NewHartebeestController(nil, &fakeRegistry{}, "/bin/true",
		"host", "run", time.Second, 500*time.Millisecond, nil)
	controller.SetLeaseInspector("", &fakeLeaseInspector{status: &LeaseStatus{LeaseID: "lse_427", Valid: true}})
	identity, identityErr := readProcessIdentity(child.Process.Pid)
	if identityErr != nil {
		t.Fatal(identityErr)
	}
	managed := &managedHartebeest{
		key: "run", run: runDir, pid: child.Process.Pid, identity: identity, done: make(chan struct{}),
	}
	result := controller.stopOne(context.Background(), managed, true)
	if result.Outcome != "lease-release-bypassed" || result.ProcessOutcome != "forced" {
		t.Fatalf("result = %+v, want a forced stop with a bypassed release", result)
	}
}

// stop_instances checks the route's lease too. The Klipspringer child stops, but
// the lease the run still holds stays visible.
func TestKlipspringerStopReportsAStaleLease(t *testing.T) {
	root, _ := newRoot(t)
	now := time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)
	registry := &fakeRegistry{}
	controller := testController(t, root, &now, &fakeSteer{}, registry, time.Second)
	controller.SetLeaseInspector(&fakeLeaseInspector{status: &LeaseStatus{LeaseID: "lse_427", Valid: true}})
	readyFile := filepath.Join(t.TempDir(), "ready.json")
	marker := filepath.Join(t.TempDir(), "signal-ready")
	child := startKlipspringerChild(t, readyFile, marker)
	stateDir := t.TempDir()
	writeHeldLease(t, stateDir)
	target := stopTarget{
		issue: "owner/project#1", step: "implemented", instance: "inst-1",
		readyFile: readyFile, pid: child.Process.Pid, stateDir: stateDir,
	}
	result := controller.stopOne(context.Background(), target, false)
	if result.Outcome != "lease-release-timeout" || result.ProcessOutcome != "stopped" {
		t.Fatalf("result = %+v, want a stopped child with a stale lease", result)
	}
	seen := map[string]bool{}
	for _, row := range registry.rows {
		seen[row.Action] = true
	}
	if !seen["stop-succeeded"] || !seen["lease-release-timeout"] {
		t.Fatalf("intervention rows = %+v", registry.rows)
	}
}

func TestHartebeestStopperReadsTheWrapperOutcome(t *testing.T) {
	argsPath := filepath.Join(t.TempDir(), "args.txt")
	script := filepath.Join(t.TempDir(), "fake-hartebeest")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$ARGS_FILE\"\necho '{\"pid\":42,\"outcome\":\"stopped\",\"message\":\"\"}'\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARGS_FILE", argsPath)
	outcome, message, err := (HartebeestStopper{Binary: script, Timeout: 2 * time.Second}).
		Stop(context.Background(), "/state/ready.json", true)
	if err != nil || outcome != "stopped" || message != "" {
		t.Fatalf("stop = %q %q %v", outcome, message, err)
	}
	args, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	want := "stop\n--ready-file\n/state/ready.json\n--timeout\n2s\n--force\n"
	if string(args) != want {
		t.Fatalf("args = %q, want %q", args, want)
	}
}

// The wrapper may spend its full --timeout, then 5s on the force path, before
// it reports. The outer deadline must leave room for that report: killing it
// early would turn the wrapper's outcome into a generic signal error.
func TestHartebeestStopperKeepsTheWrapperOutcomeWhenItIsSlow(t *testing.T) {
	script := filepath.Join(t.TempDir(), "fake-hartebeest")
	body := "#!/bin/sh\nsleep 5.3\necho '{\"pid\":42,\"outcome\":\"timeout\",\"message\":\"pid 42 survived SIGKILL\"}'\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	outcome, message, err := (HartebeestStopper{Binary: script, Timeout: 100 * time.Millisecond}).
		Stop(context.Background(), "/state/ready.json", true)
	if err != nil || outcome != "timeout" || !strings.Contains(message, "survived SIGKILL") {
		t.Fatalf("slow stop = %q %q %v", outcome, message, err)
	}
}

type refusingStepStopper struct{}

func (refusingStepStopper) Stop(context.Context, string, bool) (string, string, error) {
	return "refused", "not this run", nil
}

// A refused stop never touched the process; suppressing the instance would hide
// a step Eland did not stop from the monitor for the stop window.
func TestRefusedStopDoesNotSuppressTheInstance(t *testing.T) {
	root, _ := newRoot(t)
	now := time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)
	controller := testController(t, root, &now, &fakeSteer{}, &fakeRegistry{}, time.Second)
	controller.SetStepStopper(refusingStepStopper{})
	readyFile := filepath.Join(t.TempDir(), "ready.json")
	body, _ := json.Marshal(map[string]any{
		"url": "http://127.0.0.1:1", "sessionID": "ses_refused", "pid": os.Getpid(),
	})
	if err := os.WriteFile(readyFile, body, 0o600); err != nil {
		t.Fatal(err)
	}
	result := controller.stopOne(context.Background(), stopTarget{readyFile: readyFile}, false)
	if result.Outcome != "refused" {
		t.Fatalf("result = %+v", result)
	}
	if controller.monitor.isSuppressed(readyFile, time.Now()) {
		t.Fatal("a refused stop suppressed the instance")
	}
}

// A recycled PID that now names a live replacement Hartebeest is never signalled.
func TestHartebeestStopRefusesARecycledPidReplacement(t *testing.T) {
	runDir := t.TempDir()
	child := startHartebeestChild(t, runDir, false)
	identity, err := readProcessIdentity(child.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	stale := identity
	stale.StartTicks++
	controller := NewHartebeestController(nil, &fakeRegistry{}, "/bin/true",
		"host", "run", time.Second, time.Second, nil)
	managed := &managedHartebeest{
		key: "run", run: runDir, pid: child.Process.Pid, identity: stale, done: make(chan struct{}),
	}
	result := controller.stopOne(context.Background(), managed, true)
	if result.Outcome != "refused" {
		t.Fatalf("result = %+v, want refused for a stale identity", result)
	}
	if !identity.matches() {
		t.Fatal("stop killed a live replacement process at a recycled PID")
	}
}
