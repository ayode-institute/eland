// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package registry

import (
	"path/filepath"
	"strings"
	"testing"
)

// A history entry's log is that instance's telemetry, not the leaf's newest
// activity: the rows are filtered by the instance the row displays.
func TestHistoryLogReadsOneInstancesTelemetry(t *testing.T) {
	_, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "08", "proj-00000008")
	runDir := filepath.Join(t.TempDir(), "run")
	logDir := filepath.Join(t.TempDir(), "logs")
	instance := "120000s000001Z-100-fixer"
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T12:00:00Z","kind":"ready","issue":"o/proj#8",`+
			`"instance":"`+instance+`","agent":"fixer","step":"fixing-1",`+
			`"run":"host/20261208/120000s000002Z-101-fixer",`+
			`"storage":{"runDir":"`+runDir+`","logDir":"`+logDir+`"}}`+"\n"+
			`{"v":1,"ts":"2026-12-08T12:09:33Z","kind":"stop","reason":"shutdown","wallMs":573000}`)
	writePlain(t, filepath.Join(runDir, "steps", "fixing-1", "launch.log"), `{"ready":"ok"}`)
	writePlain(t, filepath.Join(logDir, "telemetry", "summary.jsonl"),
		`{"ts":"2026-12-08T12:05:00Z","instance":"`+instance+`","turns":2,"modelCalls":2,"toolCalls":1,"longestTurnMs":900,"longestGapMs":20}`+"\n"+
			`{"ts":"2026-12-08T12:06:00Z","instance":"other","turns":99}`)
	writePlain(t, filepath.Join(logDir, "telemetry", "tools.jsonl"),
		`{"ts":"2026-12-08T12:05:01Z","instance":"`+instance+`","tool":"shell","phase":"start","callId":"call-1"}`)

	leaf := openIssue(t, registryRoot, 8)
	lines, err := leaf.Log("history/"+instance+".log", 10)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"=== instance " + instance + " ===", "turn summary turns=2", "tool=shell", "launch.log"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("history log lacks %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "turns=99") {
		t.Fatalf("another instance's telemetry leaked in:\n%s", joined)
	}
	// The identity banner ends the oldest-first read, so the log pane's
	// newest-first draw puts it at the top.
	start := len(lines) - 8
	if start < 0 {
		start = 0
	}
	if !strings.Contains(strings.Join(lines[start:], "\n"), "=== instance ") {
		t.Fatalf("banner is not at the end of the read: %q", lines[start:])
	}
}

