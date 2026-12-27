// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package registry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ayode-institute/eland/internal/view/records"
)

func writeControlCollection(t *testing.T, leaf *Leaf, rows ...string) {
	t.Helper()
	body := strings.Join(rows, "\n") + "\n" +
		`{"_metadata":{"fileVersion":"` + zeros() + `"}}` + "\n"
	if err := os.WriteFile(filepath.Join(leaf.Path, "@control"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func controlRow(instance, event, state string) string {
	return `{"v":1,"ts":"2026-12-27T02:00:00Z","issue":"o/proj#1","run":"run-1","host":"h","step":"s","instance":"` +
		instance + `","agent":"a","event":"` + event + `","state":"` + state + `","activeRequests":0}`
}

func TestLeafLatestControlSelectsNewestRowForInstance(t *testing.T) {
	leaf := &Leaf{Path: t.TempDir(), Rel: "proj/00/00/00/01/proj-00000001"}
	writeControlCollection(t, leaf,
		controlRow("i1", "running", "running"),
		controlRow("i2", "pause-requested", "pause-requested"),
		controlRow("i1", "pause-effective", "pause-effective"),
		controlRow("i2", "pause-effective", "pause-effective"),
		controlRow("i1", "running", "running"),
	)
	got, err := leaf.LatestControl("i2")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Instance != "i2" || got.State != records.ControlStatePauseEffective {
		t.Fatalf("i2 control = %+v, want its newest pause-effective row", got)
	}
	got, err = leaf.LatestControl("i1")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Instance != "i1" || got.State != records.ControlStateRunning {
		t.Fatalf("i1 control = %+v, want its newest running row", got)
	}
	missing, err := leaf.LatestControl("i3")
	if err != nil || missing != nil {
		t.Fatalf("i3 control = %+v, %v; want no row", missing, err)
	}
}

func TestLeafLatestControlMissingCollectionIsAbsent(t *testing.T) {
	leaf := &Leaf{Path: t.TempDir(), Rel: "proj/00/00/00/01/proj-00000001"}
	got, err := leaf.LatestControl("instance-1")
	if err != nil || got != nil {
		t.Fatalf("LatestControl = %+v, %v; want absent", got, err)
	}
}

func TestLeafLatestControlRefusesMalformedRows(t *testing.T) {
	leaf := &Leaf{Path: t.TempDir(), Rel: "proj/00/00/00/01/proj-00000001"}
	writeControlCollection(t, leaf, `{"v":1,"ts":"2026-12-27T02:00:00Z","instance":"i1","event":"running","state":"paused"}`)
	if _, err := leaf.LatestControl("i1"); err == nil {
		t.Fatal("an unknown control state must be refused, not guessed")
	}
}
