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
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeWorker writes a shell script that stays alive, so the launch path can be
// exercised without a real Nyala binary.
func fakeWorker(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "nyala")
	script := "#!/bin/sh\nwhile true; do sleep 1; done\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// fakeWorkerRecordingArgs writes the arguments it was launched with beside the
// script, so a test can assert the exact Nyala command Eland built.
func fakeWorkerRecordingArgs(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "nyala-recording")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$0.args\"\nwhile true; do sleep 1; done\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func workerArgs(t *testing.T, binary string) []string {
	t.Helper()
	raw, err := os.ReadFile(binary + ".args")
	if err != nil {
		t.Fatalf("worker arguments: %v", err)
	}
	return strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
}

func killWorker(t *testing.T, config RegistryConfig) {
	t.Helper()
	raw, err := os.ReadFile(queuePIDFile(config))
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return
	}
	if process, err := os.FindProcess(pid); err == nil {
		_ = process.Kill()
		for i := 0; i < 50; i++ {
			if err := process.Signal(syscall.Signal(0)); err != nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

// TestEnsureQueueWorkerRefusesWithoutProjects pins the configuration rule: a
// worker with no project handlers would refuse every job it claimed.
func TestEnsureQueueWorkerRefusesWithoutProjects(t *testing.T) {
	logger := log.New(os.Stderr, "", 0)
	previousCheck := queueMountCheck
	queueMountCheck = func(string) (string, error) { return "/mount", nil }
	t.Cleanup(func() { queueMountCheck = previousCheck })
	err := EnsureQueueWorker(RegistryConfig{
		RegistryDirectory: t.TempDir(),
		Mount:             MountConfig{ControlSocket: "/run/sassaby.sock"},
		Queue:             QueueConfig{Ensure: true},
	}, logger)
	if err == nil || !strings.Contains(err.Error(), "project") {
		t.Fatalf("error = %v, want a refusal naming projects", err)
	}
}

// TestEnsureQueueWorkerRefusesAPlainDirectory is the Sassaby requirement stated
// as a test: Nyala's compare-and-swap is the filesystem's, so a plain directory
// would turn a claim into an overwrite.
func TestEnsureQueueWorkerRefusesAPlainDirectory(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "oribi")
	writeProjectBoard(t, project, true, "board-transition-oribi")
	logger := log.New(os.Stderr, "", 0)
	err := EnsureQueueWorker(RegistryConfig{
		RegistryDirectory: dir,
		StorageRoot:       filepath.Join(dir, "state"),
		Projects:          []string{project},
		Queue:             QueueConfig{Ensure: true},
	}, logger)
	if err == nil || !strings.Contains(err.Error(), "not on a Sassaby mount") {
		t.Fatalf("error = %v, want a refusal naming the mount", err)
	}
}

// TestWorkerRunningAdoptsOnlyItsOwnProcess is the attach rule: a live pid whose
// command line does not name the store is not a worker, and a stale pid file is
// cleared rather than adopted.
func TestWorkerRunningAdoptsOnlyItsOwnProcess(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "nyala.pid")

	// This test process is alive, but it is not a worker for the store.
	if pid, running := workerRunning(pidFile, "/store/root"); running || pid != 0 {
		t.Fatalf("an absent pid file adopted pid %d", pid)
	}
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if pid, running := workerRunning(pidFile, "/store/root"); running || pid != 0 {
		t.Fatalf("a foreign live pid was adopted: %d", pid)
	}
	if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
		t.Fatalf("the stale pid file survived: %v", err)
	}

	// A dead pid is stale too.
	if err := os.WriteFile(pidFile, []byte("999999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, running := workerRunning(pidFile, "/store/root"); running {
		t.Fatal("a dead pid was adopted")
	}
}

// TestEnsureQueueWorkerLaunchesOnceAndAttaches is the launch-then-attach path: a
// worker that stays up is recorded, and a second call adopts it instead of
// starting a second one.
func TestEnsureQueueWorkerLaunchesOnceAndAttaches(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "oribi")
	writeProjectBoard(t, project, true, "board-transition-oribi")
	config := RegistryConfig{
		RegistryDirectory: dir,
		StorageRoot:       filepath.Join(dir, "state"),
		Projects:          []string{project},
		Mount:             MountConfig{ControlSocket: filepath.Join(dir, "sassaby.sock")},
		Queue: QueueConfig{
			Ensure:     true,
			Binary:     fakeWorker(t, dir),
			StoreRoot:  dir, // the guard is skipped by the test hook below
			WaitMillis: 200,
		},
	}
	// The mount guard is exercised by its own test; this one exercises launch and
	// attach, so it stands in a mount for the duration.
	previousCheck := queueMountCheck
	queueMountCheck = func(string) (string, error) { return "/mount", nil }
	t.Cleanup(func() { queueMountCheck = previousCheck })

	logger := log.New(os.Stderr, "", 0)
	if err := EnsureQueueWorker(config, logger); err != nil {
		t.Fatalf("first ensure error = %v", err)
	}
	pidFile := queuePIDFile(config)
	body, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("pid file: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(body)))
	if err != nil {
		t.Fatalf("pid file content %q", body)
	}
	t.Cleanup(func() {
		if process, err := os.FindProcess(pid); err == nil {
			_ = process.Kill()
		}
	})

	// A second ensure adopts the running worker: no second process, same pid.
	before := time.Now()
	if err := EnsureQueueWorker(config, logger); err != nil {
		t.Fatalf("second ensure error = %v", err)
	}
	if elapsed := time.Since(before); elapsed > time.Second {
		t.Fatalf("the second ensure took %s: it launched again rather than attaching", elapsed)
	}
	again, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(again)) != strconv.Itoa(pid) {
		t.Fatalf("pid changed from %d to %q: a second worker was launched", pid, again)
	}
}