// A leaf written before @state carried evidence still keeps its archive in one
// append-only file; each line shows that instance's section, matched by step and
// run, newest first.
func TestArchivistReportSelectsTheInstancesSection(t *testing.T) {
	storage, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "13", "proj-00000013")
	first, second := "120000s000013Z-100-archivist", "121000s000014Z-200-archivist"
	runDir := filepath.Join(issueDir(storage, "13"), "logs")
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T12:00:00Z","kind":"ready","issue":"o/proj#13","instance":"`+first+`","agent":"archivist","step":"abandoned-1","storage":{"runDir":"`+filepath.Join(runDir, "run-a")+`","logDir":"`+filepath.Join(runDir, "run-a")+`"}}`+"\n"+
			`{"v":1,"ts":"2026-12-08T12:10:00Z","kind":"ready","issue":"o/proj#13","instance":"`+second+`","agent":"archivist","step":"abandoned-2","storage":{"runDir":"`+filepath.Join(runDir, "run-b")+`","logDir":"`+filepath.Join(runDir, "run-b")+`"}}`)
	writePlain(t, filepath.Join(issueDir(storage, "13"), "state", "archivist.md"),
		"===== 2026-12-08T12:05:00Z route=run-a step=abandoned-1 sha256=aaa =====\n"+
			"# First archive\nfirst body\n"+
			"===== 2026-12-08T12:15:00Z route=run-b step=abandoned-2 sha256=bbb =====\n"+
			"# Second archive\nsecond body\n"+
			"===== 2026-12-08T12:25:00Z route=run-a step=abandoned-1 sha256=ccc =====\n"+
			"# First rerun\nrerun body")
	leaf := openIssue(t, registryRoot, 13)
	lines, err := leaf.Log("history/"+first+".md", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 3 || !strings.Contains(lines[1], "First rerun") || strings.Contains(strings.Join(lines, "\n"), "Second archive") {
		t.Fatalf("first report = %v, want the newest section for that step", lines)
	}
	lines, err = leaf.Log("history/"+second+".md", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 3 || !strings.Contains(lines[1], "Second archive") || strings.Contains(strings.Join(lines, "\n"), "First archive") {
		t.Fatalf("second report = %v", lines)
	}
}

// The archive record is the step's evidence artifact, the same artifact every
// agent produces, named by the leaf's own @state row. A stale section in the
// legacy append-only file must not win over it.
func TestArchivistReportReadsTheStepEvidence(t *testing.T) {
	storage, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "14", "proj-00000014")
	instance := "120000s000014Z-100-archivist"
	runDir := filepath.Join(issueDir(storage, "14"), "logs", "run-a")
	record := filepath.Join(runDir, "steps", "abandoned-1", "work.abandoned.md")
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T12:00:00Z","kind":"ready","issue":"o/proj#14","instance":"`+instance+`","agent":"archivist","step":"abandoned-1","run":"host/20261208/120000s000014Z-100-archivist","storage":{"runDir":"`+runDir+`","logDir":"`+runDir+`"}}`)
	write(t, filepath.Join(leafDir, "@state"),
		`{"v":1,"seq":1,"ts":"2026-12-08T12:01:00Z","issue":"o/proj#14","run":"run-a","host":"h","step":"abandoned-1","agent":"archivist","instance":"`+instance+`","from":"abandoned","to":"abandoned","outcome":"completed","terminal":true,"evidence":["`+record+`"]}`)
	writePlain(t, record, "# Route archive record\nwork.abandoned.md body")
	writePlain(t, filepath.Join(issueDir(storage, "14"), "state", "archivist.md"),
		"===== 2026-12-08T11:00:00Z route=old step=abandoned-1 sha256=aaa =====\n# Stale section")
	leaf := openIssue(t, registryRoot, 14)
	lines, err := leaf.Log("history/"+instance+".md", 10)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "work.abandoned.md body") || strings.Contains(joined, "Stale section") {
		t.Fatalf("report = %v, want the step evidence, not the legacy file", lines)
	}
}

// A tool's input streams: the log shows the progress it recorded, and the
// completed row shows the outcome fields, so a long call is not blank.
func TestHistoryLogShowsToolProgressAndOutcome(t *testing.T) {
	_, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "21", "proj-00000021")
	runDir := filepath.Join(t.TempDir(), "run")
	logDir := filepath.Join(t.TempDir(), "logs")
	instance := "120000s000021Z-100-deliverer"
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T12:00:00Z","kind":"ready","issue":"o/proj#21","instance":"`+instance+`","agent":"deliverer","step":"pull-request-7","storage":{"runDir":"`+runDir+`","logDir":"`+logDir+`"}}`)
	writePlain(t, filepath.Join(logDir, "telemetry", "tools.jsonl"),
		`{"ts":"2026-12-08T12:05:00Z","instance":"`+instance+`","tool":"patch","phase":"input","callId":"c1","inputCharsSoFar":4482,"elapsedMs":93521}`+"\n"+
			`{"ts":"2026-12-08T12:06:00Z","instance":"`+instance+`","tool":"patch","phase":"end","callId":"c1","inputBytes":7284,"outputBytes":449,"status":"ok","durationMs":66}`)
	leaf := openIssue(t, registryRoot, 21)
	lines, err := leaf.Log("history/"+instance+".log", 10)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"phase=input callId=c1 chars=4482", "elapsed=1m33.521s", "status=ok", "duration=66ms", "in=7284B", "out=449B"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("log lacks %q:\n%s", want, joined)
		}
	}
}
