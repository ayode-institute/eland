// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testSliceRelative = "user.slice/user-2001.slice/user@2001.service/eland.slice"

func writeTestCgroup(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func testCgroupUsageFiles(memoryCurrent, swapCurrent string, tasksCurrent int, cpuUsec string) map[string]string {
	return map[string]string{
		"memory.current":      memoryCurrent,
		"memory.swap.current": swapCurrent,
		"pids.current":        strconvItoa(tasksCurrent),
		"cpu.stat":            "usage_usec " + cpuUsec + "\nuser_usec 0\nsystem_usec 0\n",
	}
}

func strconvItoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := []byte{}
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}

func testCgroupLimitFiles(memoryHigh, memoryMax, swapMax, cpuMax, pidsMax string) map[string]string {
	return map[string]string{
		"memory.high":     memoryHigh,
		"memory.max":      memoryMax,
		"memory.swap.max": swapMax,
		"cpu.max":         cpuMax,
		"pids.max":        pidsMax,
	}
}

func mergeTestFiles(groups ...map[string]string) map[string]string {
	merged := map[string]string{}
	for _, group := range groups {
		for name, value := range group {
			merged[name] = value
		}
	}
	return merged
}

func TestCgroupUsageSamplerReadsSliceAndProfilesWithCPURate(t *testing.T) {
	limits := mustParseServerLimits(t, exampleServerLimits)
	root := t.TempDir()
	sliceDir := filepath.Join(root, filepath.FromSlash(testSliceRelative))
	hostFiles := mergeTestFiles(
		testCgroupUsageFiles("1000", "200", 5, "1000000"),
		map[string]string{"memory.peak": "1500", "memory.swap.peak": "300", "pids.peak": "7"},
	)
	writeTestCgroup(t, sliceDir, hostFiles)

	defaultDir := filepath.Join(sliceDir, "eland-hartebeest-run-default.scope")
	writeTestCgroup(t, defaultDir, mergeTestFiles(
		testCgroupLimitFiles("5368709120", "7516192768", "1073741824", "400000 100000", "512"),
		testCgroupUsageFiles("300", "50", 7, "5000000"),
	))
	builderDir := filepath.Join(sliceDir, "eland-hartebeest-plan-builder.scope")
	writeTestCgroup(t, builderDir, mergeTestFiles(
		testCgroupLimitFiles("8589934592", "12884901888", "2147483648", "400000 100000", "512"),
		testCgroupUsageFiles("400", "60", 8, "2000000"),
	))
	unrelatedDir := filepath.Join(sliceDir, "unrelated.scope")
	writeTestCgroup(t, unrelatedDir, mergeTestFiles(
		testCgroupLimitFiles("max", "999999", "max", "max 100000", "max"),
		testCgroupUsageFiles("999", "99", 9, "9000000"),
	))

	now := time.Date(2026, 12, 31, 20, 0, 0, 0, time.UTC)
	sampler := newCgroupUsageSampler(root)
	sampler.selfCgroup = func() (string, error) {
		return "/" + testSliceRelative + "/run-test.scope", nil
	}
	sampler.now = func() time.Time { return now }

	first := sampler.sample(limits)
	if !first.Available || first.Reason != "" || first.ReadAt == "" {
		t.Fatalf("first sample unavailable: %+v", first)
	}
	if first.Host.MemoryCurrentBytes != 1000 || first.Host.MemorySwapCurrentBytes != 200 ||
		first.Host.TasksCurrent != 5 || first.Host.CPUUsageUsec != 1000000 ||
		first.Host.MemoryPeakBytes != 1500 || first.Host.MemorySwapPeakBytes != 300 ||
		first.Host.TasksPeak != 7 || first.Host.CgroupCount != 1 ||
		first.Host.CPUUsagePercent != nil || first.Host.CPUUsagePercentPeak != nil {
		t.Fatalf("host usage = %+v", first.Host)
	}
	if len(first.WorkloadCGroups) != 2 ||
		first.WorkloadCGroups[0].Name != "builder" ||
		first.WorkloadCGroups[0].MemoryCurrentBytes != 400 ||
		first.WorkloadCGroups[0].MemorySwapCurrentBytes != 60 ||
		first.WorkloadCGroups[0].TasksCurrent != 8 ||
		first.WorkloadCGroups[0].CPUUsageUsec != 2000000 ||
		first.WorkloadCGroups[0].MemoryPeakBytes != 400 ||
		first.WorkloadCGroups[0].MemorySwapPeakBytes != 60 ||
		first.WorkloadCGroups[0].TasksPeak != 8 ||
		first.WorkloadCGroups[0].CgroupCount != 1 ||
		first.WorkloadCGroups[1].Name != "default" ||
		first.WorkloadCGroups[1].MemoryCurrentBytes != 300 ||
		first.WorkloadCGroups[1].MemorySwapCurrentBytes != 50 ||
		first.WorkloadCGroups[1].TasksCurrent != 7 ||
		first.WorkloadCGroups[1].CPUUsageUsec != 5000000 ||
		first.WorkloadCGroups[1].MemoryPeakBytes != 300 ||
		first.WorkloadCGroups[1].MemorySwapPeakBytes != 50 ||
		first.WorkloadCGroups[1].TasksPeak != 7 ||
		first.WorkloadCGroups[1].CgroupCount != 1 {
		t.Fatalf("workload usage = %+v", first.WorkloadCGroups)
	}

	now = now.Add(10 * time.Second)
	writeTestCgroup(t, sliceDir, testCgroupUsageFiles("1100", "210", 6, "3000000"))
	writeTestCgroup(t, defaultDir, testCgroupUsageFiles("350", "55", 10, "10000000"))
	writeTestCgroup(t, builderDir, testCgroupUsageFiles("450", "65", 9, "2000000"))

	second := sampler.sample(limits)
	if second.Host.CPUUsagePercent == nil || math.Abs(*second.Host.CPUUsagePercent-20) > 0.001 {
		t.Fatalf("host CPU percent = %v, want 20", second.Host.CPUUsagePercent)
	}
	if second.Host.MemoryCurrentBytes != 1100 || second.Host.TasksCurrent != 6 ||
		second.Host.MemoryPeakBytes != 1500 || second.Host.MemorySwapPeakBytes != 300 ||
		second.Host.TasksPeak != 7 || second.Host.CPUUsagePercentPeak == nil ||
		math.Abs(*second.Host.CPUUsagePercentPeak-20) > 0.001 {
		t.Fatalf("host second sample = %+v", second.Host)
	}
	if second.WorkloadCGroups[0].CPUUsagePercent == nil || math.Abs(*second.WorkloadCGroups[0].CPUUsagePercent) > 0.001 ||
		second.WorkloadCGroups[0].CPUUsagePercentPeak == nil ||
		math.Abs(*second.WorkloadCGroups[0].CPUUsagePercentPeak) > 0.001 ||
		second.WorkloadCGroups[0].MemoryPeakBytes != 450 || second.WorkloadCGroups[0].TasksPeak != 9 {
		t.Fatalf("builder second sample = %+v", second.WorkloadCGroups[0])
	}
	if second.WorkloadCGroups[1].CPUUsagePercent == nil || math.Abs(*second.WorkloadCGroups[1].CPUUsagePercent-50) > 0.001 ||
		second.WorkloadCGroups[1].CPUUsagePercentPeak == nil ||
		math.Abs(*second.WorkloadCGroups[1].CPUUsagePercentPeak-50) > 0.001 {
		t.Fatalf("default CPU percent = %v / peak %v, want 50", second.WorkloadCGroups[1].CPUUsagePercent, second.WorkloadCGroups[1].CPUUsagePercentPeak)
	}
	if second.WorkloadCGroups[1].MemoryCurrentBytes != 350 || second.WorkloadCGroups[1].CgroupCount != 1 ||
		second.WorkloadCGroups[1].MemoryPeakBytes != 350 || second.WorkloadCGroups[1].MemorySwapPeakBytes != 55 ||
		second.WorkloadCGroups[1].TasksPeak != 10 {
		t.Fatalf("default second sample = %+v", second.WorkloadCGroups[1])
	}
}

func TestCgroupUsageSamplerUnavailableOutsideHostSlice(t *testing.T) {
	limits := mustParseServerLimits(t, exampleServerLimits)
	sampler := newCgroupUsageSampler(t.TempDir())
	sampler.selfCgroup = func() (string, error) {
		return "/user.slice/user-2001.slice/user@2001.service/app.slice/run.scope", nil
	}
	sampler.now = func() time.Time { return time.Date(2026, 12, 31, 20, 0, 0, 0, time.UTC) }
	usage := sampler.sample(limits)
	if usage.Available || !strings.Contains(usage.Reason, HostSliceName) {
		t.Fatalf("usage = %+v, want unavailable naming %s", usage, HostSliceName)
	}
	if len(usage.WorkloadCGroups) != 0 {
		t.Fatalf("workload usage = %+v, want empty", usage.WorkloadCGroups)
	}
}
