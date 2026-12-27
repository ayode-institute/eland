// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package registry

import (
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// The instance's tokens are the last measured usage of each provider attempt;
// an attempt's earlier unknown row is not a zero and must not hide the measured
// finish. Tool calls are distinct call ids, not rows.
func TestHistoryStatSumsAttemptsAndCountsToolCalls(t *testing.T) {
	_, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "09", "proj-00000009")
	runDir := filepath.Join(t.TempDir(), "run")
	logDir := filepath.Join(t.TempDir(), "logs")
	instance := "120000s000001Z-100-fixer"
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T12:00:00Z","kind":"ready","issue":"o/proj#9",`+
			`"instance":"`+instance+`","agent":"fixer","step":"fixing-1",`+
			`"run":"host/20261208/120000s000002Z-101-fixer",`+
			`"storage":{"runDir":"`+runDir+`","logDir":"`+logDir+`"}}`+"\n"+
			`{"v":1,"ts":"2026-12-08T12:09:33Z","kind":"stop","instance":"`+instance+`","reason":"shutdown","wallMs":573000}`)
	journal := `{"collection":"lifecycle","data":{"kind":"provider-attempt","recordId":"attempt-1","providerAttempt":{"usage":{"input":{"state":"unknown"},"cached":{"state":"unknown"},"output":{"state":"unknown"},"reasoning":{"state":"unknown"}}}}}` + "\n" +
		`{"collection":"lifecycle","data":{"kind":"provider-attempt","recordId":"attempt-1","providerAttempt":{"usage":{"input":{"state":"known","value":100},"cached":{"state":"known","value":80},"output":{"state":"known","value":20},"reasoning":{"state":"known","value":5}},"costUSD":"0.0010"}}}` + "\n" +
		`{"collection":"lifecycle","data":{"kind":"provider-attempt","recordId":"attempt-2","providerAttempt":{"usage":{"input":{"state":"known","value":50},"cached":{"state":"known","value":10},"output":{"state":"known","value":7},"reasoning":{"state":"known","value":2}},"costUSD":"0.0020"}}}`
	writePlain(t, filepath.Join(runDir, "steps", "fixing-1", "klipspringer", "raw", "host", "20261208", instance, "journal", "s000.jsonl"), journal)
	writePlain(t, filepath.Join(logDir, "telemetry", "tools.jsonl"),
		`{"ts":"2026-12-08T12:00:01Z","instance":"`+instance+`","callId":"call-1","phase":"start"}`+"\n"+
			`{"ts":"2026-12-08T12:00:02Z","instance":"`+instance+`","callId":"call-1","phase":"end"}`+"\n"+
			`{"ts":"2026-12-08T12:00:03Z","instance":"`+instance+`","callId":"call-2","phase":"start"}`)

	leaf := openIssue(t, registryRoot, 9)
	stat, err := leaf.HistoryStat(instance)
	if err != nil {
		t.Fatal(err)
	}
	if stat.InputTokens != 150 || stat.CachedTokens != 90 || stat.OutputTokens != 27 || stat.ReasoningTokens != 7 {
		t.Fatalf("tokens = %+v", stat)
	}
	if stat.ToolCalls != 2 {
		t.Fatalf("tool calls = %d, want 2 distinct calls", stat.ToolCalls)
	}
	if stat.CostUSD == nil || *stat.CostUSD < 0.0029 || *stat.CostUSD > 0.0031 || stat.CostEstimated {
		t.Fatalf("cost = %v estimated=%v, want the recorded 0.0030", stat.CostUSD, stat.CostEstimated)
	}
	if stat.Running || stat.Wall != 573*time.Second {
		t.Fatalf("wall = %v running=%v", stat.Wall, stat.Running)
	}
	if stat.Start.IsZero() || stat.End.IsZero() {
		t.Fatalf("times = %v → %v", stat.Start, stat.End)
	}
}

