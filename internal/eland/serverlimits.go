// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// ErrServerLimitsConfig classifies a server-limits configuration that Eland
// refuses. An absent file is not an error: limits are disabled.
var ErrServerLimitsConfig = errors.New("server-limits configuration refused")

const serverLimitsVersion = 1

// CgroupLimits is one systemd scope's resource limits. Sizes are configured as
// human-readable byte sizes ("5G", "512M") and parsed into bytes for
// validation; the original spelling is passed to systemd.
type CgroupLimits struct {
	MemoryHigh      string `json:"memoryHigh,omitempty"`
	MemoryMax       string `json:"memoryMax,omitempty"`
	MemorySwapMax   string `json:"memorySwapMax,omitempty"`
	CPUQuotaPercent int    `json:"cpuQuotaPercent,omitempty"`
	TasksMax        int    `json:"tasksMax,omitempty"`

	MemoryHighBytes    uint64 `json:"-"`
	MemoryMaxBytes     uint64 `json:"-"`
	MemorySwapMaxBytes uint64 `json:"-"`
}

// HasLimits reports whether at least one cgroup property is configured.
func (c CgroupLimits) HasLimits() bool {
	return strings.TrimSpace(c.MemoryHigh) != "" ||
		strings.TrimSpace(c.MemoryMax) != "" ||
		strings.TrimSpace(c.MemorySwapMax) != "" ||
		c.CPUQuotaPercent > 0 || c.TasksMax > 0
}

// HostLimits is the host-level budget: a declared cgroup budget (validated and
// retained for operators) and the MemAvailable threshold below which Eland
// defers new launches.
type HostLimits struct {
	Cgroup             CgroupLimits `json:"cgroup,omitempty"`
	MinAvailableMemory string       `json:"minAvailableMemory,omitempty"`
	MinAvailableBytes  uint64       `json:"-"`
}

// DefaultWorkloadCGroup is the cgroup profile selected when a launch has no
// machine-declared workloadCGroup (for example a planning launch) or an old
// snapshot predates the declaration.
const DefaultWorkloadCGroup = "default"

var workloadControlName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

// WorkloadCGroups maps declared cgroup profile keys to their limits. The keys
// are opaque names shared with machine states' workloadCGroup declarations.
type WorkloadCGroups map[string]CgroupLimits

// ConcurrencyLimitGroup is one named concurrency cap. Active launches whose
// state declares this concurrencyLimitGroup count against MaxActive.
type ConcurrencyLimitGroup struct {
	MaxActive int `json:"maxActive,omitempty"`
}

// ConcurrencyLimits caps the number of running launch tickets globally and per
// named limit group. A zero value means the cap is not configured.
type ConcurrencyLimits struct {
	MaxActiveRoutes int                              `json:"maxActiveRoutes,omitempty"`
	LimitGroups     map[string]ConcurrencyLimitGroup `json:"limitGroups,omitempty"`
}

// ServerLimits is the optional host configuration at
// ~/.config/server-limits.json. Its zero value (and an absent file) means every
// limit is disabled.
type ServerLimits struct {
	Version         int               `json:"version"`
	Host            HostLimits        `json:"host,omitempty"`
	WorkloadCGroups WorkloadCGroups   `json:"workloadCGroups,omitempty"`
	Concurrency     ConcurrencyLimits `json:"concurrency,omitempty"`

	present bool
}

// Enabled reports whether any server limit is configured.
func (l *ServerLimits) Enabled() bool {
	if l == nil {
		return false
	}
	if l.Host.Cgroup.HasLimits() || l.Host.MinAvailableBytes > 0 || l.Concurrency.MaxActiveRoutes > 0 {
		return true
	}
	for _, cgroup := range l.WorkloadCGroups {
		if cgroup.HasLimits() {
			return true
		}
	}
	for _, group := range l.Concurrency.LimitGroups {
		if group.MaxActive > 0 {
			return true
		}
	}
	return false
}

