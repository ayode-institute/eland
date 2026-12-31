// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	viewpkg "github.com/ayode-institute/eland/internal/view"
	viewcorpus "github.com/ayode-institute/eland/internal/view/corpus"
)

func viewTools() []string {
	return []string{
		"view_schemas", "get_server_limits", "get_live_view", "get_models_view", "get_issue_view", "check_issue",
		"get_questions", "get_question_history", "list_agents", "list_runs",
		"list_interventions", "get_issue_record", "get_log", "get_history_stat",
		"get_journal_entry", "get_issue_analysis", "get_issue_graph", "get_mcp_servers",
		"get_answer_context", "remove_terminal_link",
		"get_scheduled_jobs", "get_scheduled_job_logs", "list_queues", "get_queue_messages",
	}
}

func TestLiveViewSchemaAllowsNullRouteProgressArrays(t *testing.T) {
	schemas, ok := viewSchemas()["schemas"].(map[string]any)
	if !ok {
		t.Fatal("view schemas missing")
	}
	live, ok := schemas["get_live_view"].(map[string]any)
	if !ok {
		t.Fatal("get_live_view schema missing")
	}
	rows := live["properties"].(map[string]any)["rows"].(map[string]any)
	properties := rows["items"].(map[string]any)["properties"].(map[string]any)
	for _, name := range []string{"RouteProgress", "RouteProgressCounts", "RouteProgressAgents"} {
		types, ok := properties[name].(map[string]any)["type"].([]string)
		if !ok {
			t.Fatalf("%s type is not a type list", name)
		}
		hasArray, hasNull := false, false
		for _, kind := range types {
			switch kind {
			case "array":
				hasArray = true
			case "null":
				hasNull = true
			}
		}
		if !hasArray || !hasNull {
			t.Fatalf("%s types = %v, want array and null", name, types)
		}
	}
}

func TestMCPListsViewToolsAndSchemas(t *testing.T) {
	names := map[string]bool{}
	for _, tool := range mcpTools() {
		names[tool.Name] = true
	}
	for _, name := range viewTools() {
		if !names[name] {
			t.Fatalf("tools/list is missing view tool %s", name)
		}
	}
	schemas := viewSchemas()
	if schemas["version"] != ViewContractVersion {
		t.Fatalf("schema contract version = %v, want %s", schemas["version"], ViewContractVersion)
	}
	served, _ := schemas["schemas"].(map[string]any)
	for _, name := range viewTools() {
		if _, ok := served[name]; !ok {
			t.Fatalf("view_schemas is missing schema for %s", name)
		}
	}
}