// The board's row total is every agent log of the job, not only the current
// instance: the fixing-1 and fixing-2 sessions both contribute tokens, tool
// calls and cost.
func TestUsageStatSumsEveryAgentLog(t *testing.T) {
	_, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "10", "proj-00000010")
	runDir := filepath.Join(t.TempDir(), "run")
	logDir := filepath.Join(t.TempDir(), "logs")
	previousRun := filepath.Join(t.TempDir(), "previous")
	first, second := "120000s000010Z-100-fixer", "120500s000020Z-200-fixer"
	previous := "115959s000000Z-50-fixer"
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T12:00:00Z","kind":"ready","issue":"o/proj#10",`+
			`"instance":"`+first+`","agent":"fixer","step":"fixing-1",`+
			`"run":"host/20261208/120000s000001Z-101-fixer",`+
			`"storage":{"runDir":"`+runDir+`","logDir":"`+logDir+`"}}`+"\n"+
			`{"v":1,"ts":"2026-12-08T12:09:33Z","kind":"stop","instance":"`+first+`","reason":"shutdown","wallMs":573000}`+"\n"+
			`{"v":1,"ts":"2026-12-08T12:10:00Z","kind":"ready","issue":"o/proj#10",`+
			`"instance":"`+second+`","agent":"fixer","step":"fixing-2",`+
			`"run":"host/20261208/121000s000002Z-102-fixer",`+
			`"storage":{"runDir":"`+runDir+`","logDir":"`+logDir+`"}}`+"\n"+
			`{"v":1,"ts":"2026-12-08T12:20:00Z","kind":"stop","instance":"`+second+`","reason":"shutdown","wallMs":600000}`+"\n"+
			`{"v":1,"ts":"2026-12-08T11:00:00Z","kind":"ready","issue":"o/proj#10",`+
			`"instance":"`+previous+`","agent":"fixer","step":"fixing-0",`+
			`"run":"host/20261208/110000s000000Z-50-fixer",`+
			`"storage":{"runDir":"`+previousRun+`","logDir":"`+logDir+`"}}`+"\n"+
			`{"v":1,"ts":"2026-12-08T11:30:00Z","kind":"stop","instance":"`+previous+`","reason":"shutdown","wallMs":1800000}`)
	cases := map[string]struct {
		step, record  string
		input, output int
		cost          string
	}{
		first:  {"fixing-1", "attempt-1", 100, 20, "0.0010"},
		second: {"fixing-2", "attempt-2", 50, 7, "0.0020"},
	}
	for instance, testCase := range cases {
		journal := `{"collection":"lifecycle","data":{"kind":"provider-attempt","recordId":"` + testCase.record +
			`","providerAttempt":{"usage":{"input":{"state":"known","value":` + strconv.Itoa(testCase.input) +
			`},"cached":{"state":"unknown"},"output":{"state":"known","value":` + strconv.Itoa(testCase.output) +
			`},"reasoning":{"state":"unknown"}},"costUSD":"` + testCase.cost + `"}}}`
		writePlain(t, filepath.Join(runDir, "steps", testCase.step, "klipspringer", "raw", "host", "20261208", instance, "journal", "s000.jsonl"), journal)
	}
	// A previous route that worked the same issue is one of the leaf's agent logs
	// and is part of the row total.
	writePlain(t, filepath.Join(previousRun, "steps", "fixing-0", "klipspringer", "raw", "host", "20261208", previous, "journal", "s000.jsonl"),
		`{"collection":"lifecycle","data":{"kind":"provider-attempt","recordId":"attempt-0",`+
			`"providerAttempt":{"usage":{"input":{"state":"known","value":99999},"cached":{"state":"unknown"},`+
			`"output":{"state":"known","value":9999},"reasoning":{"state":"unknown"}},"costUSD":"9.99"}}}`)
	writePlain(t, filepath.Join(logDir, "telemetry", "tools.jsonl"),
		`{"ts":"2026-12-08T12:00:01Z","instance":"`+first+`","callId":"call-1"}`+"\n"+
			`{"ts":"2026-12-08T12:00:02Z","instance":"`+first+`","callId":"call-2"}`+"\n"+
			`{"ts":"2026-12-08T12:10:01Z","instance":"`+second+`","callId":"call-3"}`)

	leaf := openIssue(t, registryRoot, 10)
	stat, err := leaf.UsageStat()
	if err != nil {
		t.Fatal(err)
	}
	if stat.InputTokens != 100149 || stat.OutputTokens != 10026 {
		t.Fatalf("tokens = %+v, want every route of the leaf", stat)
	}
	if stat.ToolCalls != 3 {
		t.Fatalf("tool calls = %d, want every instance's calls", stat.ToolCalls)
	}
	if stat.Agents != 3 || stat.Wall != 2973*time.Second {
		t.Fatalf("agents = %d wall = %v, want 3 and 49m33s", stat.Agents, stat.Wall)
	}
	if stat.CostUSD == nil || *stat.CostUSD < 9.9929 || *stat.CostUSD > 9.9931 || stat.CostEstimated {
		t.Fatalf("cost = %v estimated=%v, want the recorded 9.9930", stat.CostUSD, stat.CostEstimated)
	}
}

