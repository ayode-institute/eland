// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package view

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/eland/internal/view/registry"
	"github.com/ayode-institute/eland/internal/view/render"
)

func writeModelTestRows(t *testing.T, path, row string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := row + "\n" + `{"_metadata":{"fileVersion":"0000000000000000000000000000000000000000000000000000000000000000"}}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeModelTestJournalLeaf(t *testing.T, instance, agent, configPath string, input, cached, output, reasoning int64, cost string) *registry.Leaf {
	t.Helper()
	leafDir := t.TempDir()
	runDir := t.TempDir()
	logDir := t.TempDir()
	if agent == "" {
		agent = "fixer"
	}
	writeModelTestRows(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T12:00:00Z","kind":"ready","issue":"o/proj#1",`+
			`"instance":"`+instance+`","agent":"`+agent+`","step":"fixing-1",`+
			`"run":"host/20261208/120000s000001Z-101-fixer",`+
			`"storage":{"runDir":"`+runDir+`","logDir":"`+logDir+`"}}`+"\n"+
			`{"v":1,"ts":"2026-12-08T12:09:33Z","kind":"stop","instance":"`+instance+`","reason":"shutdown","wallMs":573000}`)
	if configPath != "" {
		if err := os.WriteFile(filepath.Join(runDir, "planning.json"), []byte(`{"configPath":`+jsonString(configPath)+"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	journal := `{"collection":"lifecycle","data":{"kind":"provider-attempt","recordId":"attempt-1","providerAttempt":{"usage":{` +
		`"input":{"state":"known","value":` + itoa(input) + `},` +
		`"cached":{"state":"known","value":` + itoa(cached) + `},` +
		`"output":{"state":"known","value":` + itoa(output) + `},` +
		`"reasoning":{"state":"known","value":` + itoa(reasoning) + `}},` +
		`"costUSD":"` + cost + `"}}}`
	journalPath := filepath.Join(runDir, "steps", "fixing-1", "klipspringer", "raw", "host", "20261208", instance, "journal", "s000.jsonl")
	if err := os.MkdirAll(filepath.Dir(journalPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(journalPath, []byte(journal+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &registry.Leaf{Path: leafDir, Rel: "proj/00/00/00/01/proj-00000001"}
}

func jsonString(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func itoa(value int64) string {
	if value == 0 {
		return "0"
	}
	digits := ""
	for value > 0 {
		digits = string(rune('0'+value%10)) + digits
		value /= 10
	}
	return digits
}

func TestModelsSortsAndAggregatesLiveInstanceUsage(t *testing.T) {
	oldCatalog := catalogModelFor
	defer func() { catalogModelFor = oldCatalog }()
	catalogModelFor = func(provider, model string) (registry.CatalogModel, bool) {
		switch provider + "|" + model {
		case "openrouter|anthropic/claude-haiku-5.5":
			return registry.CatalogModel{
				Name: "Sol 5.1", Creator: "anthropic",
				InputCost: 0.0000001, CachedCost: 0.00000001, OutputCost: 0.0000005,
				ReasoningCost: 0.0000009,
			}, true
		case "vercel|openai/gpt-6-luna":
			return registry.CatalogModel{
				Name: "GPT-6 Luna", Creator: "openai",
				InputCost: 0.0000002, CachedCost: 0.00000002, OutputCost: 0.0000008,
			}, true
		}
		return registry.CatalogModel{}, false
	}
	first := writeModelTestJournalLeaf(t, "inst-sol-1", "", "", 100, 20, 10, 5, "0.5")
	second := writeModelTestJournalLeaf(t, "inst-sol-2", "", "", 50, 10, 7, 2, "0.25")
	state := liveState{
		document: render.Live{Instances: []render.Instance{
			{Key: "sol-1", Instance: "inst-sol-1", Model: "openrouter/anthropic/claude-haiku-5.5 effort=high", Verdict: "working"},
			{Key: "luna", Instance: "", Model: "vercel/openai/gpt-6-luna effort=medium", Verdict: "working"},
			{Key: "sol-2", Instance: "inst-sol-2", Model: "openrouter/anthropic/claude-haiku-5.5 effort=high", Verdict: "working"},
			{Key: "deepseek", Instance: "", Model: "vercel/deepseek/deepseek-v4.1-flash-1214 effort=low", Verdict: "working"},
			{Key: "closed", Model: "vercel/google/gemini-4-argon effort=high", Verdict: "closed",
				Workflow: &records.Workflow{Status: records.StatusTerminal}},
			{Key: "queued", Model: "", Verdict: "queued"},
		}},
		leaves: map[string]*registry.Leaf{"sol-1": first, "sol-2": second},
	}
	rows := state.modelsOf()
	if len(rows) != 3 {
		t.Fatalf("models = %+v, want three non-terminal models", rows)
	}
	// Alphabetical by display model name: Deepseek fallback, GPT-6 Luna, Sol 5.1.
	if rows[0].Model != "Deepseek V4.1 Flash 1214" || rows[1].Model != "GPT-6 Luna" || rows[2].Model != "Sol 5.1" {
		t.Fatalf("model order = %q, %q, %q", rows[0].Model, rows[1].Model, rows[2].Model)
	}
	sol := rows[2]
	if sol.Provider != "OpenRouter" || sol.Creator != "Anthropic" || sol.Effort != "High" ||
		sol.ModelID != "anthropic/claude-haiku-5.5" || sol.Instances != 2 || !sol.UsageKnown {
		t.Fatalf("Sol row = %+v", sol)
	}
	if sol.InputTokens != 150 || sol.CachedTokens != 30 || sol.OutputTokens != 17 || sol.ReasoningTokens != 7 || sol.ToolCalls != 0 {
		t.Fatalf("Sol tokens = %+v", sol)
	}
	if sol.InputCostPerToken == nil || *sol.InputCostPerToken != 0.0000001 ||
		sol.CachedCostPerToken == nil || *sol.CachedCostPerToken != 0.00000001 ||
		sol.OutputCostPerToken == nil || *sol.OutputCostPerToken != 0.0000005 ||
		sol.ReasoningCostPerToken == nil || *sol.ReasoningCostPerToken != 0.0000009 {
		t.Fatalf("Sol per-token prices = %+v", sol)
	}
	if sol.CostUSD == nil || *sol.CostUSD != 0.75 || sol.CostEstimated {
		t.Fatalf("Sol cost = %v estimated=%v, want 0.75", sol.CostUSD, sol.CostEstimated)
	}
	luna := rows[1]
	if luna.Provider != "Vercel" || luna.Creator != "OpenAI" || luna.Effort != "Medium" || luna.UsageKnown {
		t.Fatalf("Luna row = %+v", luna)
	}
	if luna.ReasoningCostPerToken == nil || *luna.ReasoningCostPerToken != 0.0000008 {
		t.Fatalf("Luna reasoning price fallback = %+v", luna.ReasoningCostPerToken)
	}
	deepseek := rows[0]
	if deepseek.Provider != "Vercel" || deepseek.Creator != "DeepSeek" || deepseek.Effort != "Low" || deepseek.UsageKnown || deepseek.InputCostPerToken != nil {
		t.Fatalf("DeepSeek fallback row = %+v", deepseek)
	}
}

func TestModelsIncludesIssuesAndAlternatives(t *testing.T) {
	oldCatalog := catalogModelFor
	defer func() { catalogModelFor = oldCatalog }()
	catalogModelFor = func(provider, model string) (registry.CatalogModel, bool) {
		if model != "openai/gpt-6-luna" {
			return registry.CatalogModel{}, false
		}
		switch provider {
		case "vercel":
			return registry.CatalogModel{
				Name: "GPT-6 Luna", Creator: "openai",
				InputCost: 0.0000001, CachedCost: 0.00000001, OutputCost: 0.0000005,
			}, true
		case "openrouter":
			return registry.CatalogModel{
				Name: "GPT-6 Luna", Creator: "openai",
				InputCost: 0.0000002, CachedCost: 0.00000002, OutputCost: 0.0000008,
			}, true
		}
		return registry.CatalogModel{}, false
	}
	configPath := filepath.Join(t.TempDir(), "agents.json")
	config := `{
	  "providers": {
	    "vercel": {"models": {"gpt-luna-high": {"id": "openai/gpt-6-luna", "parameters": {"reasoning": {"effort": "high"}}}}},
	    "openrouter": {"models": {"gpt-luna-high": {"id": "openai/gpt-6-luna", "parameters": {"reasoning": {"effort": "high"}}}}}
	  },
	  "agents": {
	    "agent-reviewer": {
	      "selection": "price",
	      "choices": [
	        {"provider": "vercel", "model": "gpt-luna-high"},
	        {"provider": "openrouter", "model": "gpt-luna-high"}
	      ]
	    }
	  }
	}`
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	second := writeModelTestJournalLeaf(t, "inst-two", "agent-reviewer", configPath, 20, 5, 2, 1, "0.2")
	first := writeModelTestJournalLeaf(t, "inst-one", "agent-reviewer", configPath, 10, 2, 1, 1, "0.1")
	state := liveState{
		document: render.Live{Instances: []render.Instance{
			{Key: "issue-2", Issue: "o/proj#2", Agent: "agent-reviewer", Step: "reviewing-1", Verdict: "working",
				Instance: "inst-two", Model: "vercel/openai/gpt-6-luna effort=high"},
			{Key: "issue-1", Issue: "o/proj#1", Agent: "agent-reviewer", Step: "reviewing-1", Verdict: "working",
				Instance: "inst-one", Model: "vercel/openai/gpt-6-luna effort=high"},
		}},
		leaves: map[string]*registry.Leaf{"issue-1": first, "issue-2": second},
	}
	rows := state.modelsOf()
	if len(rows) != 1 {
		t.Fatalf("models = %+v, want one model", rows)
	}
	row := rows[0]
	if len(row.Issues) != 2 || row.Issues[0].Issue != "o/proj#1" || row.Issues[1].Issue != "o/proj#2" {
		t.Fatalf("issues = %+v, want sorted #1 then #2", row.Issues)
	}
	if row.Issues[0].Agent != "agent-reviewer" || row.Issues[0].Step != "reviewing-1" || row.Issues[0].Verdict != "working" {
		t.Fatalf("issue detail = %+v", row.Issues[0])
	}
	if row.SelectionReason != "cost" {
		t.Fatalf("selection reason = %q, want cost", row.SelectionReason)
	}
	if len(row.Alternatives) != 2 {
		t.Fatalf("alternatives = %+v, want two candidates", row.Alternatives)
	}
	selected, other := row.Alternatives[0], row.Alternatives[1]
	if !selected.Selected || selected.Provider != "Vercel" || selected.Model != "GPT-6 Luna" ||
		selected.Effort != "High" || selected.Reason != "cost" ||
		selected.InputCostPerToken == nil || *selected.InputCostPerToken != 0.0000001 ||
		selected.OutputCostPerToken == nil || *selected.OutputCostPerToken != 0.0000005 ||
		selected.CachedCostPerToken == nil || *selected.CachedCostPerToken != 0.00000001 ||
		selected.ReasoningCostPerToken == nil || *selected.ReasoningCostPerToken != 0.0000005 {
		t.Fatalf("selected alternative = %+v", selected)
	}
	if other.Selected || other.Provider != "OpenRouter" || other.Reason != "not selected" ||
		other.InputCostPerToken == nil || *other.InputCostPerToken != 0.0000002 ||
		other.ReasoningCostPerToken == nil || *other.ReasoningCostPerToken != 0.0000008 {
		t.Fatalf("other alternative = %+v", other)
	}
	if selectionReasonText(map[string]bool{"random": true}) != "random" ||
		selectionReasonText(map[string]bool{"preferred": true}) != "preferred" {
		t.Fatal("selection reason vocabulary is wrong")
	}
}

func TestModelsUsesSelectionAuditFromRawJournal(t *testing.T) {
	oldCatalog := catalogModelFor
	defer func() { catalogModelFor = oldCatalog }()
	catalogModelFor = func(provider, model string) (registry.CatalogModel, bool) {
		if model != "deepseek/deepseek-v4.1-flash-1214" {
			return registry.CatalogModel{}, false
		}
		return registry.CatalogModel{
			Name: "DeepSeek V4.1 Flash 1214", Creator: "deepseek",
			InputCost: 0.000000009, CachedCost: 0.000000005, OutputCost: 0.00000009,
		}, true
	}
	leaf := writeModelTestJournalLeaf(t, "inst-delivery", "agent-delivery", "", 10, 2, 1, 1, "0.01")
	session, err := leaf.ReadySession()
	if err != nil || session == nil || session.Storage == nil {
		t.Fatalf("ready session = %+v err=%v", session, err)
	}
	runDir := session.Storage.RunDir
	selection := `{"data":{"line":{"collection":"selection","data":{` +
		`"role":"agent-delivery","selection":"price","source":"gateway","request_id":"req-1",` +
		`"chosen":"openrouter/deepseek-flash-high","chosen_provider":"openrouter",` +
		`"chosen_model":"deepseek/deepseek-v4.1-flash-1214","chosen_effort":"high",` +
		`"reason":"lowest current input price per million",` +
		`"ranking_criteria":["input_per_million","output_per_million","configured_order"],` +
		`"price_lookup":"performed","choices":[` +
		`{"provider":"vercel","profile":"deepseek-flash-high","model":"deepseek/deepseek-v4.1-flash-1214","effort":"high","configured_position":1,"eligible":true,"rank":2,"selected":false,"price":{"input_per_million":0.25,"output_per_million":1}},` +
		`{"provider":"openrouter","profile":"deepseek-flash-high","model":"deepseek/deepseek-v4.1-flash-1214","effort":"high","configured_position":2,"eligible":true,"rank":1,"selected":true,"price":{"input_per_million":0.02,"output_per_million":0.1}}` +
		`]}},"router":"agent-delivery"}}`
	selectionPath := filepath.Join(runDir, "steps", "fixing-1", "klipspringer", "raw", "host", "20261208", "inst-delivery", "journal", "s001.jsonl")
	if err := os.WriteFile(selectionPath, []byte(selection+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	state := liveState{
		document: render.Live{Instances: []render.Instance{{
			Key: "issue-1", Issue: "o/proj#1", Agent: "agent-delivery", Step: "fixing-1", Verdict: "working",
			Instance: "inst-delivery", Model: "openrouter/deepseek/deepseek-v4.1-flash-1214 effort=high",
		}}},
		leaves: map[string]*registry.Leaf{"issue-1": leaf},
	}
	rows := state.modelsOf()
	if len(rows) != 1 {
		t.Fatalf("models = %+v, want one", rows)
	}
	row := rows[0]
	if row.SelectionReason != "cost" || len(row.Alternatives) != 2 {
		t.Fatalf("row = %+v", row)
	}
	near := func(value *float64, want float64) bool {
		return value != nil && math.Abs(*value-want) < 1e-12
	}
	selected, other := row.Alternatives[0], row.Alternatives[1]
	if !selected.Selected || selected.Provider != "OpenRouter" || selected.Reason != "cost" ||
		!near(selected.InputCostPerToken, 0.00000002) ||
		!near(selected.OutputCostPerToken, 0.0000001) ||
		!near(selected.CachedCostPerToken, 0.000000005) ||
		!near(selected.ReasoningCostPerToken, 0.0000001) {
		t.Fatalf("selected from selection audit = %+v", selected)
	}
	if other.Selected || other.Provider != "Vercel" || other.Reason != "not selected" ||
		!near(other.InputCostPerToken, 0.00000025) ||
		!near(other.OutputCostPerToken, 0.000001) ||
		!near(other.ReasoningCostPerToken, 0.000001) {
		t.Fatalf("other from selection audit = %+v", other)
	}
}
