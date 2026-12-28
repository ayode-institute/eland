// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package registry

import (
	"path/filepath"
	"testing"
)

func TestSelectionAuditReadsRawJournalSelectionRow(t *testing.T) {
	_, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "15", "proj-00000015")
	runDir := filepath.Join(t.TempDir(), "run")
	logDir := filepath.Join(t.TempDir(), "logs")
	instance := "120000s000015Z-100-deliverer"
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T12:00:00Z","kind":"ready","issue":"o/proj#15",`+
			`"instance":"`+instance+`","agent":"agent-delivery","step":"fixing-1",`+
			`"run":"host/20261208/120000s000001Z-101-deliverer",`+
			`"storage":{"runDir":"`+runDir+`","logDir":"`+logDir+`"}}`)
	row := `{"data":{"line":{"collection":"selection","data":{` +
		`"role":"agent-delivery","selection":"price","source":"gateway","request_id":"req-1",` +
		`"chosen":"openrouter/deepseek-flash-high","chosen_provider":"openrouter",` +
		`"chosen_profile":"deepseek-flash-high","chosen_model":"deepseek/deepseek-v4.1-flash-1214",` +
		`"chosen_effort":"high","reason":"lowest current input price per million",` +
		`"ranking_criteria":["input_per_million","output_per_million","configured_order"],` +
		`"price_lookup":"performed","choices":[` +
		`{"provider":"vercel","profile":"deepseek-flash-high","model":"deepseek/deepseek-v4.1-flash-1214","effort":"high","configured_position":1,"eligible":true,"rank":2,"selected":false,"price":{"input_per_million":0.25,"output_per_million":1,"observed_at":"2026-12-28T04:00:00Z"}},` +
		`{"provider":"openrouter","profile":"deepseek-flash-high","model":"deepseek/deepseek-v4.1-flash-1214","effort":"high","configured_position":2,"eligible":true,"rank":1,"selected":true,"price":{"input_per_million":0.02,"output_per_million":0.1,"observed_at":"2026-12-28T04:00:00Z"}}` +
		`]}},"router":"agent-delivery","run":"host/20261208/120000s000001Z-101-deliverer"}}`
	writePlain(t, filepath.Join(runDir, "steps", "fixing-1", "klipspringer", "raw", "host", "20261208", instance, "journal", "s000.jsonl"), row)
	leaf := openIssue(t, registryRoot, 15)
	audit, err := leaf.SelectionAudit(instance)
	if err != nil {
		t.Fatal(err)
	}
	if audit == nil {
		t.Fatal("selection audit not found")
	}
	if audit.Role != "agent-delivery" || audit.Selection != "price" ||
		audit.ChosenProvider != "openrouter" || audit.ChosenModel != "deepseek/deepseek-v4.1-flash-1214" ||
		audit.Reason != "lowest current input price per million" || audit.PriceLookup != "performed" ||
		len(audit.RankingCriteria) != 3 || len(audit.Choices) != 2 {
		t.Fatalf("audit = %+v", audit)
	}
	openrouter := audit.Choices[1]
	if openrouter.Provider != "openrouter" || !openrouter.Selected || openrouter.Rank != 1 ||
		openrouter.Price == nil || openrouter.Price.InputPerMillion != 0.02 || openrouter.Price.OutputPerMillion != 0.1 {
		t.Fatalf("openrouter choice = %+v", openrouter)
	}
	if audit.Choices[0].Provider != "vercel" || audit.Choices[0].Selected || audit.Choices[0].Rank != 2 ||
		audit.Choices[0].Price == nil || audit.Choices[0].Price.InputPerMillion != 0.25 {
		t.Fatalf("vercel choice = %+v", audit.Choices[0])
	}
}

func TestSelectionAuditReturnsNilWhenNoSelectionRowExists(t *testing.T) {
	_, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "16", "proj-00000016")
	instance := "120000s000016Z-100-deliverer"
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T12:00:00Z","kind":"ready","issue":"o/proj#16","instance":"`+instance+`",`+
			`"agent":"agent-delivery","step":"fixing-1","run":"r"}`)
	leaf := openIssue(t, registryRoot, 16)
	audit, err := leaf.SelectionAudit(instance)
	if err != nil || audit != nil {
		t.Fatalf("audit = %+v err=%v, want nil/nil", audit, err)
	}
}
