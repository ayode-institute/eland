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
	"strings"
	"syscall"
	"time"
)

// EnsureRegistryMount proves the registry root is a Sassaby mount and, when the
// configuration asks for it, starts the mount and waits for the kernel to
// report it. An unmounted registry is refused: Eland would otherwise serve an
// empty directory and see no claims at all, which reads as an idle fleet rather
// than a broken host.
func EnsureRegistryMount(config RegistryConfig, logger *log.Logger) error {
	dir := config.RegistryDirectory
	if dir == "" {
		return fmt.Errorf("%w: no registryDirectory configured", ErrRegistryConfig)
	}
	mounted, err := IsSassabyMount(dir)
	if err != nil {
		return err
	}
	if mounted {
		logger.Printf("eland: registry %s is mounted", dir)
		return nil
	}
	if !config.Mount.Ensure {
		// A plain directory is allowed when the operator manages the mount
		// elsewhere; Eland says so rather than silently reading an empty tree.
		logger.Printf("eland: registry %s is not a Sassaby mount and mount.ensure is false", dir)
		return nil
	}
	sassaby := strings.TrimSpace(config.Mount.Sassaby)
	if sassaby == "" {
		sassaby = "sassaby"
	}
	socket := RegistryControlSocket(config)
	if socket != "" {
		if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
			return fmt.Errorf("%w: create control socket directory: %v", ErrRegistryConfig, err)
		}
	}
	args := []string{"mount", dir, "--source", config.Mount.SourceDirectory}
	if socket != "" {
		args = append(args, "--control-socket", socket)
	}
	if config.Mount.MaxPadding > 0 {
		args = append(args, "--max-padding", fmt.Sprint(config.Mount.MaxPadding))
	}
	if config.Mount.MaxBytes > 0 {
		args = append(args, "--max-bytes", fmt.Sprint(config.Mount.MaxBytes))
	}
	logPath := config.Mount.LogPath
	if logPath == "" {
		logPath = filepath.Join(os.TempDir(), "eland-sassaby-mount.log")
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("%w: open mount log %s: %v", ErrRegistryConfig, logPath, err)
	}
	command := exec.Command(sassaby, args...)
	command.Stdout = logFile
	command.Stderr = logFile
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		_ = logFile.Close()
		return fmt.Errorf("%w: start sassaby mount: %v", ErrRegistryConfig, err)
	}
	_ = logFile.Close()
	logger.Printf("eland: started sassaby mount %s (pid %d, log %s)", dir, command.Process.Pid, logPath)
	if socket == "" {
		logger.Printf("eland: terminal queue transfers disabled: no Sassaby control socket configured")
	} else {
		logger.Printf("eland: Sassaby control socket %s", socket)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	wait := time.Duration(config.Mount.WaitSeconds) * time.Second
	if wait <= 0 {
		wait = 15 * time.Second
	}
	deadline := time.Now().Add(wait)
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			return fmt.Errorf("%w: sassaby mount exited before it was ready: %v (log %s)", ErrRegistryConfig, err, logPath)
		case <-ticker.C:
			if mounted, err := IsSassabyMount(dir); err == nil && mounted {
				logger.Printf("eland: registry %s is mounted", dir)
				return nil
			}
			if time.Now().After(deadline) {
				_ = syscall.Kill(-command.Process.Pid, syscall.SIGTERM)
				return fmt.Errorf("%w: sassaby mount %s did not become ready within %s (log %s)", ErrRegistryConfig, dir, wait, logPath)
			}
		}
	}
}

// IsSassabyMount reports whether dir is the mountpoint of a fuse.sassaby mount.
func IsSassabyMount(dir string) (bool, error) {
	raw, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false, fmt.Errorf("%w: read mountinfo: %v", ErrRegistryConfig, err)
	}
	return parseSassabyMount(string(raw), dir), nil
}

// SassabyMountFor returns the Sassaby mountpoint that contains dir — the
// mountpoint itself or one of its ancestors — or "" when dir is not on a Sassaby
// mount at all.
//
// The queue store lives in a subdirectory of the registry mount, and its
// compare-and-swap is still the filesystem's: requiring the exact mountpoint
// would refuse a layout that is already correct.
func SassabyMountFor(dir string) (string, error) {
	raw, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return "", fmt.Errorf("%w: read mountinfo: %v", ErrRegistryConfig, err)
	}
	best, ok := sassabyAncestorIn(string(raw), dir)
	if !ok {
		return "", nil
	}
	return best, nil
}

// sassabyAncestorIn is the pure predicate SassabyMountFor wraps.
func sassabyAncestorIn(mountinfo, dir string) (string, bool) {
	clean := filepath.Clean(dir)
	best := ""
	for _, line := range strings.Split(mountinfo, "\n") {
		left, right, ok := strings.Cut(line, " - ")
		if !ok {
			continue
		}
		fields := strings.Fields(left)
		rightFields := strings.Fields(right)
		if len(fields) < 5 || len(rightFields) == 0 || rightFields[0] != "fuse.sassaby" {
			continue
		}
		mountpoint := filepath.Clean(unescapeMountPath(fields[4]))
		if clean == mountpoint || strings.HasPrefix(clean, mountpoint+string(filepath.Separator)) {
			if len(mountpoint) > len(best) {
				best = mountpoint
			}
		}
	}
	return best, best != ""
}

// parseSassabyMount finds dir in one mountinfo document. The mountpoint is the
// fifth space-separated field of the pre-separator half; the filesystem type
// is the first field after " - ".
func parseSassabyMount(mountinfo, dir string) bool {
	clean := filepath.Clean(dir)
	for _, line := range strings.Split(mountinfo, "\n") {
		left, right, ok := strings.Cut(line, " - ")
		if !ok {
			continue
		}
		fields := strings.Fields(left)
		if len(fields) < 5 || filepath.Clean(unescapeMountPath(fields[4])) != clean {
			continue
		}
		rightFields := strings.Fields(right)
		if len(rightFields) > 0 && rightFields[0] == "fuse.sassaby" {
			return true
		}
	}
	return false
}

func unescapeMountPath(value string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(value)
}
