// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"os"
	"sort"
)

type serverLimitsCgroupView struct {
	MemoryHigh      string `json:"memoryHigh"`
	MemoryMax       string `json:"memoryMax"`
	MemorySwapMax   string `json:"memorySwapMax"`
	CPUQuotaPercent int    `json:"cpuQuotaPercent"`
	TasksMax        int    `json:"tasksMax"`
}

type serverLimitsHostView struct {
	Cgroup             serverLimitsCgroupView `json:"cgroup"`
	MinAvailableMemory string                 `json:"minAvailableMemory"`
}

type serverLimitsWorkloadCGroupView struct {
	Name string `json:"name"`
	serverLimitsCgroupView
}

type serverLimitsConcurrencyLimitGroupView struct {
	Name      string `json:"name"`
	MaxActive int    `json:"maxActive"`
}

type serverLimitsConcurrencyView struct {
	MaxActiveRoutes int                                     `json:"maxActiveRoutes"`
	LimitGroups     []serverLimitsConcurrencyLimitGroupView `json:"limitGroups"`
}

type serverLimitsCgroupUsageView struct {
	MemoryCurrentBytes     uint64   `json:"memoryCurrentBytes"`
	MemoryPeakBytes        uint64   `json:"memoryPeakBytes"`
	MemorySwapCurrentBytes uint64   `json:"memorySwapCurrentBytes"`
	MemorySwapPeakBytes    uint64   `json:"memorySwapPeakBytes"`
	CPUUsageUsec           uint64   `json:"cpuUsageUsec"`
	CPUUsagePercent        *float64 `json:"cpuUsagePercent,omitempty"`
	CPUUsagePercentPeak    *float64 `json:"cpuUsagePercentPeak,omitempty"`
	TasksCurrent           int      `json:"tasksCurrent"`
	TasksPeak              int      `json:"tasksPeak"`
	CgroupCount            int      `json:"cgroupCount"`
}

type serverLimitsWorkloadCGroupUsageView struct {
	Name string `json:"name"`
	serverLimitsCgroupUsageView
}

type serverLimitsUsageView struct {
	Available       bool                                  `json:"available"`
	Reason          string                                `json:"reason,omitempty"`
	ReadAt          string                                `json:"readAt,omitempty"`
	Host            serverLimitsCgroupUsageView           `json:"host"`
	WorkloadCGroups []serverLimitsWorkloadCGroupUsageView `json:"workloadCGroups"`
}

// serverLimitsPayload is the get_server_limits structuredContent returned to
// Oribi. Every field is always present so its view schema stays stable across
// enabled and disabled configurations.
type serverLimitsPayload struct {
	Present         bool                             `json:"present"`
	Enabled         bool                             `json:"enabled"`
	ConfigPath      string                           `json:"configPath"`
	Version         int                              `json:"version"`
	Host            serverLimitsHostView             `json:"host"`
	WorkloadCGroups []serverLimitsWorkloadCGroupView `json:"workloadCGroups"`
	Concurrency     serverLimitsConcurrencyView      `json:"concurrency"`
	HostSlice       string                           `json:"hostSlice"`
	HostScopeActive bool                             `json:"hostScopeActive"`
	CgroupUsage     serverLimitsUsageView            `json:"cgroupUsage"`
}

func serverLimitsCgroupViewFrom(cgroup CgroupLimits) serverLimitsCgroupView {
	return serverLimitsCgroupView{
		MemoryHigh:      cgroup.MemoryHigh,
		MemoryMax:       cgroup.MemoryMax,
		MemorySwapMax:   cgroup.MemorySwapMax,
		CPUQuotaPercent: cgroup.CPUQuotaPercent,
		TasksMax:        cgroup.TasksMax,
	}
}

func newServerLimitsPayload(limits *ServerLimits, configPath string) serverLimitsPayload {
	return newServerLimitsPayloadWithUsage(limits, configPath, nil)
}