// TestSassabyMountForAcceptsASubdirectory pins the layout decision: the queue
// store lives under the registry mount, and the compare-and-swap it uses is
// still the mount's, so requiring the exact mountpoint would refuse a correct
// configuration.
func TestSassabyMountForAcceptsASubdirectory(t *testing.T) {
	mountinfo := "36 35 0:32 / /home/op/eland/registry rw,nosuid,nodev - fuse.sassaby sassaby rw\n" +
		"37 35 0:33 / /home/op/eland/registry/_queue rw - fuse.sassaby sassaby rw\n"
	// The parser reads /proc/self/mountinfo, so exercise the pure predicate.
	best, ok := sassabyAncestorIn(mountinfo, "/home/op/eland/registry/_queue/deeper")
	if !ok || best != "/home/op/eland/registry/_queue" {
		t.Fatalf("ancestor = %q, %t; want the nearest mount", best, ok)
	}
	best, ok = sassabyAncestorIn(mountinfo, "/home/op/eland/registry/00")
	if !ok || best != "/home/op/eland/registry" {
		t.Fatalf("ancestor = %q, %t; want the registry mount", best, ok)
	}
	if _, ok := sassabyAncestorIn(mountinfo, "/home/op/elsewhere"); ok {
		t.Fatal("a path outside every mount was accepted")
	}
	if _, ok := sassabyAncestorIn(mountinfo, "/home/op/eland/registryX"); ok {
		t.Fatal("a sibling sharing a prefix was accepted as inside the mount")
	}
}

// TestMonitorReassertsTheQueueWorkerOnEachScan pins the supervision rule: the
// worker is ensured after every scan, so one that dies is brought back without an
// operator restarting Eland.
func TestMonitorReassertsTheQueueWorkerOnEachScan(t *testing.T) {
	ticks := make(chan struct{}, 4)
	config := Config{
		Root:       t.TempDir(),
		Interval:   10 * time.Millisecond,
		StaleAfter: time.Second,
		Cooldown:   time.Second,
		Registry:   SassabyRegistry{},
		Steer:      HartebeestSteerer{Binary: "true"},
		Host:       "test",
		Run:        "test/run",
		Logger:     log.New(io.Discard, "", 0),
		OnTick:     func() { ticks <- struct{}{} },
	}
	monitor, err := New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- monitor.Run(ctx) }()
	select {
	case <-ticks:
	case <-time.After(3 * time.Second):
		t.Fatal("a scan tick did not run the host work")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run() did not return after cancellation")
	}
}

func writeProjectBoard(t *testing.T, root string, enabled bool, kind string) {
	t.Helper()
	board := filepath.Join(root, ".agents", "board")
	if err := os.MkdirAll(board, 0o755); err != nil {
		t.Fatal(err)
	}
	boardMap := map[string]any{"version": 1, "enabled": enabled}
	raw, _ := json.Marshal(boardMap)
	if err := os.WriteFile(filepath.Join(board, "transition-map.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	handlers := []map[string]any{{
		"kind": kind, "program": ".agents/board/transition-adaptor.py",
		"ttlSeconds": 120, "maxAttempts": 5,
	}}
	raw, _ = json.Marshal(handlers)
	if err := os.WriteFile(filepath.Join(board, "transition-handlers.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(board, "transition-adaptor.py")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestComposeQueueHandlersMergesEnabledProjects(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "oribi")
	writeProjectBoard(t, project, true, "board-transition-oribi")
	config := RegistryConfig{
		StorageRoot: filepath.Join(root, "state"),
		Queue:       QueueConfig{Ensure: true},
		Projects:    []string{project},
	}
	composed, err := ComposeQueueHandlers(config)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(composed)
	if err != nil {
		t.Fatal(err)
	}
	var handlers []map[string]any
	if err := json.Unmarshal(raw, &handlers); err != nil {
		t.Fatal(err)
	}
	if len(handlers) != 1 {
		t.Fatalf("handlers = %v, want one project handler", handlers)
	}
	if handlers[0]["kind"] != "board-transition-oribi" {
		t.Fatalf("project kind = %v", handlers[0]["kind"])
	}
	if program, _ := handlers[0]["program"].(string); !filepath.IsAbs(program) {
		t.Fatalf("project program was not resolved: %v", program)
	}
}

func TestComposeQueueHandlersSkipsDisabledProjects(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "oribi")
	writeProjectBoard(t, project, false, "board-transition-oribi")
	_, err := ComposeQueueHandlers(RegistryConfig{
		StorageRoot: filepath.Join(root, "state"),
		Projects:    []string{project},
	})
	if err == nil {
		t.Fatal("a configuration with no enabled project handler was accepted")
	}
}

func TestComposeQueueHandlersRefusesDuplicateKind(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "oribi")
	second := filepath.Join(root, "blesbok")
	writeProjectBoard(t, first, true, "board-transition-same")
	writeProjectBoard(t, second, true, "board-transition-same")
	_, err := ComposeQueueHandlers(RegistryConfig{
		StorageRoot: filepath.Join(root, "state"),
		Queue:       QueueConfig{Ensure: true},
		Projects:    []string{first, second},
	})
	if err == nil || !strings.Contains(err.Error(), "already declared") {
		t.Fatalf("duplicate kind error = %v", err)
	}
}