// A total that leaves one measured log unpriced is not a total: the row shows no
// cost rather than a number that silently omits an instance.
func TestUsageStatRefusesAPartialCost(t *testing.T) {
	_, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "11", "proj-00000011")
	runDir := filepath.Join(t.TempDir(), "run")
	logDir := filepath.Join(t.TempDir(), "logs")
	instance := "120000s000011Z-100-fixer"
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T12:00:00Z","kind":"ready","issue":"o/proj#11",`+
			`"instance":"`+instance+`","agent":"fixer","step":"fixing-1",`+
			`"run":"host/20261208/120000s000001Z-101-fixer",`+
			`"storage":{"runDir":"`+runDir+`","logDir":"`+logDir+`"}}`)
	writePlain(t, filepath.Join(runDir, "steps", "fixing-1", "klipspringer", "raw", "host", "20261208", instance, "journal", "s000.jsonl"),
		`{"collection":"lifecycle","data":{"kind":"provider-attempt","recordId":"attempt-1",`+
			`"providerAttempt":{"usage":{"input":{"state":"known","value":100},"cached":{"state":"unknown"},`+
			`"output":{"state":"known","value":20},"reasoning":{"state":"unknown"}}}}}`)
	leaf := openIssue(t, registryRoot, 11)
	stat, err := leaf.UsageStat()
	if err != nil {
		t.Fatal(err)
	}
	if stat.InputTokens != 100 || stat.OutputTokens != 20 {
		t.Fatalf("tokens = %+v", stat)
	}
	if stat.CostUSD != nil || stat.CostEstimated {
		t.Fatalf("partial cost = %v estimated=%v, want no total", stat.CostUSD, stat.CostEstimated)
	}
}

// One estimated log makes the route's whole cost an estimate, even when the
// other logs reported exact charges.
func TestUsageStatMarksTheTotalEstimated(t *testing.T) {
	exact, priced := 1.25, 0.75
	total := UsageStat{}
	if !total.addCharge(rawUsage{input: 100, cost: &exact}) {
		t.Fatal("an exact charge left the total incomplete")
	}
	if !total.addCharge(rawUsage{input: 200, cost: &priced, costEstimated: true}) {
		t.Fatal("an estimated charge left the total incomplete")
	}
	if total.CostUSD == nil || *total.CostUSD < 1.999 || *total.CostUSD > 2.001 {
		t.Fatalf("cost = %v, want 2.00", total.CostUSD)
	}
	if !total.CostEstimated {
		t.Fatal("the total with one estimated log is not marked estimated")
	}
}

// An attempt with no recorded charge is priced from the catalog page, and that
// makes the total estimated; a recorded charge beside it is still counted.
func TestRawUsagePricesFromTheCatalog(t *testing.T) {
	done := make(chan struct{})
	close(done)
	catalogPages.Store("vercel", &catalogFetch{done: done, page: catalogPage{prices: map[string]price{
		"model-x": {input: 0.001, cached: 0.0001, output: 0.002},
	}}})
	defer catalogPages.Delete("vercel")
	recorded := 0.5
	usage := rawUsage{
		input: 1000, cached: 100, output: 100, recorded: &recorded,
		unpriced: []unpricedUsage{{Provider: "vercel", Model: "model-x", Input: 1000, Cached: 100, Output: 100}},
	}
	priced := usage.priced()
	// 0.5 recorded + (900 × 0.001) + (100 × 0.0001) + (100 × 0.002)
	if priced.cost == nil || *priced.cost < 1.6099 || *priced.cost > 1.6101 {
		t.Fatalf("cost = %v, want 1.61", priced.cost)
	}
	if !priced.costEstimated {
		t.Fatal("a catalog-priced total is not marked estimated")
	}
}

