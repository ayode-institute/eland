// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const (
	// HostSliceName is the shared user systemd slice that carries the aggregate
	// host memory budget for the Eland daemon and every per-route scope.
	HostSliceName = "eland.slice"
	// HostScopeActiveEnv marks the re-executed Eland process so startup does not
	// recursively re-enter the host scope.
	HostScopeActiveEnv = "ELAND_HOST_SCOPE_ACTIVE"
)

// HostMemoryLimitsConfigured reports whether host.cgroup declares any memory
// limit that Eland should apply to itself and the shared host slice.
func HostMemoryLimitsConfigured(limits *ServerLimits) bool {
	if limits == nil {
		return false
	}
	return len(hostMemoryProperties(limits.Host.Cgroup)) > 0
}

func hostMemoryProperties(cgroup CgroupLimits) []string {
	properties := make([]string, 0, 3)
	if value := strings.TrimSpace(cgroup.MemoryHigh); value != "" {
		properties = append(properties, "MemoryHigh="+value)
	}
	if value := strings.TrimSpace(cgroup.MemoryMax); value != "" {
		properties = append(properties, "MemoryMax="+value)
	}
	if value := strings.TrimSpace(cgroup.MemorySwapMax); value != "" {
		properties = append(properties, "MemorySwapMax="+value)
	}
	return properties
}

// HostMemoryProperties returns the host memory cgroup properties configured for
// the shared Eland slice, in deterministic order.
func HostMemoryProperties(limits *ServerLimits) []string {
	if limits == nil {
		return nil
	}
	return hostMemoryProperties(limits.Host.Cgroup)
}

// SelfScopeArgs builds the systemd-run arguments that place Eland itself in the
// bounded host slice while preserving its PID and working directory. The
// returned slice excludes argv[0] (the systemd-run executable).
func SelfScopeArgs(executable string, args []string, limits *ServerLimits) []string {
	argv := []string{"--user", "--scope", "--quiet", "--slice=" + HostSliceName}
	for _, property := range HostMemoryProperties(limits) {
		argv = append(argv, "--property="+property)
	}
	argv = append(argv, "--", executable)
	argv = append(argv, args...)
	return argv
}

// ResolveSystemdRun resolves the systemd-run executable used for the automatic
// host scope.
func ResolveSystemdRun() (string, error) {
	return exec.LookPath("systemd-run")
}

// HostCommandRunner runs one host-tool command and returns combined output.
type HostCommandRunner func(ctx context.Context, argv []string, env []string) (string, error)

func defaultHostCommandRunner(ctx context.Context, argv []string, env []string) (string, error) {
	if len(argv) == 0 {
		return "", fmt.Errorf("empty host command")
	}
	command := exec.CommandContext(ctx, argv[0], argv[1:]...)
	command.Env = env
	output, err := command.CombinedOutput()
	return string(output), err
}

// ConfigureHostSlice applies the configured host memory limits to the shared
// Eland user slice. It is called after the self-scope re-exec so the slice
// exists; any failure is returned so startup can fail closed.
func ConfigureHostSlice(ctx context.Context, limits *ServerLimits, runner HostCommandRunner) error {
	properties := HostMemoryProperties(limits)
	if len(properties) == 0 {
		return nil
	}
	if runner == nil {
		runner = defaultHostCommandRunner
	}
	argv := append([]string{"systemctl", "--user", "set-property", HostSliceName}, properties...)
	output, err := runner(ctx, argv, os.Environ())
	if err != nil {
		return fmt.Errorf("configure %s host limits: %w (output: %s)", HostSliceName, err, strings.TrimSpace(output))
	}
	return nil
}