// Present reports whether a configuration file was loaded. A present file with
// no limits is still a valid disabled configuration.
func (l *ServerLimits) Present() bool { return l != nil && l.present }

// DefaultServerLimitsPath returns $HOME/.config/server-limits.json.
func DefaultServerLimitsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		return "", fmt.Errorf("resolve home directory: empty home directory")
	}
	return filepath.Join(home, ".config", "server-limits.json"), nil
}

// LoadServerLimits reads and validates the optional server-limits config. A
// missing file returns a disabled ServerLimits and a nil error. A malformed or
// invalid existing file fails closed with an error wrapping ErrServerLimitsConfig.
// An empty path disables limits.
func LoadServerLimits(path string) (*ServerLimits, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return &ServerLimits{}, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &ServerLimits{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: read %s: %v", ErrServerLimitsConfig, path, err)
	}
	return ParseServerLimits(raw, path)
}

type rawCgroupLimits struct {
	MemoryHigh      *string `json:"memoryHigh"`
	MemoryMax       *string `json:"memoryMax"`
	MemorySwapMax   *string `json:"memorySwapMax"`
	CPUQuotaPercent *int    `json:"cpuQuotaPercent"`
	TasksMax        *int    `json:"tasksMax"`
}

type rawHostLimits struct {
	Cgroup             *rawCgroupLimits `json:"cgroup"`
	MinAvailableMemory *string          `json:"minAvailableMemory"`
}

type rawConcurrencyLimitGroup struct {
	MaxActive *int `json:"maxActive"`
}

type rawConcurrencyLimits struct {
	MaxActiveRoutes *int                                 `json:"maxActiveRoutes"`
	LimitGroups     map[string]*rawConcurrencyLimitGroup `json:"limitGroups"`
}

type rawServerLimits struct {
	Version         *int                        `json:"version"`
	Host            *rawHostLimits              `json:"host"`
	WorkloadCGroups map[string]*rawCgroupLimits `json:"workloadCGroups"`
	GoCheck         json.RawMessage             `json:"goCheck,omitempty"`
	Shell           json.RawMessage             `json:"shell,omitempty"`
	Concurrency     *rawConcurrencyLimits       `json:"concurrency"`
}

