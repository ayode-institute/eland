// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package view

import (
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

func writeModelTestJournalLeaf(t *testing.T, instance string, input, cached, output, reasoning int64, cost string) *registry.Leaf {
	t.Helper()
	leafDir := t.TempDir()
	runDir := t.TempDir()
	logDir := t.TempDir()
	writeModelTestRows(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T12:00:00Z","kind":"ready","issue":"o/proj#1",`+
			`"instance":"`+instance+`","agent":"fixer","step":"fixing-1",`+
			`"run":"host/20261208/120000s000001Z-101-fixer",`+
			`"storage":{"runDir":"`+runDir+`","logDir":"`+logDir+`"}}`+"\n"+
			`{"v":1,"ts":"2026-12-08T12:09:33Z","kind":"stop","instance":"`+instance+`","reason":"shutdown","wallMs":573000}`)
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
			}, true
		case "vercel|openai/gpt-6-luna":
			return registry.CatalogModel{
				Name: "GPT-6 Luna", Creator: "openai",
				InputCost: 0.0000002, CachedCost: 0.00000002, OutputCost: 0.0000008,
			}, true
		}
		return registry.CatalogModel{}, false
	}
	first := writeModelTestJournalLeaf(t, "inst-sol-1", 100, 20, 10, 5, "0.5")
	second := writeModelTestJournalLeaf(t, "inst-sol-2", 50, 10, 7, 2, "0.25")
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
		sol.OutputCostPerToken == nil || *sol.OutputCostPerToken != 0.0000005 {
		t.Fatalf("Sol per-token prices = %+v", sol)
	}
	if sol.CostUSD == nil || *sol.CostUSD != 0.75 || sol.CostEstimated {
		t.Fatalf("Sol cost = %v estimated=%v, want 0.75", sol.CostUSD, sol.CostEstimated)
	}
	luna := rows[1]
	if luna.Provider != "Vercel" || luna.Creator != "OpenAI" || luna.Effort != "Medium" || luna.UsageKnown {
		t.Fatalf("Luna row = %+v", luna)
	}
	deepseek := rows[0]
	if deepseek.Provider != "Vercel" || deepseek.Creator != "DeepSeek" || deepseek.Effort != "Low" || deepseek.UsageKnown || deepseek.InputCostPerToken != nil {
		t.Fatalf("DeepSeek fallback row = %+v", deepseek)
	}
}