func newServerLimitsPayloadWithUsage(limits *ServerLimits, configPath string, usageSampler *cgroupUsageSampler) serverLimitsPayload {
	payload := serverLimitsPayload{
		ConfigPath:      configPath,
		HostScopeActive: os.Getenv(HostScopeActiveEnv) == "1",
		CgroupUsage: serverLimitsUsageView{
			WorkloadCGroups: make([]serverLimitsWorkloadCGroupUsageView, 0),
		},
	}
	if usageSampler != nil {
		payload.CgroupUsage = usageSampler.sample(limits)
	} else {
		payload.CgroupUsage.Reason = "cgroup usage sampler unavailable"
	}
	if limits != nil {
		payload.Present = limits.Present()
		payload.Enabled = limits.Enabled()
		payload.Version = limits.Version
		payload.Host = serverLimitsHostView{
			Cgroup:             serverLimitsCgroupViewFrom(limits.Host.Cgroup),
			MinAvailableMemory: limits.Host.MinAvailableMemory,
		}
		workloadNames := make([]string, 0, len(limits.WorkloadCGroups))
		for name := range limits.WorkloadCGroups {
			workloadNames = append(workloadNames, name)
		}
		sort.Strings(workloadNames)
		payload.WorkloadCGroups = make([]serverLimitsWorkloadCGroupView, 0, len(workloadNames))
		for _, name := range workloadNames {
			payload.WorkloadCGroups = append(payload.WorkloadCGroups, serverLimitsWorkloadCGroupView{
				Name: name, serverLimitsCgroupView: serverLimitsCgroupViewFrom(limits.WorkloadCGroups[name]),
			})
		}
		groupNames := make([]string, 0, len(limits.Concurrency.LimitGroups))
		for name := range limits.Concurrency.LimitGroups {
			groupNames = append(groupNames, name)
		}
		sort.Strings(groupNames)
		payload.Concurrency = serverLimitsConcurrencyView{
			MaxActiveRoutes: limits.Concurrency.MaxActiveRoutes,
			LimitGroups:     make([]serverLimitsConcurrencyLimitGroupView, 0, len(groupNames)),
		}
		for _, name := range groupNames {
			payload.Concurrency.LimitGroups = append(payload.Concurrency.LimitGroups, serverLimitsConcurrencyLimitGroupView{
				Name: name, MaxActive: limits.Concurrency.LimitGroups[name].MaxActive,
			})
		}
	}
	if HostMemoryLimitsConfigured(limits) {
		payload.HostSlice = HostSliceName
	}
	return payload
}

