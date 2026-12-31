// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const defaultCgroupRoot = "/sys/fs/cgroup"

type cgroupCPUSample struct {
	at        time.Time
	usageUsec uint64
}

type cgroupHighWater struct {
	memoryPeak uint64
	swapPeak   uint64
	tasksPeak  int
	cpuPeak    float64
	cpuPeakSet bool
}

// cgroupUsageSampler reads live usage from the cgroup v2 hierarchy under the
// configured host slice. CPU rates are derived from changes between successive
// samples; the first sample has no rate yet. High-water marks combine kernel
// peak files where they represent the sampled group and remembered samples.
type cgroupUsageSampler struct {
	root       string
	selfCgroup func() (string, error)
	now        func() time.Time
	mu         sync.Mutex
	lastCPU    map[string]cgroupCPUSample
	highWater  map[string]cgroupHighWater
}

func newCgroupUsageSampler(root string) *cgroupUsageSampler {
	if strings.TrimSpace(root) == "" {
		root = defaultCgroupRoot
	}
	sampler := &cgroupUsageSampler{
		root:       root,
		selfCgroup: readSelfCgroupPath,
		now:        time.Now,
		lastCPU:    map[string]cgroupCPUSample{},
		highWater:  map[string]cgroupHighWater{},
	}
	return sampler
}

func readSelfCgroupPath() (string, error) {
	raw, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return "", fmt.Errorf("read /proc/self/cgroup: %w", err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), ":", 3)
		if len(parts) == 3 && parts[0] == "0" && parts[1] == "" {
			path := strings.TrimSpace(parts[2])
			if path == "" || path == "/" {
				return "", fmt.Errorf("/proc/self/cgroup has no unified cgroup path")
			}
			return path, nil
		}
	}
	return "", fmt.Errorf("/proc/self/cgroup has no cgroup v2 unified hierarchy")
}

func hostSlicePath(selfPath string) (string, error) {
	parts := strings.Split(strings.Trim(strings.TrimSpace(selfPath), "/"), "/")
	for index, part := range parts {
		if part == HostSliceName {
			return strings.Join(parts[:index+1], "/"), nil
		}
	}
	return "", fmt.Errorf("eland is not running inside %s (self cgroup %s)", HostSliceName, selfPath)
}

type cgroupLimitSignature struct {
	memoryHighBytes     uint64
	memoryHighUnlimited bool
	memoryMaxBytes      uint64
	memoryMaxUnlimited  bool
	swapMaxBytes        uint64
	swapMaxUnlimited    bool
	cpuQuotaPercent     int
	cpuUnlimited        bool
	tasksMax            int
	tasksUnlimited      bool
}

func readCgroupValue(dir, name string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

func parseCgroupLimitValue(raw string, unlimited bool) (uint64, bool, error) {
	text := strings.TrimSpace(raw)
	if text == "max" {
		return 0, unlimited, nil
	}
	value, err := strconv.ParseUint(text, 10, 64)
	if err != nil {
		return 0, false, err
	}
	return value, false, nil
}

func readCgroupLimitSignature(dir string) (cgroupLimitSignature, error) {
	var signature cgroupLimitSignature
	var raw string
	var err error
	if raw, err = readCgroupValue(dir, "memory.high"); err != nil {
		return signature, err
	}
	if signature.memoryHighBytes, signature.memoryHighUnlimited, err = parseCgroupLimitValue(raw, true); err != nil {
		return signature, err
	}
	if raw, err = readCgroupValue(dir, "memory.max"); err != nil {
		return signature, err
	}
	if signature.memoryMaxBytes, signature.memoryMaxUnlimited, err = parseCgroupLimitValue(raw, true); err != nil {
		return signature, err
	}
	if raw, err = readCgroupValue(dir, "memory.swap.max"); err != nil {
		return signature, err
	}
	if signature.swapMaxBytes, signature.swapMaxUnlimited, err = parseCgroupLimitValue(raw, true); err != nil {
		return signature, err
	}
	if raw, err = readCgroupValue(dir, "cpu.max"); err != nil {
		return signature, err
	}
	cpuFields := strings.Fields(raw)
	if len(cpuFields) == 0 {
		return signature, fmt.Errorf("empty cpu.max")
	}
	if cpuFields[0] == "max" {
		signature.cpuUnlimited = true
	} else {
		if len(cpuFields) < 2 {
			return signature, fmt.Errorf("cpu.max lacks period: %q", raw)
		}
		quota, err := strconv.ParseInt(cpuFields[0], 10, 64)
		if err != nil || quota < 0 {
			return signature, fmt.Errorf("invalid cpu.max quota %q", cpuFields[0])
		}
		period, err := strconv.ParseInt(cpuFields[1], 10, 64)
		if err != nil || period <= 0 {
			return signature, fmt.Errorf("invalid cpu.max period %q", cpuFields[1])
		}
		signature.cpuQuotaPercent = int(quota * 100 / period)
	}
	if raw, err = readCgroupValue(dir, "pids.max"); err != nil {
		return signature, err
	}
	text := strings.TrimSpace(raw)
	if text == "max" {
		signature.tasksUnlimited = true
	} else {
		value, err := strconv.Atoi(text)
		if err != nil || value < 0 {
			return signature, fmt.Errorf("invalid pids.max %q", raw)
		}
		signature.tasksMax = value
	}
	return signature, nil
}

func (signature cgroupLimitSignature) matches(limits CgroupLimits) bool {
	if limits.MemoryHighBytes > 0 &&
		(signature.memoryHighUnlimited || signature.memoryHighBytes != limits.MemoryHighBytes) {
		return false
	}
	if limits.MemoryMaxBytes > 0 &&
		(signature.memoryMaxUnlimited || signature.memoryMaxBytes != limits.MemoryMaxBytes) {
		return false
	}
	if limits.MemorySwapMaxBytes > 0 &&
		(signature.swapMaxUnlimited || signature.swapMaxBytes != limits.MemorySwapMaxBytes) {
		return false
	}
	if limits.CPUQuotaPercent > 0 &&
		(signature.cpuUnlimited || signature.cpuQuotaPercent != limits.CPUQuotaPercent) {
		return false
	}
	if limits.TasksMax > 0 &&
		(signature.tasksUnlimited || signature.tasksMax != limits.TasksMax) {
		return false
	}
	return true
}

func readCgroupCPUUsageUsec(dir string) (uint64, error) {
	raw, err := readCgroupValue(dir, "cpu.stat")
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "usage_usec" {
			value, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				return 0, fmt.Errorf("invalid cpu.stat usage_usec %q", fields[1])
			}
			return value, nil
		}
	}
	return 0, fmt.Errorf("cpu.stat lacks usage_usec")
}

