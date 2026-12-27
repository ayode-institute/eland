// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package registry

import (
	"path/filepath"
	"testing"

	"github.com/ayode-institute/eland/internal/view/records"
)

const providerFinishRow = `{"v":1,"ts":"2026-12-08T00:00:20Z","kind":"finish","reqId":"gen","outcome":"success","finishReason":"stop","chars":{"reasoning":0,"content":10,"toolArgs":0},"terminal":{"kind":"stop","source":"upstream"}}`

// TestCurrentTelemetryReadsTheRunJournal pins the local-first read: the last
// finish, summary and tool rows come from logs/<run-id>/telemetry.
func TestCurrentTelemetryReadsTheRunJournal(t *testing.T) {
	storage, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "07", "proj-00000007")
	telemetryDir := filepath.Join(storage, "proj", "7", "logs", "run7", "telemetry")
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T00:00:00Z","kind":"ready","issue":"o/proj#7",`+
			`"storage":{"root":"`+storage+`","issueDir":"`+filepath.Join(storage, "proj", "7")+`",`+
			`"runDir":"`+filepath.Join(storage, "proj", "7", "logs", "run7")+`",`+
			`"logDir":"`+telemetryDir+`","stateDir":"`+filepath.Join(storage, "proj", "7", "state")+`"}}`)
	writePlain(t, filepath.Join(telemetryDir, "provider.jsonl"),
		`{"v":1,"ts":"2026-12-08T00:00:01Z","kind":"attempt","reqId":"gen"}`+"\n"+
			`{"v":1,"ts":"2026-12-08T00:00:02Z","kind":"delta","reqId":"gen","chars":10}`+"\n"+
			providerFinishRow)
	writePlain(t, filepath.Join(telemetryDir, "summary.jsonl"),
		`{"v":1,"ts":"2026-12-08T00:00:20Z","turns":2,"modelCalls":3}`)
	writePlain(t, filepath.Join(telemetryDir, "tools.jsonl"),
		`{"v":1,"ts":"2026-12-08T00:00:20Z","callId":"c","tool":"read","phase":"end"}`)

	leaf := openIssue(t, registryRoot, 7)
	telemetry, err := leaf.CurrentTelemetry()
	if err != nil {
		t.Fatal(err)
	}
	if telemetry.Dir != telemetryDir {
		t.Fatalf("Dir = %q, want %q", telemetry.Dir, telemetryDir)
	}
	if telemetry.Provider == nil || telemetry.ProviderSource != SourceLocal {
		t.Fatalf("provider = %+v source = %q", telemetry.Provider, telemetry.ProviderSource)
	}
	outcome, _, err := records.ClassifyTurn(*telemetry.Provider)
	if err != nil || outcome != records.OutcomeFinalAnswer {
		t.Fatalf("turn = %s err=%v", outcome, err)
	}
	if telemetry.Summary == nil || telemetry.SummarySource != SourceLocal || telemetry.Summary.Turns != 2 {
		t.Fatalf("summary = %+v source = %q", telemetry.Summary, telemetry.SummarySource)
	}
	if telemetry.Tools == nil || telemetry.ToolsSource != SourceLocal || telemetry.Tools.Tool != "read" {
		t.Fatalf("tools = %+v source = %q", telemetry.Tools, telemetry.ToolsSource)
	}
}

// TestCurrentTelemetryDerivesTheRunFromState pins the no-reference path: the
// issue directory and @state.run name logs/<run-id>/telemetry.
func TestCurrentTelemetryDerivesTheRunFromState(t *testing.T) {
	storage, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "08", "proj-00000008")
	write(t, filepath.Join(leafDir, "@state"),
		`{"v":1,"ts":"2026-12-08T00:00:00Z","issue":"o/proj#8","run":"run8","host":"h","step":"s",`+
			`"agent":"a","instance":"i","seq":1,"from":"a","to":"b","outcome":"completed"}`)
	telemetryDir := filepath.Join(storage, "proj", "8", "logs", "run8", "telemetry")
	writePlain(t, filepath.Join(telemetryDir, "summary.jsonl"),
		`{"v":1,"ts":"2026-12-08T00:00:20Z","turns":5}`)

	leaf := openIssue(t, registryRoot, 8)
	telemetry, err := leaf.CurrentTelemetry()
	if err != nil {
		t.Fatal(err)
	}
	if telemetry.Dir != telemetryDir {
		t.Fatalf("Dir = %q, want %q", telemetry.Dir, telemetryDir)
	}
	if telemetry.Summary == nil || telemetry.Summary.Turns != 5 {
		t.Fatalf("summary = %+v", telemetry.Summary)
	}
}

// TestCurrentTelemetryFindsTheOnlyRunWithoutARunID pins the last derivation: one
// run directory holding telemetry is unambiguous even when @state has no run id.
func TestCurrentTelemetryFindsTheOnlyRunWithoutARunID(t *testing.T) {
	storage, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "09", "proj-00000009")
	write(t, filepath.Join(leafDir, "@state"),
		`{"v":1,"ts":"2026-12-08T00:00:00Z","issue":"o/proj#9","host":"h","step":"s",`+
			`"agent":"a","instance":"i","seq":1,"from":"a","to":"b","outcome":"completed"}`)
	telemetryDir := filepath.Join(storage, "proj", "9", "logs", "only-run", "telemetry")
	writePlain(t, filepath.Join(telemetryDir, "tools.jsonl"),
		`{"v":1,"ts":"2026-12-08T00:00:20Z","callId":"c","tool":"read","phase":"end"}`)

	leaf := openIssue(t, registryRoot, 9)
	telemetry, err := leaf.CurrentTelemetry()
	if err != nil {
		t.Fatal(err)
	}
	if telemetry.Dir != telemetryDir {
		t.Fatalf("Dir = %q, want %q", telemetry.Dir, telemetryDir)
	}
	if telemetry.Tools == nil || telemetry.Tools.Tool != "read" {
		t.Fatalf("tools = %+v", telemetry.Tools)
	}
}

// TestAPresentProviderJournalDoesNotFallBack pins the distinction between "no
// local file" and "no finish yet": a journal without a finish row is a turn in
// flight, not a reason to report an older legacy turn.
func TestAPresentProviderJournalDoesNotFallBack(t *testing.T) {
	storage, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "10", "proj-00000010")
	write(t, filepath.Join(leafDir, "@provider"), providerFinishRow)
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T00:00:00Z","kind":"ready","issue":"o/proj#10",`+
			`"storage":{"root":"`+storage+`","issueDir":"`+filepath.Join(storage, "proj", "10")+`",`+
			`"logDir":"`+filepath.Join(storage, "proj", "10", "logs", "run10", "telemetry")+`"}}`)
	writePlain(t, filepath.Join(storage, "proj", "10", "logs", "run10", "telemetry", "provider.jsonl"),
		`{"v":1,"ts":"2026-12-08T00:00:01Z","kind":"delta","reqId":"gen","chars":10}`)

	leaf := openIssue(t, registryRoot, 10)
	telemetry, err := leaf.CurrentTelemetry()
	if err != nil {
		t.Fatal(err)
	}
	if telemetry.Provider != nil {
		t.Fatalf("provider = %+v, want no finish while the local turn is in flight", telemetry.Provider)
	}
	if telemetry.ProviderSource != "" {
		t.Fatalf("provider source = %q, want empty", telemetry.ProviderSource)
	}
}