// ParseServerLimits validates raw server-limits configuration bytes. Unknown
// fields, trailing content, an unsupported version, unknown sizes and
// non-positive numbers are refused with the offending field named.
func ParseServerLimits(raw []byte, path string) (*ServerLimits, error) {
	if len(raw) > 1<<20 {
		return nil, fmt.Errorf("%w: %s is too large", ErrServerLimitsConfig, path)
	}
	var document rawServerLimits
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrServerLimitsConfig, path, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: %s has trailing content", ErrServerLimitsConfig, path)
	}
	if document.Version == nil || *document.Version != serverLimitsVersion {
		return nil, fmt.Errorf("%w: %s: version must be %d", ErrServerLimitsConfig, path, serverLimitsVersion)
	}
	limits := &ServerLimits{Version: serverLimitsVersion, present: true}
	if document.Host != nil {
		if document.Host.Cgroup != nil {
			cgroup, err := parseCgroupLimits("host.cgroup", document.Host.Cgroup)
			if err != nil {
				return nil, fmt.Errorf("%w: %s: %v", ErrServerLimitsConfig, path, err)
			}
			limits.Host.Cgroup = cgroup
		}
		if document.Host.MinAvailableMemory != nil {
			value := strings.TrimSpace(*document.Host.MinAvailableMemory)
			bytes, err := parseMemorySize(value)
			if err != nil {
				return nil, fmt.Errorf("%w: %s: host.minAvailableMemory %q: %v", ErrServerLimitsConfig, path, value, err)
			}
			limits.Host.MinAvailableMemory = value
			limits.Host.MinAvailableBytes = bytes
		}
	}
	if len(document.WorkloadCGroups) > 0 {
		limits.WorkloadCGroups = make(WorkloadCGroups, len(document.WorkloadCGroups))
		for name, profile := range document.WorkloadCGroups {
			if !workloadControlName.MatchString(name) {
				return nil, fmt.Errorf("%w: %s: workloadCGroups.%s must match %s", ErrServerLimitsConfig, path, name, workloadControlName)
			}
			if profile == nil {
				return nil, fmt.Errorf("%w: %s: workloadCGroups.%s must be an object", ErrServerLimitsConfig, path, name)
			}
			cgroup, err := parseCgroupLimits("workloadCGroups."+name, profile)
			if err != nil {
				return nil, fmt.Errorf("%w: %s: %v", ErrServerLimitsConfig, path, err)
			}
			limits.WorkloadCGroups[name] = cgroup
		}
	}
	if document.Concurrency != nil {
		if document.Concurrency.MaxActiveRoutes != nil {
			value := *document.Concurrency.MaxActiveRoutes
			if value <= 0 {
				return nil, fmt.Errorf("%w: %s: concurrency.maxActiveRoutes must be positive, got %d", ErrServerLimitsConfig, path, value)
			}
			limits.Concurrency.MaxActiveRoutes = value
		}
		if len(document.Concurrency.LimitGroups) > 0 {
			limits.Concurrency.LimitGroups = make(map[string]ConcurrencyLimitGroup, len(document.Concurrency.LimitGroups))
			for name, group := range document.Concurrency.LimitGroups {
				if !workloadControlName.MatchString(name) {
					return nil, fmt.Errorf("%w: %s: concurrency.limitGroups.%s must match %s", ErrServerLimitsConfig, path, name, workloadControlName)
				}
				if group == nil || group.MaxActive == nil {
					return nil, fmt.Errorf("%w: %s: concurrency.limitGroups.%s.maxActive is required", ErrServerLimitsConfig, path, name)
				}
				value := *group.MaxActive
				if value <= 0 {
					return nil, fmt.Errorf("%w: %s: concurrency.limitGroups.%s.maxActive must be positive, got %d", ErrServerLimitsConfig, path, name, value)
				}
				limits.Concurrency.LimitGroups[name] = ConcurrencyLimitGroup{MaxActive: value}
			}
		}
	}
	return limits, nil
}

func parseCgroupLimits(field string, raw *rawCgroupLimits) (CgroupLimits, error) {
	cgroup := CgroupLimits{}
	for _, memory := range []struct {
		name  string
		value *string
		raw   *string
		bytes *uint64
	}{
		{"memoryHigh", raw.MemoryHigh, &cgroup.MemoryHigh, &cgroup.MemoryHighBytes},
		{"memoryMax", raw.MemoryMax, &cgroup.MemoryMax, &cgroup.MemoryMaxBytes},
		{"memorySwapMax", raw.MemorySwapMax, &cgroup.MemorySwapMax, &cgroup.MemorySwapMaxBytes},
	} {
		if memory.value == nil {
			continue
		}
		value := strings.TrimSpace(*memory.value)
		bytes, err := parseMemorySize(value)
		if err != nil {
			return CgroupLimits{}, fmt.Errorf("%s.%s %q: %v", field, memory.name, value, err)
		}
		*memory.raw = value
		*memory.bytes = bytes
	}
	if raw.CPUQuotaPercent != nil {
		value := *raw.CPUQuotaPercent
		if value <= 0 {
			return CgroupLimits{}, fmt.Errorf("%s.cpuQuotaPercent must be positive, got %d", field, value)
		}
		cgroup.CPUQuotaPercent = value
	}
	if raw.TasksMax != nil {
		value := *raw.TasksMax
		if value <= 0 {
			return CgroupLimits{}, fmt.Errorf("%s.tasksMax must be positive, got %d", field, value)
		}
		cgroup.TasksMax = value
	}
	if cgroup.MemoryHighBytes > 0 && cgroup.MemoryMaxBytes > 0 && cgroup.MemoryHighBytes > cgroup.MemoryMaxBytes {
		return CgroupLimits{}, fmt.Errorf("%s.memoryHigh %s exceeds memoryMax %s", field, cgroup.MemoryHigh, cgroup.MemoryMax)
	}
	return cgroup, nil
}

