// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// queueMountCheck is the mount guard, as a variable so a test can exercise the
// launch path without inventing a FUSE filesystem. A queue store may sit in a
// subdirectory of the mount.
var queueMountCheck = SassabyMountFor

// EnsureQueueWorker proves a Nyala worker is draining the queue and, when the
// configuration asks for it, starts one and waits for it to stay up.
//
// Attach beats launch: a worker already running against this store is the
// desired state, and a second one would double the concurrency behind the
// operator's back. A pid file names the worker; a pid that is alive but whose
// command line no longer mentions this store is treated as stale, because a
// recycled pid is not a worker.
func EnsureQueueWorker(config RegistryConfig, logger *log.Logger) error {
	queue := config.Queue
	if !queue.Ensure {
		return nil
	}
	storeRoot, err := queueStoreRoot(config)
	if err != nil {
		return err
	}
	mountpoint, err := queueMountCheck(storeRoot)
	if err != nil {
		return err
	}
	if mountpoint == "" {
		// Nyala's compare-and-swap is the filesystem's; a plain directory would
		// turn a claim into an overwrite, so this is refused rather than degraded.
		return fmt.Errorf("%w: queue.storeRoot %s is not on a Sassaby mount", ErrRegistryConfig, storeRoot)
	}
	handlers := strings.TrimSpace(queue.Handlers)
	if handlers == "" {
		return fmt.Errorf("%w: queue.ensure needs queue.handlers (the declared handlers a worker may run)", ErrRegistryConfig)
	}
	if _, err := os.Stat(handlers); err != nil {
		return fmt.Errorf("%w: queue.handlers %s: %v", ErrRegistryConfig, handlers, err)
	}
	pidFile := queuePIDFile(config)
	if pid, running := workerRunning(pidFile, storeRoot); running {
		logger.Printf("eland: nyala worker already draining %s (pid %d)", storeRoot, pid)
		return nil
	}
	binary := strings.TrimSpace(queue.Binary)
	if binary == "" {
		binary = "nyala"
	}
	args := []string{"work", "--store-root", storeRoot, "--handlers", handlers}
	if queue.Concurrency > 0 {
		args = append(args, "--concurrency", strconv.Itoa(queue.Concurrency))
	}
	logPath := queueLogPath(config)
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return fmt.Errorf("%w: %v", ErrRegistryConfig, err)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("%w: open queue log %s: %v", ErrRegistryConfig, logPath, err)
	}
	command := exec.Command(binary, args...)
	command.Stdout = logFile
	command.Stderr = logFile
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		_ = logFile.Close()
		return fmt.Errorf("%w: start nyala: %v", ErrRegistryConfig, err)
	}
	_ = logFile.Close()
	pid := command.Process.Pid
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	grace := time.Duration(queue.WaitMillis) * time.Millisecond
	if grace <= 0 {
		grace = 2 * time.Second
	}
	select {
	case err := <-done:
		return fmt.Errorf("%w: nyala exited during startup (%v); see %s", ErrRegistryConfig, err, logPath)
	case <-time.After(grace):
	}
	if err := command.Process.Signal(syscall.Signal(0)); err != nil {
		return fmt.Errorf("%w: nyala is not alive after startup (%v); see %s", ErrRegistryConfig, err, logPath)
	}
	if err := os.MkdirAll(filepath.Dir(pidFile), 0o700); err != nil {
		return fmt.Errorf("%w: %v", ErrRegistryConfig, err)
	}
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(pid)+"\n"), 0o600); err != nil {
		return fmt.Errorf("%w: write %s: %v", ErrRegistryConfig, pidFile, err)
	}
	logger.Printf("eland: started nyala worker for %s (pid %d, log %s)", storeRoot, pid, logPath)
	return nil
}

// queueStoreRoot resolves the queue store, defaulting to a directory inside the
// registry mount so the queue and the registry share one filesystem lifetime.
func queueStoreRoot(config RegistryConfig) (string, error) {
	root := strings.TrimSpace(config.Queue.StoreRoot)
	if root == "" {
		if strings.TrimSpace(config.RegistryDirectory) == "" {
			return "", fmt.Errorf("%w: queue.ensure needs queue.storeRoot or a registryDirectory", ErrRegistryConfig)
		}
		return filepath.Join(config.RegistryDirectory, "_queue"), nil
	}
	return root, nil
}

// queueStateDirectory is where the worker's pid file and log live. It is
// deliberately outside the store: a document store accepts the documents Nyala
// writes through its compare-and-swap and nothing else, so a plain file dropped
// into it is refused by the filesystem rather than by us.
func queueStateDirectory(config RegistryConfig) string {
	if strings.TrimSpace(config.StorageRoot) != "" {
		return filepath.Join(config.StorageRoot, "queue")
	}
	return filepath.Join(os.TempDir(), "eland-queue")
}

func queuePIDFile(config RegistryConfig) string {
	if strings.TrimSpace(config.Queue.PIDFile) != "" {
		return config.Queue.PIDFile
	}
	return filepath.Join(queueStateDirectory(config), "nyala.pid")
}

func queueLogPath(config RegistryConfig) string {
	if strings.TrimSpace(config.Queue.LogPath) != "" {
		return config.Queue.LogPath
	}
	return filepath.Join(queueStateDirectory(config), "nyala.log")
}

// workerRunning reports the pid of a live worker whose command line names the
// store root, and clears a pid file that no longer describes one.
func workerRunning(pidFile, storeRoot string) (int, bool) {
	if pidFile == "" {
		return 0, false
	}
	body, err := os.ReadFile(pidFile)
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(body)))
	if err != nil || pid <= 0 {
		_ = os.Remove(pidFile)
		return 0, false
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		_ = os.Remove(pidFile)
		return 0, false
	}
	if err := process.Signal(syscall.Signal(0)); err != nil {
		_ = os.Remove(pidFile)
		return 0, false
	}
	commandLine, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
	if err != nil {
		_ = os.Remove(pidFile)
		return 0, false
	}
	arguments := strings.Split(strings.TrimRight(string(commandLine), "\x00"), "\x00")
	for _, argument := range arguments {
		if argument == storeRoot {
			return pid, true
		}
	}
	// The pid is alive but it is not this worker: never adopt a recycled pid.
	_ = os.Remove(pidFile)
	return 0, false
}
