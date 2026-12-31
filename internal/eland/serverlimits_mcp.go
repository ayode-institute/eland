// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import "os"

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

type serverLimitsStepView struct {
	Cgroup  serverLimitsCgroupView `json:"cgroup"`
	Builder serverLimitsCgroupView `json:"builder"`
}

type serverLimitsConcurrencyView struct {
	MaxActiveRoutes int `json:"maxActiveRoutes"`
	MaxHeavySteps   int `json:"maxHeavySteps"`
}

// serverLimitsPayload is the get_server_limits structuredContent returned to
// Oribi. Every field is always present so its view schema stays stable across
// enabled and disabled configurations.
type serverLimitsPayload struct {
	Present         bool                        `json:"present"`
	Enabled         bool                        `json:"enabled"`
	ConfigPath      string                      `json:"configPath"`
	Version         int                         `json:"version"`
	Host            serverLimitsHostView        `json:"host"`
	Step            serverLimitsStepView        `json:"step"`
	Concurrency     serverLimitsConcurrencyView `json:"concurrency"`
	HostSlice       string                      `json:"hostSlice"`
	HostScopeActive bool                        `json:"hostScopeActive"`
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
	payload := serverLimitsPayload{
		ConfigPath:      configPath,
		HostScopeActive: os.Getenv(HostScopeActiveEnv) == "1",
	}
	if limits != nil {
		payload.Present = limits.Present()
		payload.Enabled = limits.Enabled()
		payload.Version = limits.Version
		payload.Host = serverLimitsHostView{
			Cgroup:             serverLimitsCgroupViewFrom(limits.Host.Cgroup),
			MinAvailableMemory: limits.Host.MinAvailableMemory,
		}
		payload.Step = serverLimitsStepView{
			Cgroup:  serverLimitsCgroupViewFrom(limits.Step.Cgroup),
			Builder: serverLimitsCgroupViewFrom(limits.Step.Builder),
		}
		payload.Concurrency = serverLimitsConcurrencyView{
			MaxActiveRoutes: limits.Concurrency.MaxActiveRoutes,
			MaxHeavySteps:   limits.Concurrency.MaxHeavySteps,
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
	return objectSchema([]string{
		"present", "enabled", "configPath", "version", "host", "step",
		"concurrency", "hostSlice", "hostScopeActive",
	}, map[string]any{
		"present":    map[string]any{"type": "boolean"},
		"enabled":    map[string]any{"type": "boolean"},
		"configPath": map[string]any{"type": "string"},
		"version":    map[string]any{"type": "number"},
		"host": objectSchema([]string{"cgroup", "minAvailableMemory"}, map[string]any{
			"cgroup":             cgroupSchema,
			"minAvailableMemory": map[string]any{"type": "string"},
		}),
		"step": objectSchema([]string{"cgroup", "builder"}, map[string]any{
			"cgroup":  cgroupSchema,
			"builder": cgroupSchema,
		}),
		"concurrency": objectSchema([]string{"maxActiveRoutes", "maxHeavySteps"}, map[string]any{
			"maxActiveRoutes": map[string]any{"type": "number"},
			"maxHeavySteps":   map[string]any{"type": "number"},
		}),
		"hostSlice":       map[string]any{"type": "string"},
		"hostScopeActive": map[string]any{"type": "boolean"},
	})
}