func parseMemorySize(value string) (uint64, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, fmt.Errorf("size is empty")
	}
	index := 0
	for index < len(value) {
		character := value[index]
		if (character >= '0' && character <= '9') || character == '.' {
			index++
			continue
		}
		break
	}
	if index == 0 {
		return 0, fmt.Errorf("size must start with a number")
	}
	number := value[:index]
	suffix := strings.ToLower(strings.TrimSpace(value[index:]))
	multiplier, ok := memorySuffixMultiplier(suffix)
	if !ok {
		return 0, fmt.Errorf("unknown size suffix %q", value[index:])
	}
	parsed, err := strconv.ParseFloat(number, 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed <= 0 {
		return 0, fmt.Errorf("size must be a positive number")
	}
	bytes := parsed * float64(multiplier)
	if math.IsInf(bytes, 0) || bytes >= float64(math.MaxUint64) {
		return 0, fmt.Errorf("size overflows a 64-bit byte count")
	}
	result := uint64(bytes)
	if result == 0 {
		return 0, fmt.Errorf("size must be greater than zero")
	}
	return result, nil
}

func memorySuffixMultiplier(suffix string) (uint64, bool) {
	switch suffix {
	case "", "b":
		return 1, true
	case "k", "kb", "ki", "kib":
		return 1024, true
	case "m", "mb", "mi", "mib":
		return 1024 * 1024, true
	case "g", "gb", "gi", "gib":
		return 1024 * 1024 * 1024, true
	case "t", "tb", "ti", "tib":
		return 1024 * 1024 * 1024 * 1024, true
	}
	return 0, false
}

// FormatMemoryBytes renders a byte count for operator-visible reasons.
func FormatMemoryBytes(value uint64) string {
	const (
		kib = 1024
		mib = 1024 * kib
		gib = 1024 * mib
		tib = 1024 * gib
	)
	switch {
	case value >= tib:
		return fmt.Sprintf("%.1fTiB", float64(value)/float64(tib))
	case value >= gib:
		return fmt.Sprintf("%.1fGiB", float64(value)/float64(gib))
	case value >= mib:
		return fmt.Sprintf("%.1fMiB", float64(value)/float64(mib))
	case value >= kib:
		return fmt.Sprintf("%.1fKiB", float64(value)/float64(kib))
	default:
		return fmt.Sprintf("%dB", value)
	}
}

// ReadMemAvailable reads MemAvailable from a Linux meminfo file. The path is
// injectable at the scheduler boundary so tests never depend on host pressure.
func ReadMemAvailable(path string) (uint64, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return ParseMemAvailable(body)
}

// ParseMemAvailable parses MemAvailable from /proc/meminfo-style content. The
// kernel reports the value in kB; absent or malformed lines are refused rather
// than treated as zero or unlimited.
func ParseMemAvailable(body []byte) (uint64, error) {
	for _, rawLine := range strings.Split(string(body), "\n") {
		line := strings.TrimSpace(rawLine)
		if !strings.HasPrefix(line, "MemAvailable:") {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(line, "MemAvailable:"))
		if len(fields) == 0 {
			return 0, fmt.Errorf("MemAvailable has no value")
		}
		value, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("MemAvailable value %q: %v", fields[0], err)
		}
		multiplier := uint64(1)
		if len(fields) > 1 {
			switch strings.ToLower(fields[1]) {
			case "kb":
				multiplier = 1024
			case "mb":
				multiplier = 1024 * 1024
			case "gb":
				multiplier = 1024 * 1024 * 1024
			case "b":
				multiplier = 1
			default:
				return 0, fmt.Errorf("MemAvailable unit %q is not recognized", fields[1])
			}
		}
		if value > math.MaxUint64/multiplier {
			return 0, fmt.Errorf("MemAvailable value overflows bytes")
		}
		return value * multiplier, nil
	}
	return 0, fmt.Errorf("MemAvailable is missing")
}
