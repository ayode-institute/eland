// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// diskDiscoveryTimeout bounds one discovery run, including a hung lsblk.
	diskDiscoveryTimeout = 2 * time.Second
	// diskRediscoveryInterval is how much time may pass before the whole-disk
	// list is rediscovered.
	diskRediscoveryInterval = 5 * time.Minute
	// diskMinimumInterval is a belt-and-braces floor: two readings closer than
	// this cannot produce a meaningful queue-depth ratio.
	diskMinimumInterval = 500 * time.Millisecond
	// diskBusyField is the 1-based position of io_ticks (busy milliseconds) in
	// /sys/block/<disk>/stat; field 11 is the weighted busy time, whose delta
	// divided by the elapsed interval is the average number of I/Os in flight.
	diskBusyField     = 10
	diskWeightedField = 11
)

// diskBaseline is one disk's previous busy and weighted-busy readings and when
// they were taken.
type diskBaseline struct {
	ticks    uint64
	weighted uint64
	at       time.Time
}

// diskSampler measures the busiest whole disk's average I/O queue depth.
//
// The value is the MAXIMUM across whole disks: never a sum, an average or a
// per-disk list, and no device name reaches the screen. Average queue depth is
// weighted busy milliseconds divided by elapsed milliseconds: the mean number
// of I/O requests in flight. Unweighted busy time (io_ticks) is not used for the
// chart because a single continuously outstanding request pins it at 100% on
// fast devices, hiding how much queueing is actually happening.
type diskSampler struct {
	// mu guards the fields discovery writes from its own goroutine.
	mu           sync.Mutex
	baselines    map[string]diskBaseline
	devices      []string
	discovering  bool
	discovered   bool
	discoveredAt time.Time
	lastSample   time.Time
	busy         *float64
}

// sample takes one queue-depth sample for the interval since the previous one. An
// interval shorter than diskMinimumInterval is skipped so a repeated tick cannot
// divide by a meaningless elapsed time; the prior value is retained.
func (s *diskSampler) sample(host *hostSampler, now time.Time) *float64 {
	if !s.lastSample.IsZero() {
		if elapsed := now.Sub(s.lastSample); elapsed > 0 && elapsed < diskMinimumInterval {
			return s.busy
		}
	}
	s.discover(host, now)
	s.busy, s.lastSample = s.measure(host, now)
	return s.busy
}

// discover refreshes the whole-disk list when it has never run or when the last
// run is old enough.
//
// The listing is a separate process with its own timeout, so it runs on its own
// goroutine: the first frame must not wait on it, and a hung lsblk must cost a
// stale gauge rather than a stalled view. Until it answers the gauge reads
// unavailable, which is true — not zero.
//
// A failed or timed-out discovery PRESERVES the previous list: a failure is not
// an empty host.
func (s *diskSampler) discover(host *hostSampler, now time.Time) {
	s.mu.Lock()
	if s.discovering || (s.discovered && now.Sub(s.discoveredAt) < diskRediscoveryInterval) {
		s.mu.Unlock()
		return
	}
	s.discovering = true
	s.mu.Unlock()

	go func() {
		output, err := host.discovery(diskDiscoveryTimeout)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.discovering = false
		if err != nil {
			return
		}
		devices := parseDiskDiscovery(output)
		s.devices = devices
		if s.baselines == nil {
			s.baselines = map[string]diskBaseline{}
		}
		for device := range s.baselines {
			if !lists(devices, device) {
				delete(s.baselines, device)
			}
		}
		s.discovered = true
		s.discoveredAt = now
	}()
}

// lists reports whether a device list includes a device.
func lists(devices []string, device string) bool {
	for _, known := range devices {
		if known == device {
			return true
		}
	}
	return false
}

// snapshot copies the discovered device list so measurement never reads it
// while discovery is replacing it.
func (s *diskSampler) snapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.devices...)
}