func TestMCPViewToolsServeCorpus(t *testing.T) {
	tree := t.TempDir()
	if err := viewcorpus.Write(tree); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(tree, "registry")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	controller := testControllerWithStorage(t, root, tree, &now, &fakeSteer{}, &fakeRegistry{}, time.Second)
	server := httptest.NewServer(testHandler(t, controller, nil))
	defer server.Close()

	result := toolCall(t, server.URL, "view_schemas", map[string]any{})
	if result.IsError {
		t.Fatalf("view_schemas failed: %s", result.Content)
	}
	var schemaDoc struct {
		Version string                    `json:"version"`
		Schemas map[string]map[string]any `json:"schemas"`
	}
	if err := json.Unmarshal(result.StructuredContent, &schemaDoc); err != nil {
		t.Fatal(err)
	}
	if schemaDoc.Version != ViewContractVersion {
		t.Fatalf("version = %q", schemaDoc.Version)
	}

	live := toolCall(t, server.URL, "get_live_view", map[string]any{})
	if live.IsError {
		t.Fatalf("get_live_view failed: %s", live.Content)
	}
	var payload struct {
		Document  map[string]any   `json:"document"`
		Rows      []map[string]any `json:"rows"`
		Questions []map[string]any `json:"questions"`
	}
	if err := json.Unmarshal(live.StructuredContent, &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Document) == 0 || payload.Rows == nil || payload.Questions == nil {
		t.Fatalf("get_live_view payload incomplete: %+v", payload)
	}

	issue := fmt.Sprintf("ayode-institute/%s#%d", viewcorpus.Project, viewcorpus.Issues.Healthy)
	show := toolCall(t, server.URL, "get_issue_view", map[string]any{"issue": issue})
	if show.IsError {
		t.Fatalf("get_issue_view failed: %s", show.Content)
	}
	var showDoc struct {
		Issue string `json:"issue"`
		Found bool   `json:"found"`
		Leaf  string `json:"leaf"`
	}
	if err := json.Unmarshal(show.StructuredContent, &showDoc); err != nil {
		t.Fatal(err)
	}
	if !showDoc.Found || showDoc.Issue != issue || showDoc.Leaf == "" {
		t.Fatalf("show = %+v", showDoc)
	}

	check := toolCall(t, server.URL, "check_issue", map[string]any{"issue": issue})
	if check.IsError {
		t.Fatalf("check_issue failed: %s", check.Content)
	}
	var checkDoc struct {
		Found   bool   `json:"found"`
		Verdict string `json:"verdict"`
	}
	if err := json.Unmarshal(check.StructuredContent, &checkDoc); err != nil {
		t.Fatal(err)
	}
	if !checkDoc.Found || checkDoc.Verdict == "" {
		t.Fatalf("check = %+v", checkDoc)
	}

	for _, tool := range []struct {
		name string
		args map[string]any
	}{
		{"get_questions", map[string]any{}},
		{"get_question_history", map[string]any{}},
		{"list_agents", map[string]any{}},
		{"list_runs", map[string]any{}},
		{"list_interventions", map[string]any{"issue": issue, "limit": 5}},
	} {
		res := toolCall(t, server.URL, tool.name, tool.args)
		if res.IsError {
			t.Fatalf("%s failed: %s", tool.name, res.Content)
		}
	}

	// Select a row that exists in the live payload and exercise the per-row
	// read models plus the terminal link mutation.
	if len(payload.Rows) == 0 {
		t.Fatal("corpus live view has no rows")
	}
	key, _ := payload.Rows[0]["Key"].(string)
	if key == "" {
		key, _ = payload.Rows[0]["key"].(string)
	}
	if key == "" {
		t.Fatalf("first row has no key: %+v", payload.Rows[0])
	}
	recordResult := toolCall(t, server.URL, "get_issue_record", map[string]any{"key": key})
	if recordResult.IsError {
		t.Fatalf("get_issue_record failed: %s", recordResult.Content)
	}
	var record struct {
		Whole       []string `json:"Whole"`
		Collections []string `json:"Collections"`
		History     []any    `json:"History"`
	}
	if err := json.Unmarshal(recordResult.StructuredContent, &record); err != nil {
		t.Fatal(err)
	}
	if record.Whole == nil || record.Collections == nil || record.History == nil {
		t.Fatalf("record = %+v", record)
	}
	collection := "none"
	if len(record.Collections) > 0 {
		collection = record.Collections[0]
	}
	logResult := toolCall(t, server.URL, "get_log", map[string]any{"key": key, "collection": collection})
	if logResult.IsError {
		t.Fatalf("get_log failed: %s", logResult.Content)
	}
	if res := toolCall(t, server.URL, "get_issue_analysis", map[string]any{"key": key}); res.IsError {
		t.Fatalf("get_issue_analysis failed: %s", res.Content)
	}
	if res := toolCall(t, server.URL, "get_issue_graph", map[string]any{"key": key, "width": 80}); res.IsError {
		t.Fatalf("get_issue_graph failed: %s", res.Content)
	}
	if res := toolCall(t, server.URL, "get_history_stat", map[string]any{"key": key, "instance": "none"}); res.IsError {
		t.Fatalf("get_history_stat failed: %s", res.Content)
	}
	if res := toolCall(t, server.URL, "get_mcp_servers", map[string]any{"key": key, "step": "planning"}); res.IsError {
		t.Fatalf("get_mcp_servers failed: %s", res.Content)
	}
	if res := toolCall(t, server.URL, "remove_terminal_link", map[string]any{"bucket": "succeeded", "key": "missing-link"}); !res.IsError {
		t.Fatalf("remove_terminal_link accepted a missing link: %s", res.StructuredContent)
	}
}

func TestVerifyCLIAndLegacyRemoval(t *testing.T) {
	tree := t.TempDir()
	if err := viewcorpus.Write(tree); err != nil {
		t.Fatal(err)
	}
	root := viewcorpus.RegistryRoot(tree)
	var stdout, stderr bytes.Buffer
	status := viewpkg.VerifyCLI([]string{"--sassaby-root", root, "--storage-root", tree, "--json"}, &stdout, &stderr)
	if status != 0 && status != 1 && status != 2 {
		t.Fatalf("VerifyCLI exit = %d", status)
	}
	var document struct {
		Root     string           `json:"root"`
		Leaves   int              `json:"leaves"`
		Worst    string           `json:"worst"`
		Findings []map[string]any `json:"findings"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &document); err != nil {
		t.Fatalf("verify JSON: %v: %s", err, stdout.String())
	}
	if document.Root == "" || document.Leaves == 0 || document.Worst == "" || document.Findings == nil {
		t.Fatalf("verify document = %+v", document)
	}
	var legacyOut, legacyErr bytes.Buffer
	if got := viewpkg.VerifyCLI([]string{"--sassaby-root", root, "--legacy"}, &legacyOut, &legacyErr); got != 2 {
		t.Fatalf("--legacy must be refused as usage, got exit %d", got)
	}
	if !strings.Contains(legacyErr.String(), "flag provided but not defined") {
		t.Fatalf("--legacy refusal = %q", legacyErr.String())
	}
}
