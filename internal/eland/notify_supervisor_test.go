// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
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

func fakeNotifyBinary(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "eland-notify")
	body := "#!/bin/sh\ntrap 'exit 0' TERM INT\nwhile :; do sleep 1; done\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestEnsureNotifyLaunchesOnceAndAttaches(t *testing.T) {
	dir := t.TempDir()
	options := NotifySupervisorOptions{
		Binary:          fakeNotifyBinary(t, dir),
		NotificationDir: filepath.Join(dir, "daemon-notification"),
		ConfigPath:      filepath.Join(dir, "config.json"),
		StorageRoot:     filepath.Join(dir, "storage"),
		Wait:            200 * time.Millisecond,
	}
	logger := log.New(io.Discard, "", 0)
	if err := EnsureNotify(options, logger); err != nil {
		t.Fatalf("first EnsureNotify: %v", err)
	}
	pidFile := notifyPIDFile(options)
	body, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("pid file: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(body)))
	if err != nil || pid <= 0 {
		t.Fatalf("pid file content = %q", body)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

	before := time.Now()
	if err := EnsureNotify(options, logger); err != nil {
		t.Fatalf("second EnsureNotify: %v", err)
	}
	if elapsed := time.Since(before); elapsed > time.Second {
		t.Fatalf("second EnsureNotify took %s; it launched a duplicate", elapsed)
	}
	again, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(again)) != strconv.Itoa(pid) {
		t.Fatalf("pid changed from %d to %q", pid, again)
	}
}

func TestNotifyRunningRefusesForeignAndStalePids(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "eland-notify.pid")
	notificationDir := filepath.Join(dir, "daemon-notification")
	configPath := filepath.Join(dir, "config.json")

	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if pid, running := notifyRunning(pidFile, notificationDir, configPath); running || pid != 0 {
		t.Fatalf("foreign live pid adopted: %d", pid)
	}
	if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
		t.Fatalf("foreign pid file survived: %v", err)
	}
	if err := os.WriteFile(pidFile, []byte("999999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if pid, running := notifyRunning(pidFile, notificationDir, configPath); running || pid != 0 {
		t.Fatalf("dead pid adopted: %d", pid)
	}
	if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
		t.Fatalf("dead pid file survived: %v", err)
	}
}

func TestEnsureNotifyValidatesPaths(t *testing.T) {
	options := NotifySupervisorOptions{
		Binary: "/bin/true", NotificationDir: "relative", ConfigPath: "/tmp/config.json", StorageRoot: t.TempDir(),
	}
	if err := EnsureNotify(options, log.New(io.Discard, "", 0)); err == nil {
		t.Fatal("relative notification directory was accepted")
	}
	options.NotificationDir = filepath.Join(t.TempDir(), "notify")
	options.ConfigPath = "relative-config.json"
	if err := EnsureNotify(options, log.New(io.Discard, "", 0)); err == nil {
		t.Fatal("relative config path was accepted")
	}
}
