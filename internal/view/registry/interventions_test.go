// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package registry

import (
	"os"
	"path/filepath"
	"testing"
)

// TestInterventionsReadBothVocabularies pins the union: contract kind rows and
// Eland action rows are returned in file order, and the newest HELP row skips a
// newer lifecycle action.
func TestInterventionsReadBothVocabularies(t *testing.T) {
	dir := t.TempDir()
	leaf := &Leaf{Path: dir, Rel: "proj/00/00/00/01/proj-00000001"}
	write(t, filepath.Join(dir, "@interventions"),
		`{"v":1,"ts":"2026-12-08T00:00:01Z","kind":"nudge","source":"harness","outcome":"delivered"}`+"\n"+
			`{"v":1,"ts":"2026-12-08T00:00:02Z","action":"start-issued","source":"eland","outcome":"issued"}`+"\n"+
			`{"v":1,"ts":"2026-12-08T00:00:03Z","action":"wake-refused","source":"eland","reason":"no wake target"}`+"\n"+
			`{"v":1,"ts":"2026-12-08T00:00:04Z","action":"adopted","source":"eland","outcome":"adopted"}`)

	rows, recorded, err := leaf.Interventions()
	if err != nil || !recorded {
		t.Fatalf("Interventions: %v recorded=%v", err, recorded)
	}
	want := []string{"nudge", "start-issued", "wake-refused", "adopted"}
	if len(rows) != len(want) {
		t.Fatalf("rows = %d, want %d", len(rows), len(want))
	}
	for index, label := range want {
		if rows[index].Label() != label {
			t.Errorf("row %d = %q, want %q", index, rows[index].Label(), label)
		}
	}

	newest, recorded, err := leaf.LastIntervention()
	if err != nil || !recorded {
		t.Fatalf("LastIntervention: %v recorded=%v", err, recorded)
	}
	if newest == nil || newest.Label() != "wake-refused" {
		t.Fatalf("newest help row = %+v, want wake-refused", newest)
	}
	if !newest.Failed() {
		t.Fatal("wake-refused must read as a failed help attempt")
	}
}

// TestLastInterventionDistinguishesAbsentFromEmpty pins the two answers the
// decision depends on.
func TestLastInterventionDistinguishesAbsentFromEmpty(t *testing.T) {
	dir := t.TempDir()
	leaf := &Leaf{Path: dir, Rel: "proj/00/00/00/01/proj-00000001"}

	newest, recorded, err := leaf.LastIntervention()
	if err != nil || recorded || newest != nil {
		t.Fatalf("missing collection: %+v recorded=%v err=%v", newest, recorded, err)
	}

	if err := os.WriteFile(filepath.Join(dir, "@interventions"), []byte(`{"_metadata":{"fileVersion":"`+zeros()+`"}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	newest, recorded, err = leaf.LastIntervention()
	if err != nil || !recorded || newest != nil {
		t.Fatalf("empty collection: %+v recorded=%v err=%v", newest, recorded, err)
	}
}

// TestLastInterventionFindsHelpBehindLifecycleActions pins that a newer action
// row does not hide the help row the refusal must cite.
func TestLastInterventionFindsHelpBehindLifecycleActions(t *testing.T) {
	dir := t.TempDir()
	leaf := &Leaf{Path: dir, Rel: "proj/00/00/00/01/proj-00000001"}
	write(t, filepath.Join(dir, "@interventions"),
		`{"v":1,"ts":"2026-12-08T00:00:01Z","kind":"steer","source":"operator","outcome":"refused","reason":"no inbox"}`+"\n"+
			`{"v":1,"ts":"2026-12-08T00:00:02Z","action":"stop-issued","source":"eland","outcome":"issued"}`)

	newest, recorded, err := leaf.LastIntervention()
	if err != nil || !recorded {
		t.Fatalf("LastIntervention: %v recorded=%v", err, recorded)
	}
	if newest == nil || newest.Label() != "steer" || newest.Reason != "no inbox" {
		t.Fatalf("newest help row = %+v, want the refused steer", newest)
	}
}
