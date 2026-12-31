// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func serverLimitsTestEndpoint(t *testing.T, limits *ServerLimits, configPath string) string {
	t.Helper()
	root, _ := newRoot(t)
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	controller := testController(t, root, &now, &fakeSteer{}, &fakeRegistry{}, time.Second)
	hartebeest := NewHartebeestController(controller.monitor, &fakeRegistry{}, "/bin/true", "eland-host", "eland/run", time.Second, time.Second, nil)
	handler := NewMCPHandlerWithQueuesAndLimits(controller, hartebeest, nil, nil, nil, nil, limits, configPath)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server.URL
}

func TestGetServerLimitsReturnsConfiguredValuesAndSchema(t *testing.T) {
	t.Setenv(HostScopeActiveEnv, "1")
	limits, err := ParseServerLimits([]byte(exampleServerLimits), "/home/operator/.config/server-limits.json")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := serverLimitsTestEndpoint(t, limits, "/home/operator/.config/server-limits.json")
	result := toolCall(t, endpoint, "get_server_limits", map[string]any{})
	if result.IsError {
		t.Fatalf("get_server_limits failed: %s", result.Content)
	}
	var payload serverLimitsPayload
	if err := json.Unmarshal(result.StructuredContent, &payload); err != nil {
		t.Fatalf("decode payload: %v (%s)", err, result.StructuredContent)
	}
	if !payload.Present || !payload.Enabled || payload.Version != 1 || payload.ConfigPath != "/home/operator/.config/server-limits.json" {
		t.Fatalf("metadata = %+v", payload)
	}
	if payload.Host.Cgroup.MemoryHigh != "40G" || payload.Host.Cgroup.MemoryMax != "48G" ||
		payload.Host.Cgroup.MemorySwapMax != "8G" || payload.Host.MinAvailableMemory != "12G" {
		t.Fatalf("host = %+v", payload.Host)
	}
	if payload.Step.Cgroup.MemoryHigh != "5G" || payload.Step.Cgroup.MemoryMax != "7G" ||
		payload.Step.Cgroup.MemorySwapMax != "1G" || payload.Step.Cgroup.CPUQuotaPercent != 400 ||
		payload.Step.Cgroup.TasksMax != 512 || payload.Step.Builder.MemoryHigh != "8G" ||
		payload.Step.Builder.MemoryMax != "12G" || payload.Step.Builder.MemorySwapMax != "2G" {
		t.Fatalf("step = %+v", payload.Step)
	}
	if payload.Concurrency.MaxActiveRoutes != 8 || payload.Concurrency.MaxHeavySteps != 4 {
		t.Fatalf("concurrency = %+v", payload.Concurrency)
	}
	if payload.HostSlice != HostSliceName || !payload.HostScopeActive {
		t.Fatalf("host scope = %+v", payload)
	}
	schemasResult := toolCall(t, endpoint, "view_schemas", map[string]any{})
	var schemaDoc struct {
		Schemas map[string]map[string]any `json:"schemas"`
	}
	if err := json.Unmarshal(schemasResult.StructuredContent, &schemaDoc); err != nil {
		t.Fatal(err)
	}
	if schemaDoc.Schemas["get_server_limits"] == nil {
		t.Fatal("view_schemas missing get_server_limits")
	}
	required, _ := json.Marshal(schemaDoc.Schemas["get_server_limits"]["required"])
	want := `["present","enabled","configPath","version","host","step","concurrency","hostSlice","hostScopeActive"]`
	if string(required) != want {
		t.Fatalf("required = %s, want %s", required, want)
	}
}

func TestGetServerLimitsReturnsDisabledStateWhenAbsent(t *testing.T) {
	t.Setenv(HostScopeActiveEnv, "")
	missing := filepath.Join(t.TempDir(), "server-limits.json")
	limits, err := LoadServerLimits(missing)
	if err != nil {
		t.Fatal(err)
	}
	endpoint := serverLimitsTestEndpoint(t, limits, missing)
	result := toolCall(t, endpoint, "get_server_limits", map[string]any{})
	if result.IsError {
		t.Fatalf("get_server_limits failed: %s", result.Content)
	}
	var payload serverLimitsPayload
	if err := json.Unmarshal(result.StructuredContent, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Present || payload.Enabled || payload.Version != 0 || payload.ConfigPath != missing {
		t.Fatalf("disabled metadata = %+v", payload)
	}
	if payload.Host.Cgroup.MemoryMax != "" || payload.Step.Cgroup.MemoryMax != "" ||
		payload.Concurrency.MaxActiveRoutes != 0 || payload.Concurrency.MaxHeavySteps != 0 ||
		payload.HostSlice != "" || payload.HostScopeActive {
		t.Fatalf("disabled limits = %+v", payload)
	}
}

func TestGetServerLimitsRejectsArguments(t *testing.T) {
	endpoint := serverLimitsTestEndpoint(t, nil, "")
	rpc, status := rpcCall(t, endpoint, "tools/call", map[string]any{
		"name": "get_server_limits", "arguments": map[string]any{"unexpected": true},
	}, testProtocol, "")
	if status != http.StatusOK || rpc.Error == nil {
		t.Fatalf("extra argument accepted: status=%d rpc=%+v", status, rpc)
	}
	if !containsAny(rpc.Error.Message, "argument", "unexpected") {
		t.Fatalf("error message = %q", rpc.Error.Message)
	}
}

func containsAny(value string, needles ...string) bool {
	for _, needle := range needles {
		if needle != "" && strings.Contains(value, needle) {
			return true
		}
	}
	return false
}