func serverLimitsSchema() map[string]any {
	cgroupSchema := objectSchema([]string{"memoryHigh", "memoryMax", "memorySwapMax", "cpuQuotaPercent", "tasksMax"}, map[string]any{
		"memoryHigh":      map[string]any{"type": "string"},
		"memoryMax":       map[string]any{"type": "string"},
		"memorySwapMax":   map[string]any{"type": "string"},
		"cpuQuotaPercent": map[string]any{"type": "number"},
		"tasksMax":        map[string]any{"type": "number"},
	})
	workloadCGroupSchema := objectSchema([]string{"name", "memoryHigh", "memoryMax", "memorySwapMax", "cpuQuotaPercent", "tasksMax"}, map[string]any{
		"name":            map[string]any{"type": "string"},
		"memoryHigh":      map[string]any{"type": "string"},
		"memoryMax":       map[string]any{"type": "string"},
		"memorySwapMax":   map[string]any{"type": "string"},
		"cpuQuotaPercent": map[string]any{"type": "number"},
		"tasksMax":        map[string]any{"type": "number"},
	})
	limitGroupSchema := objectSchema([]string{"name", "maxActive"}, map[string]any{
		"name":      map[string]any{"type": "string"},
		"maxActive": map[string]any{"type": "number"},
	})
	cgroupUsageSchema := objectSchema([]string{
		"memoryCurrentBytes", "memorySwapCurrentBytes", "cpuUsageUsec",
		"cpuUsagePercent", "tasksCurrent", "cgroupCount",
	}, map[string]any{
		"memoryCurrentBytes":     map[string]any{"type": "number"},
		"memoryPeakBytes":        map[string]any{"type": "number"},
		"memorySwapCurrentBytes": map[string]any{"type": "number"},
		"memorySwapPeakBytes":    map[string]any{"type": "number"},
		"cpuUsageUsec":           map[string]any{"type": "number"},
		"cpuUsagePercent":        map[string]any{"type": "number"},
		"cpuUsagePercentPeak":    map[string]any{"type": "number"},
		"tasksCurrent":           map[string]any{"type": "number"},
		"tasksPeak":              map[string]any{"type": "number"},
		"cgroupCount":            map[string]any{"type": "number"},
	})
	cgroupUsageSchema["required"] = []string{
		"memoryCurrentBytes", "memoryPeakBytes", "memorySwapCurrentBytes",
		"memorySwapPeakBytes", "cpuUsageUsec", "tasksCurrent", "tasksPeak", "cgroupCount",
	}
	workloadCGroupUsageSchema := objectSchema([]string{
		"name", "memoryCurrentBytes", "memorySwapCurrentBytes", "cpuUsageUsec",
		"cpuUsagePercent", "tasksCurrent", "cgroupCount",
	}, map[string]any{
		"name":                   map[string]any{"type": "string"},
		"memoryCurrentBytes":     map[string]any{"type": "number"},
		"memoryPeakBytes":        map[string]any{"type": "number"},
		"memorySwapCurrentBytes": map[string]any{"type": "number"},
		"memorySwapPeakBytes":    map[string]any{"type": "number"},
		"cpuUsageUsec":           map[string]any{"type": "number"},
		"cpuUsagePercent":        map[string]any{"type": "number"},
		"cpuUsagePercentPeak":    map[string]any{"type": "number"},
		"tasksCurrent":           map[string]any{"type": "number"},
		"tasksPeak":              map[string]any{"type": "number"},
		"cgroupCount":            map[string]any{"type": "number"},
	})
	workloadCGroupUsageSchema["required"] = []string{
		"name", "memoryCurrentBytes", "memoryPeakBytes", "memorySwapCurrentBytes",
		"memorySwapPeakBytes", "cpuUsageUsec", "tasksCurrent", "tasksPeak", "cgroupCount",
	}
	return objectSchema([]string{
		"present", "enabled", "configPath", "version", "host", "workloadCGroups",
		"concurrency", "hostSlice", "hostScopeActive", "cgroupUsage",
	}, map[string]any{
		"present":    map[string]any{"type": "boolean"},
		"enabled":    map[string]any{"type": "boolean"},
		"configPath": map[string]any{"type": "string"},
		"version":    map[string]any{"type": "number"},
		"host": objectSchema([]string{"cgroup", "minAvailableMemory"}, map[string]any{
			"cgroup":             cgroupSchema,
			"minAvailableMemory": map[string]any{"type": "string"},
		}),
		"workloadCGroups": map[string]any{
			"type":  "array",
			"items": workloadCGroupSchema,
		},
		"concurrency": objectSchema([]string{"maxActiveRoutes", "limitGroups"}, map[string]any{
			"maxActiveRoutes": map[string]any{"type": "number"},
			"limitGroups": map[string]any{
				"type":  "array",
				"items": limitGroupSchema,
			},
		}),
		"hostSlice":       map[string]any{"type": "string"},
		"hostScopeActive": map[string]any{"type": "boolean"},
		"cgroupUsage": objectSchema([]string{"available", "host", "workloadCGroups"}, map[string]any{
			"available": map[string]any{"type": "boolean"},
			"reason":    map[string]any{"type": "string"},
			"readAt":    map[string]any{"type": "string"},
			"host":      cgroupUsageSchema,
			"workloadCGroups": map[string]any{
				"type":  "array",
				"items": workloadCGroupUsageSchema,
			},
		}),
	})
}