func readCgroupUsageSnapshot(dir string) (serverLimitsCgroupUsageView, error) {
	var usage serverLimitsCgroupUsageView
	var raw string
	var err error
	if raw, err = readCgroupValue(dir, "memory.current"); err != nil {
		return usage, err
	}
	if usage.MemoryCurrentBytes, err = strconv.ParseUint(raw, 10, 64); err != nil {
		return usage, err
	}
	if raw, err = readCgroupValue(dir, "memory.swap.current"); err != nil {
		return usage, err
	}
	if usage.MemorySwapCurrentBytes, err = strconv.ParseUint(raw, 10, 64); err != nil {
		return usage, err
	}
	if raw, err = readCgroupValue(dir, "pids.current"); err != nil {
		return usage, err
	}
	if usage.TasksCurrent, err = strconv.Atoi(raw); err != nil {
		return usage, err
	}
	if usage.CPUUsageUsec, err = readCgroupCPUUsageUsec(dir); err != nil {
		return usage, err
	}
	usage.MemoryPeakBytes = readOptionalCgroupPeakUint(dir, "memory.peak", usage.MemoryCurrentBytes)
	usage.MemorySwapPeakBytes = readOptionalCgroupPeakUint(dir, "memory.swap.peak", usage.MemorySwapCurrentBytes)
	usage.TasksPeak = readOptionalCgroupPeakInt(dir, "pids.peak", usage.TasksCurrent)
	return usage, nil
}

func readOptionalCgroupPeakUint(dir, name string, fallback uint64) uint64 {
	raw, err := readCgroupValue(dir, name)
	if err != nil {
		return fallback
	}
	value, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || value < fallback {
		return fallback
	}
	return value
}