// measure reads every discovered disk's busy and weighted-busy counters and
// computes average queue depth (deltaWeightedMs/elapsedMs) for each, returning
// the maximum. A disk with no baseline yet is baselined and contributes nothing;
// a counter that decreased, a nonpositive interval or an unreadable stat
// discards that disk's sample. With no valid interval at all the value is
// unavailable, never zero.
func (s *diskSampler) measure(host *hostSampler, sampledAt time.Time) (*float64, time.Time) {
	if s.baselines == nil {
		s.baselines = map[string]diskBaseline{}
	}
	sysRoot := host.sysRootPath()
	type reading struct {
		device   string
		ticks    uint64
		weighted uint64
	}
	devices := s.snapshot()
	readings := make([]reading, 0, len(devices))
	for _, device := range devices {
		ticks, weighted, ok := readDiskStat(sysRoot, device)
		if !ok {
			continue
		}
		readings = append(readings, reading{device: device, ticks: ticks, weighted: weighted})
	}
	var busiest *float64
	for _, current := range readings {
		baseline, known := s.baselines[current.device]
		s.baselines[current.device] = diskBaseline{ticks: current.ticks, weighted: current.weighted, at: sampledAt}
		if !known || current.ticks < baseline.ticks || current.weighted < baseline.weighted {
			continue
		}
		value, ok := diskQueueDepth(current.weighted-baseline.weighted, sampledAt.Sub(baseline.at))
		if !ok {
			continue
		}
		if busiest == nil || value > *busiest {
			sample := value
			busiest = &sample
		}
	}
	return busiest, sampledAt
}

// diskBusyPercent is 100*deltaBusyMs/elapsedMs clamped to 0..100. It is kept as
// the definition of the unweighted busy-time ratio; the display uses
// diskQueueDepth instead because busy time saturates under a continuously
// outstanding request.
func diskBusyPercent(deltaTicks uint64, elapsed time.Duration) (float64, bool) {
	if elapsed <= 0 {
		return 0, false
	}
	value := 100 * float64(deltaTicks) / (float64(elapsed) / float64(time.Millisecond))
	if value < 0 {
		value = 0
	}
	if value > 100 {
		value = 100
	}
	return value, true
}

// diskQueueDepth is weighted busy milliseconds divided by elapsed milliseconds:
// the average number of I/O requests in flight over the interval. It has no
// natural ceiling, so zero I/O is zero and queueing scales without clipping.
func diskQueueDepth(deltaWeighted uint64, elapsed time.Duration) (float64, bool) {
	if elapsed <= 0 {
		return 0, false
	}
	return float64(deltaWeighted) / (float64(elapsed) / float64(time.Millisecond)), true
}

// discovery resolves the sampler's discovery command, defaulting to lsblk.
func (s *hostSampler) discovery(timeout time.Duration) (string, error) {
	if s.discoverDisks != nil {
		return s.discoverDisks()
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	// Parsing and filtering happen in Go so lsblk's exit status cannot be hidden
	// by a shell pipeline.
	output, err := exec.CommandContext(ctx, "lsblk", "-dn", "-o", "KNAME,TYPE").Output()
	if err != nil {
		return "", err
	}
	return string(output), nil
}

// parseDiskDiscovery keeps whole disks only: partitions, loop, ram and zram
// devices are excluded so the gauge measures devices, not their slices.
func parseDiskDiscovery(output string) []string {
	var devices []string
	seen := map[string]bool{}
	for _, row := range strings.Split(output, "\n") {
		fields := strings.Fields(row)
		if len(fields) < 2 || fields[1] != "disk" {
			continue
		}
		name := fields[0]
		if !diskNameValid(name) || seen[name] {
			continue
		}
		seen[name] = true
		devices = append(devices, name)
	}
	return devices
}

func diskNameValid(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		allowed := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.'
		if !allowed {
			return false
		}
	}
	return true
}

// readDiskTicks returns the disk's busy milliseconds from field 10 of
// /sys/block/<disk>/stat.
func readDiskTicks(sysRoot, device string) (uint64, bool) {
	ticks, _, ok := readDiskStat(sysRoot, device)
	return ticks, ok
}

// readDiskStat returns the disk's busy milliseconds (field 10) and weighted
// busy milliseconds (field 11) from /sys/block/<disk>/stat.
func readDiskStat(sysRoot, device string) (uint64, uint64, bool) {
	data, err := os.ReadFile(filepath.Join(sysRoot, "block", device, "stat"))
	if err != nil {
		return 0, 0, false
	}
	fields := strings.Fields(string(data))
	if len(fields) < diskWeightedField {
		return 0, 0, false
	}
	ticks, err := strconv.ParseUint(fields[diskBusyField-1], 10, 64)
	if err != nil {
		return 0, 0, false
	}
	weighted, err := strconv.ParseUint(fields[diskWeightedField-1], 10, 64)
	if err != nil {
		return 0, 0, false
	}
	return ticks, weighted, true
}

// unsupported is a compile-time guard for platforms without statfs.
var _ = fmt.Sprint
