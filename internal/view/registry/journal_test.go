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

// A tool log line names a call; its arguments are in the raw journal. The entry
// reports the call's input, permission and outcome, and not another call's.
func TestJournalEntryReadsTheCallsRecords(t *testing.T) {
	_, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "22", "proj-00000022")
	runDir := filepath.Join(t.TempDir(), "run")
	instance := "120000s000022Z-100-deliverer"
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T12:00:00Z","kind":"ready","issue":"o/proj#22",`+
			`"instance":"`+instance+`","agent":"deliverer","step":"pull-request-1",`+
			`"storage":{"runDir":"`+runDir+`"}}`+"\n"+
			`{"v":1,"ts":"2026-12-08T12:09:33Z","kind":"stop","reason":"shutdown","wallMs":573000}`)
	journal := filepath.Join(runDir, "steps", "pull-request-1", "klipspringer", "raw",
		"host", "20261208", instance, "journal", "s000.jsonl")
	writePlain(t, journal,
		`{"kind":"tool.execute.before","data":{"id":"call-1","tool":"read","observedAt":"2026-12-08T12:05:00Z","input":{"limit":30,"path":"/tmp/report.md"}}}`+"\n"+
			`{"kind":"permission.evaluate","data":{"action":"read","effect":"allow","resources":["/tmp"],"source":{"id":"call-1"}}}`+"\n"+
			`{"kind":"tool.execute.after","data":{"id":"call-1","tool":"read","status":"completed","result":{"content":[{"text":"the report"},{"text":"second part"}],"metadata":{"truncated":false}}}}`+"\n"+
			`{"kind":"tool.execute.before","data":{"id":"call-2","tool":"shell","input":{"command":"elsewhere"}}}`)

	leaf := openIssue(t, registryRoot, 22)
	lines, err := leaf.JournalEntry(instance, "call-1")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{
		"tool: read", "status: completed", "at: 2026-12-08T12:05:00Z",
		"permission: read: allow /tmp", "input:", `"path": "/tmp/report.md"`,
		"result:", "the report", "second part",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("journal entry lacks %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "elsewhere") {
		t.Fatalf("another call's input leaked in:\n%s", joined)
	}
}

// A call whose input streamed but never executed is still in the session stream;
// the entry reports the input it received instead of nothing.
func TestJournalEntryFallsBackToTheSessionStream(t *testing.T) {
	_, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "23", "proj-00000023")
	runDir := filepath.Join(t.TempDir(), "run")
	instance := "120000s000023Z-100-deliverer"
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T12:00:00Z","kind":"ready","issue":"o/proj#23",`+
			`"instance":"`+instance+`","agent":"deliverer","step":"pull-request-2",`+
			`"storage":{"runDir":"`+runDir+`"}}`)
	journal := filepath.Join(runDir, "steps", "pull-request-2", "klipspringer", "raw",
		"host", "20261208", instance, "journal", "s000.jsonl")
	writePlain(t, journal,
		`{"kind":"live.event","data":{"sse":"\ndata: {\"type\":\"session.tool.input.started\",\"data\":{\"id\":\"call-1\",\"name\":\"patch\"}}"}}`+"\n"+
			`{"kind":"live.event","data":{"sse":"\ndata: {\"type\":\"session.tool.input.ended\",\"data\":{\"id\":\"call-1\",\"text\":\"{\\\"file\\\":\\\"a.txt\\\",\\\"patch\\\":\\\"+one\\\"}\"}}"}}`)

	leaf := openIssue(t, registryRoot, 23)
	lines, err := leaf.JournalEntry(instance, "call-1")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"tool: patch", "input:", `"file": "a.txt"`, `"+one"`} {
		if !strings.Contains(joined, want) {
			t.Fatalf("streaming entry lacks %q:\n%s", want, joined)
		}
	}
}

// A call the journal never mentioned has no entry, which is not an error.
func TestJournalEntryIsEmptyWhenNotRecorded(t *testing.T) {
	_, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "24", "proj-00000024")
	runDir := filepath.Join(t.TempDir(), "run")
	instance := "120000s000024Z-100-deliverer"
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T12:00:00Z","kind":"ready","issue":"o/proj#24",`+
			`"instance":"`+instance+`","agent":"deliverer","step":"fixing-1",`+
			`"storage":{"runDir":"`+runDir+`"}}`)
	leaf := openIssue(t, registryRoot, 24)
	lines, err := leaf.JournalEntry(instance, "call-missing")
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 0 {
		t.Fatalf("entry = %q, want no entry", lines)
	}
}

// A tool sometimes takes a JSON document as a string argument. The entry lays
// that document out as JSON rather than leaving it escaped on one line.
func TestJournalEntryExpandsEmbeddedJSON(t *testing.T) {
	_, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "25", "proj-00000025")
	runDir := filepath.Join(t.TempDir(), "run")
	instance := "120000s000025Z-100-deliverer"
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T12:00:00Z","kind":"ready","issue":"o/proj#25",`+
			`"instance":"`+instance+`","agent":"deliverer","step":"fixing-1",`+
			`"storage":{"runDir":"`+runDir+`"}}`)
	journal := filepath.Join(runDir, "steps", "fixing-1", "klipspringer", "raw",
		"host", "20261208", instance, "journal", "s000.jsonl")
	writePlain(t, journal,
		`{"kind":"tool.execute.before","data":{"id":"call-1","tool":"write","input":{"content":"{\"nested\":{\"answer\":42}}","path":"/tmp/verdict.json"}}}`)

	leaf := openIssue(t, registryRoot, 25)
	lines, err := leaf.JournalEntry(instance, "call-1")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"\"content\": {", "\"nested\": {", "\"answer\": 42", "\"path\": \"/tmp/verdict.json\""} {
		if !strings.Contains(joined, want) {
			t.Fatalf("entry does not lay out the embedded JSON (%q):\n%s", want, joined)
		}
	}
	if strings.Contains(joined, `\"nested\"`) {
		t.Fatalf("the embedded JSON is still escaped:\n%s", joined)
	}
}