func readOptionalCgroupPeakInt(dir, name string, fallback int) int {
	raw, err := readCgroupValue(dir, name)
	if err != nil {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < fallback {
		return fallback
	}
	return value
}

func usageLimitFieldCount(limits CgroupLimits) int {
	count := 0
	if limits.MemoryHighBytes > 0 {
		count++
	}
	if limits.MemoryMaxBytes > 0 {
		count++
	}
	if limits.MemorySwapMaxBytes > 0 {
		count++
	}
	if limits.CPUQuotaPercent > 0 {
		count++
	}
	if limits.TasksMax > 0 {
		count++
	}
	return count
}

func addCgroupUsage(target *serverLimitsCgroupUsageView, add serverLimitsCgroupUsageView) {
	target.MemoryCurrentBytes += add.MemoryCurrentBytes
	target.MemorySwapCurrentBytes += add.MemorySwapCurrentBytes
	target.CPUUsageUsec += add.CPUUsageUsec
	target.TasksCurrent += add.TasksCurrent
	target.CgroupCount++
}

// sample reads live cgroup usage for the host slice and each configured
// workload profile. Matching active scopes to profiles uses their configured
// limit signature; a scope matching multiple profiles is assigned to the most
// specific profile, with ties broken by name.
func (s *cgroupUsageSampler) sample(limits *ServerLimits) serverLimitsUsageView {
	now := s.now().UTC()
	usage := serverLimitsUsageView{
		ReadAt:          now.Format(time.RFC3339Nano),
		WorkloadCGroups: make([]serverLimitsWorkloadCGroupUsageView, 0),
	}
	if limits == nil || !limits.Enabled() {
		usage.Reason = "server limits are not enabled"
		return usage
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	selfPath, err := s.selfCgroup()
	if err != nil {
		usage.Reason = err.Error()
		return usage
	}
	sliceRel, err := hostSlicePath(selfPath)
	if err != nil {
		usage.Reason = err.Error()
		return usage
	}
	sliceDir := filepath.Join(s.root, filepath.FromSlash(sliceRel))
	hostUsage, err := readCgroupUsageSnapshot(sliceDir)
	if err != nil {
		usage.Reason = fmt.Sprintf("read %s usage: %v", HostSliceName, err)
		return usage
	}
	hostUsage.CgroupCount = 1
	s.applySample("host", &hostUsage, hostUsage, true, now)
	usage.Host = hostUsage

	profileNames := make([]string, 0, len(limits.WorkloadCGroups))
	for name := range limits.WorkloadCGroups {
		profileNames = append(profileNames, name)
	}
	sort.Strings(profileNames)
	accumulated := make(map[string]serverLimitsCgroupUsageView, len(profileNames))
	singleScope := make(map[string]serverLimitsCgroupUsageView, len(profileNames))
	for _, name := range profileNames {
		accumulated[name] = serverLimitsCgroupUsageView{}
	}
	entries, err := os.ReadDir(sliceDir)
	if err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			dir := filepath.Join(sliceDir, entry.Name())
			signature, err := readCgroupLimitSignature(dir)
			if err != nil {
				continue
			}
			matched := ""
			bestScore := -1
			for _, name := range profileNames {
				profile := limits.WorkloadCGroups[name]
				if !profile.HasLimits() || !signature.matches(profile) {
					continue
				}
				score := usageLimitFieldCount(profile)
				if score > bestScore || (score == bestScore && name < matched) {
					matched, bestScore = name, score
				}
			}
			if matched == "" {
				continue
			}
			snapshot, err := readCgroupUsageSnapshot(dir)
			if err != nil {
				continue
			}
			total := accumulated[matched]
			if total.CgroupCount == 0 {
				singleScope[matched] = snapshot
			}
			addCgroupUsage(&total, snapshot)
			accumulated[matched] = total
		}
	}
	for _, name := range profileNames {
		total := accumulated[name]
		kernelPeaks := serverLimitsCgroupUsageView{}
		useKernelPeaks := false
		if total.CgroupCount == 1 {
			kernelPeaks = singleScope[name]
			useKernelPeaks = true
		}
		s.applySample("profile:"+name, &total, kernelPeaks, useKernelPeaks, now)
		usage.WorkloadCGroups = append(usage.WorkloadCGroups, serverLimitsWorkloadCGroupUsageView{
			Name: name, serverLimitsCgroupUsageView: total,
		})
	}
	usage.Available = true
	return usage
}

func (s *cgroupUsageSampler) applySample(key string, usage *serverLimitsCgroupUsageView, kernelPeaks serverLimitsCgroupUsageView, useKernelPeaks bool, now time.Time) {
	state := s.highWater[key]
	previous, ok := s.lastCPU[key]
	if ok {
		elapsed := now.Sub(previous.at).Seconds()
		if elapsed > 0 && usage.CPUUsageUsec >= previous.usageUsec {
			percent := float64(usage.CPUUsageUsec-previous.usageUsec) / (elapsed * 1e6) * 100
			usage.CPUUsagePercent = &percent
			if !state.cpuPeakSet || percent > state.cpuPeak {
				state.cpuPeak, state.cpuPeakSet = percent, true
			}
		}
	}
	s.lastCPU[key] = cgroupCPUSample{at: now, usageUsec: usage.CPUUsageUsec}

	if usage.MemoryCurrentBytes > state.memoryPeak {
		state.memoryPeak = usage.MemoryCurrentBytes
	}
	if usage.MemorySwapCurrentBytes > state.swapPeak {
		state.swapPeak = usage.MemorySwapCurrentBytes
	}
	if usage.TasksCurrent > state.tasksPeak {
		state.tasksPeak = usage.TasksCurrent
	}
	if useKernelPeaks {
		if kernelPeaks.MemoryPeakBytes > state.memoryPeak {
			state.memoryPeak = kernelPeaks.MemoryPeakBytes
		}
		if kernelPeaks.MemorySwapPeakBytes > state.swapPeak {
			state.swapPeak = kernelPeaks.MemorySwapPeakBytes
		}
		if kernelPeaks.TasksPeak > state.tasksPeak {
			state.tasksPeak = kernelPeaks.TasksPeak
		}
	}
	usage.MemoryPeakBytes = state.memoryPeak
	usage.MemorySwapPeakBytes = state.swapPeak
	usage.TasksPeak = state.tasksPeak
	if state.cpuPeakSet {
		value := state.cpuPeak
		usage.CPUUsagePercentPeak = &value
	}
	s.highWater[key] = state
}