// TestEnsureQueueWorkerPassesSassabySocket is the worker-start contract: Nyala's
// transactional queue requires the Sassaby control socket, and Eland passes the
// resolved socket explicitly whether configured or derived from mount.ensure.
func TestEnsureQueueWorkerPassesSassabySocket(t *testing.T) {
	previousCheck := queueMountCheck
	queueMountCheck = func(string) (string, error) { return "/mount", nil }
	t.Cleanup(func() { queueMountCheck = previousCheck })

	dir := t.TempDir()
	project := filepath.Join(dir, "oribi")
	writeProjectBoard(t, project, true, "board-transition-oribi")
	cases := []struct {
		name          string
		controlSocket string
		derive        bool
	}{
		{name: "explicit control socket", controlSocket: filepath.Join(dir, "configured.sock")},
		{name: "derived from mount ensure", derive: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workdir := t.TempDir()
			storageRoot := filepath.Join(workdir, "state")
			binary := fakeWorkerRecordingArgs(t, workdir)
			mount := MountConfig{ControlSocket: tc.controlSocket}
			want := tc.controlSocket
			if tc.derive {
				mount = MountConfig{Ensure: true}
				want = filepath.Join(storageRoot, ".sassaby", "control.sock")
			}
			config := RegistryConfig{
				RegistryDirectory: dir,
				StorageRoot:       storageRoot,
				Projects:          []string{project},
				Mount:             mount,
				Queue: QueueConfig{
					Ensure:     true,
					Binary:     binary,
					StoreRoot:  dir,
					WaitMillis: 200,
				},
			}
			if err := EnsureQueueWorker(config, log.New(io.Discard, "", 0)); err != nil {
				t.Fatalf("EnsureQueueWorker() error = %v", err)
			}
			t.Cleanup(func() { killWorker(t, config) })
			args := workerArgs(t, binary)
			found := false
			for i, arg := range args {
				if arg == "--sassaby-socket" {
					found = true
					if i+1 >= len(args) || args[i+1] != want {
						t.Fatalf("--sassaby-socket value = %q, want %q (args %v)", args[i+1:], want, args)
					}
				}
			}
			if !found {
				t.Fatalf("worker args %v do not pass --sassaby-socket %s", args, want)
			}
		})
	}
}

// TestEnsureQueueWorkerRefusesWithoutControlSocket pins the refusal: a
// transactional Nyala worker cannot run without a control socket, so Eland
// names the missing configuration instead of launching a worker that exits.
func TestEnsureQueueWorkerRefusesWithoutControlSocket(t *testing.T) {
	previousCheck := queueMountCheck
	queueMountCheck = func(string) (string, error) { return "/mount", nil }
	t.Cleanup(func() { queueMountCheck = previousCheck })

	dir := t.TempDir()
	project := filepath.Join(dir, "oribi")
	writeProjectBoard(t, project, true, "board-transition-oribi")
	binary := fakeWorkerRecordingArgs(t, dir)
	config := RegistryConfig{
		RegistryDirectory: dir,
		StorageRoot:       filepath.Join(dir, "state"),
		Projects:          []string{project},
		Queue: QueueConfig{
			Ensure:     true,
			Binary:     binary,
			StoreRoot:  dir,
			WaitMillis: 200,
		},
	}
	err := EnsureQueueWorker(config, log.New(io.Discard, "", 0))
	if !errors.Is(err, ErrRegistryConfig) || !strings.Contains(err.Error(), "control socket") {
		t.Fatalf("EnsureQueueWorker() error = %v, want ErrRegistryConfig naming the control socket", err)
	}
	if _, statErr := os.Stat(binary + ".args"); !os.IsNotExist(statErr) {
		t.Fatalf("worker was launched without a control socket (stat error %v)", statErr)
	}
}