// The completion summaries in @summary are the board's source: the newest row
// per agent is its cumulative total, and an unpriced log is priced from the
// catalog and marks the total estimated.
func TestUsageStatReadsCompletionSummaries(t *testing.T) {
	done := make(chan struct{})
	close(done)
	catalogPages.Store("vercel", &catalogFetch{done: done, page: catalogPage{prices: map[string]price{
		"model-x": {input: 0.001, cached: 0.0001, output: 0.002},
	}}})
	defer catalogPages.Delete("vercel")
	_, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "12", "proj-00000012")
	first, second := "120000s000012Z-100-fixer", "121000s000013Z-200-fixer"
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T12:00:00Z","kind":"ready","issue":"o/proj#12","instance":"`+first+`","agent":"fixer","step":"fixing-1"}`+"\n"+
			`{"v":1,"ts":"2026-12-08T12:05:00Z","kind":"stop","instance":"`+first+`","reason":"shutdown","wallMs":300000}`+"\n"+
			`{"v":1,"ts":"2026-12-08T12:10:00Z","kind":"ready","issue":"o/proj#12","instance":"`+second+`","agent":"fixer","step":"fixing-2"}`+"\n"+
			`{"v":1,"ts":"2026-12-08T12:15:00Z","kind":"stop","instance":"`+second+`","reason":"shutdown","wallMs":300000}`)
	write(t, filepath.Join(leafDir, "@summary"),
		`{"instance":"`+first+`","srcSeq":1,"tokenUsage":{"prompt":100,"cached":40,"completion":20},"costUSD":"0.0010"}`+"\n"+
			`{"instance":"`+first+`","srcSeq":2,"tokenUsage":{"prompt":150,"cached":60,"completion":25},"costUSD":"0.0015"}`+"\n"+ // newest turn wins
			`{"instance":"`+second+`","srcSeq":3,"tokenUsage":{"prompt":50,"completion":5},"unpriced":[{"provider":"vercel","model":"model-x","prompt":50,"completion":5}]}`)
	leaf := openIssue(t, registryRoot, 12)
	stat, err := leaf.UsageStat()
	if err != nil {
		t.Fatal(err)
	}
	if stat.InputTokens != 200 || stat.CachedTokens != 60 || stat.OutputTokens != 30 {
		t.Fatalf("tokens = %+v, want the newest row per agent summed", stat)
	}
	want := 0.0015 + 0.05 + 0.01 // the newest charge plus the catalog price for 50 prompt and 5 output
	if stat.CostUSD == nil || *stat.CostUSD < want-1e-9 || *stat.CostUSD > want+1e-9 {
		t.Fatalf("cost = %v, want %.4f", stat.CostUSD, want)
	}
	if !stat.CostEstimated {
		t.Fatal("a total with a catalog-priced log is not marked estimated")
	}
}

// The wall total adds the running instance's elapsed time and does not grow
// for an older instance that merely lacks a stop row.
func TestUsageStatWallAddsOnlyTheRunningInstance(t *testing.T) {
	_, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "14", "proj-00000014")
	started := time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339Nano)
	stopped, running := "120000s000014Z-100-fixer", "121000s000015Z-200-fixer"
	orphan := "110000s000012Z-90-fixer"
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T11:00:00Z","kind":"ready","issue":"o/proj#14","instance":"`+orphan+`","agent":"fixer","step":"fixing-0"}`+"\n"+
			`{"v":1,"ts":"2026-12-08T12:00:00Z","kind":"ready","issue":"o/proj#14","instance":"`+stopped+`","agent":"fixer","step":"fixing-1"}`+"\n"+
			`{"v":1,"ts":"2026-12-08T12:05:00Z","kind":"stop","instance":"`+stopped+`","reason":"shutdown","wallMs":600000}`+"\n"+
			`{"v":1,"ts":"`+started+`","kind":"ready","issue":"o/proj#14","instance":"`+running+`","agent":"fixer","step":"fixing-2"}`)
	leaf := openIssue(t, registryRoot, 14)
	stat, err := leaf.UsageStat()
	if err != nil {
		t.Fatal(err)
	}
	if stat.Agents != 3 {
		t.Fatalf("agents = %d, want 3 history rows", stat.Agents)
	}
	if stat.Wall < 12*time.Minute || stat.Wall > 12*time.Minute+10*time.Second {
		t.Fatalf("wall = %v, want 10m stopped + ~2m running", stat.Wall)
	}
}
