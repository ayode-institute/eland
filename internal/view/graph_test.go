// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package view

import (
	"strings"
	"testing"

	"github.com/ayode-institute/eland/internal/view/textwidth"
)

func diagramTestLabels(order []string) map[string]string {
	labels := make(map[string]string, len(order))
	for _, node := range order {
		labels[node] = "⬜ " + node + " x 0"
	}
	return labels
}

func TestRouteDiagramCentersHorizontally(t *testing.T) {
	order := []string{"agent-a", "agent-b", "agent-c"}
	edges := []agentEdge{{From: "agent-a", To: "agent-b"}, {From: "agent-b", To: "agent-c"}}
	labels := diagramTestLabels(order)
	offsetAt := func(width int) (int, int) {
		t.Helper()
		rows, ok := drawRouteDiagram(order, labels, edges, "agent-a", width)
		if !ok {
			t.Fatalf("diagram failed at width %d", width)
		}
		offset := -1
		rightEdge := 0
		for _, row := range rows {
			if rowWidth := textwidth.DisplayWidth(row); rowWidth > rightEdge {
				rightEdge = rowWidth
			}
			if offset < 0 && strings.Contains(row, "┌") {
				offset = len(row) - len(strings.TrimLeft(row, " "))
			}
		}
		if offset < 0 {
			t.Fatal("diagram has no box row")
		}
		if rightMargin := width - rightEdge; rightMargin != offset && rightMargin != offset+1 {
			t.Fatalf("width %d: left margin %d, right margin %d, not centred", width, offset, rightMargin)
		}
		return offset, rightEdge - offset
	}
	narrowOffset, narrowWidth := offsetAt(60)
	wideOffset, wideWidth := offsetAt(72)
	if narrowWidth != wideWidth {
		t.Fatalf("diagram width changed with pane width: %d vs %d", narrowWidth, wideWidth)
	}
	if wideOffset-narrowOffset != 6 {
		t.Fatalf("centring offset 60→72 = %d→%d, want +6", narrowOffset, wideOffset)
	}
	if narrowOffset != (60-narrowWidth)/2 {
		t.Fatalf("offset = %d, want (%d-%d)/2", narrowOffset, 60, narrowWidth)
	}
}

func TestRouteDiagramAddsDirectionArrowsAlongEdges(t *testing.T) {
	order := []string{"agent-a", "agent-b", "agent-c"}
	edges := []agentEdge{
		{From: "agent-a", To: "agent-b"},
		{From: "agent-b", To: "agent-c"},
		{From: "agent-c", To: "agent-a"},
	}
	rows, ok := drawRouteDiagram(order, diagramTestLabels(order), edges, "agent-a", 60)
	if !ok {
		t.Fatal("diagram failed")
	}
	joined := strings.Join(rows, "\n")
	if !strings.Contains(joined, "▲") {
		t.Fatalf("diagram lacks an upward flow arrow along the regression edge:\n%s", joined)
	}
	if strings.Count(joined, "▼") < 4 {
		t.Fatalf("diagram has %d downward arrows, want target arrows plus intermediate rail arrow:\n%s", strings.Count(joined, "▼"), joined)
	}
}
