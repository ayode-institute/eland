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

// NotifySupervisorOptions names the eland-notify relay the daemon keeps alive.
type NotifySupervisorOptions struct {
	Binary          string
	NotificationDir string
	ConfigPath      string
	StorageRoot     string
	Wait            time.Duration
}

func notifyStateDirectory(storageRoot string) string {
	if strings.TrimSpace(storageRoot) != "" {
		return filepath.Join(storageRoot, "notify")
	}
	return filepath.Join(os.TempDir(), "eland-notify")
}

func notifyPIDFile(options NotifySupervisorOptions) string {
	return filepath.Join(notifyStateDirectory(options.StorageRoot), "eland-notify.pid")
}

func notifyLogPath(options NotifySupervisorOptions) string {
	return filepath.Join(notifyStateDirectory(options.StorageRoot), "eland-notify.log")
}

// EnsureNotify starts eland-notify when it is not running and adopts a live
// relay recorded by its pid file. It is called at daemon startup and reasserted
// on every monitor scan, like the Nyala queue worker.
func EnsureNotify(options NotifySupervisorOptions, logger *log.Logger) error {
	if logger == nil {
		logger = log.Default()
	}
	if strings.TrimSpace(options.Binary) == "" {
		return fmt.Errorf("eland-notify binary is required")
	}
	if strings.TrimSpace(options.NotificationDir) == "" || !filepath.IsAbs(options.NotificationDir) || filepath.Clean(options.NotificationDir) != options.NotificationDir {
		return fmt.Errorf("notification directory %q must be a clean absolute path", options.NotificationDir)
	}
	if strings.TrimSpace(options.ConfigPath) == "" || !filepath.IsAbs(options.ConfigPath) || filepath.Clean(options.ConfigPath) != options.ConfigPath {
		return fmt.Errorf("notification config path %q must be a clean absolute path", options.ConfigPath)
	}
	pidFile := notifyPIDFile(options)
	if pid, running := notifyRunning(pidFile, options.NotificationDir, options.ConfigPath); running {
		logger.Printf("eland: eland-notify already running (pid %d)", pid)
		return nil
	}
	logPath := notifyLogPath(options)
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return fmt.Errorf("create notify state directory: %w", err)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open notify log %s: %w", logPath, err)
	}
	command := exec.Command(options.Binary, "--notification-dir", options.NotificationDir, "--config", options.ConfigPath)
	command.Stdout = logFile
	command.Stderr = logFile
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		_ = logFile.Close()
		return fmt.Errorf("start eland-notify: %w", err)
	}
	_ = logFile.Close()
	pid := command.Process.Pid
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	grace := options.Wait
	if grace <= 0 {
		grace = 2 * time.Second
	}
	select {
	case err := <-done:
		return fmt.Errorf("eland-notify exited during startup (%v); see %s", err, logPath)
	case <-time.After(grace):
	}
	if err := command.Process.Signal(syscall.Signal(0)); err != nil {
		return fmt.Errorf("eland-notify is not alive after startup (%v); see %s", err, logPath)
	}
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(pid)+"\n"), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", pidFile, err)
	}
	logger.Printf("eland: started eland-notify (pid %d, log %s)", pid, logPath)
	return nil
}

// notifyRunning reports the pid of a live eland-notify process that names this
// notification directory and config, and clears a pid file that no longer
// describes one.
func notifyRunning(pidFile, notificationDir, configPath string) (int, bool) {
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
	namesNotify := false
	hasDir := false
	hasConfig := false
	for index, argument := range arguments {
		if strings.Contains(filepath.Base(argument), "eland-notify") {
			namesNotify = true
		}
		if argument == "--notification-dir" && index+1 < len(arguments) && arguments[index+1] == notificationDir {
			hasDir = true
		}
		if argument == "--config" && index+1 < len(arguments) && arguments[index+1] == configPath {
			hasConfig = true
		}
	}
	if !namesNotify || !hasDir || !hasConfig {
		_ = os.Remove(pidFile)
		return 0, false
	}
	return pid, true
}
