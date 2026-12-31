// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestSelfScopeArgsCarryHostMemoryLimitsAndPreserveOriginalArgs(t *testing.T) {
	limits := mustParseServerLimits(t, exampleServerLimits)
	original := []string{"--server-limits", "/home/user/.config/server-limits.json", "--launch-queue"}
	got := SelfScopeArgs("/opt/eland/bin/eland", original, limits)
	want := []string{
		"--user", "--scope", "--quiet", "--slice=eland.slice",
		"--property=MemoryHigh=40G",
		"--property=MemoryMax=48G",
		"--property=MemorySwapMax=8G",
		"--", "/opt/eland/bin/eland",
		"--server-limits", "/home/user/.config/server-limits.json", "--launch-queue",
	}
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("SelfScopeArgs = %#v\nwant            %#v", got, want)
	}
}

func TestHostMemoryLimitsConfiguredRequiresMemoryFields(t *testing.T) {
	if HostMemoryLimitsConfigured(nil) {
		t.Fatal("nil limits reported host memory limits")
	}
	stepOnly := mustParseServerLimits(t, `{"version":1,"workloadCGroups":{"default":{"memoryMax":"7G"}},"concurrency":{"maxActiveRoutes":1}}`)
	if HostMemoryLimitsConfigured(stepOnly) {
		t.Fatal("step-only limits reported host memory limits")
	}
	hostOnly := mustParseServerLimits(t, `{"version":1,"host":{"cgroup":{"memoryMax":"48G"}}}`)
	if !HostMemoryLimitsConfigured(hostOnly) {
		t.Fatal("host memory limits were not detected")
	}
	if got := HostMemoryProperties(hostOnly); len(got) != 1 || got[0] != "MemoryMax=48G" {
		t.Fatalf("HostMemoryProperties = %v", got)
	}
}

func TestConfigureHostSliceAppliesExactPropertiesAndFailsClosed(t *testing.T) {
	limits := mustParseServerLimits(t, exampleServerLimits)
	var called [][]string
	runner := func(_ context.Context, argv []string, env []string) (string, error) {
		called = append(called, append([]string(nil), argv...))
		return "", nil
	}
	if err := ConfigureHostSlice(context.Background(), limits, runner); err != nil {
		t.Fatalf("ConfigureHostSlice() error = %v", err)
	}
	if len(called) != 1 {
		t.Fatalf("runner calls = %d, want 1", len(called))
	}
	want := []string{"systemctl", "--user", "set-property", HostSliceName, "MemoryHigh=40G", "MemoryMax=48G", "MemorySwapMax=8G"}
	if strings.Join(called[0], "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("runner argv = %#v\nwant      %#v", called[0], want)
	}
	noHost := mustParseServerLimits(t, `{"version":1,"workloadCGroups":{"default":{"memoryMax":"7G"}}}`)
	called = nil
	if err := ConfigureHostSlice(context.Background(), noHost, runner); err != nil {
		t.Fatalf("step-only ConfigureHostSlice error = %v", err)
	}
	if len(called) != 0 {
		t.Fatalf("step-only config invoked runner: %#v", called)
	}
	failing := func(context.Context, []string, []string) (string, error) {
		return "Failed to set unit properties: permission denied", errors.New("exit status 1")
	}
	err := ConfigureHostSlice(context.Background(), limits, failing)
	if err == nil || !strings.Contains(err.Error(), "configure eland.slice host limits") || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("failure error = %v", err)
	}
}
