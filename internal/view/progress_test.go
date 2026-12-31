// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package view

import (
	"reflect"
	"testing"

	"github.com/ayode-institute/eland/internal/view/records"
)

func progressTestRoute() acceptedRoute {
	return acceptedRoute{
		Version: 2,
		Entry:   "triaging",
		Steps: map[string]acceptedRouteStep{
			"triaging":     {Agent: "agent-triage"},
			"planning":     {Agent: "agent-planning"},
			"implementing": {Agent: "agent-implementation"},
			"building":     {Agent: "agent-builder"},
			"merging":      {Agent: "agent-merge"},
			"closed":       {Agent: "agent-archivist"},
			"disposition":  {Agent: "agent-disposition"},
		},
		Edges: []string{
			"triaging->planning",
			"triaging->disposition",
			"planning->implementing",
			"implementing->building",
			"building->merging",
			"merging->closed",
			"disposition->closed",
		},
		Terminal: []string{"closed"},
	}
}

func TestRouteAgentOrderIsSerialAndUnique(t *testing.T) {
	order := routeAgentOrder(progressTestRoute())
	want := []string{
		"agent-triage", "agent-planning", "agent-implementation",
		"agent-builder", "agent-merge", "agent-archivist", "agent-disposition",
	}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("agent order = %q, want %q", order, want)
	}
}

func TestRouteProgressMarksVisitedAndRegressionCurrent(t *testing.T) {
	history := []records.RouteState{
		{Common: records.Common{Run: "run-1"}, From: "triaging", To: "planning"},
		{Common: records.Common{Run: "run-1"}, From: "planning", To: "implementing"},
		{Common: records.Common{Run: "run-1"}, From: "building", To: "implementing"},
		{Common: records.Common{Run: "other"}, From: "merging", To: "closed"},
	}
	got := routeProgressStatuses(progressTestRoute(), history, "run-1", "implementing", true)
	want := []string{
		progressVisited, progressVisited, progressCurrentRunning,
		progressVisited, progressFuture, progressFuture, progressFuture,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("statuses = %q, want %q", got, want)
	}
	stopped := routeProgressStatuses(progressTestRoute(), history, "run-1", "implementing", false)
	if stopped[2] != progressCurrentNotRunning {
		t.Fatalf("stopped current status = %q", stopped[2])
	}
}

func TestRouteProgressCountsExecutionsForEachStep(t *testing.T) {
	history := []records.RouteState{
		{Common: records.Common{Run: "run-1"}, From: "triaging", To: "planning"},
		{Common: records.Common{Run: "run-1"}, From: "planning", To: "implementing"},
		{Common: records.Common{Run: "run-1"}, From: "implementing", To: "building"},
		{Common: records.Common{Run: "run-1"}, From: "building", To: "implementing"},
		{Common: records.Common{Run: "other"}, From: "merging", To: "closed"},
	}
	_, counts, agents := routeProgressMetrics(progressTestRoute(), history, "run-1", "implementing", true)
	want := []int{1, 1, 2, 1, 0, 0, 0}
	if !reflect.DeepEqual(counts, want) {
		t.Fatalf("execution counts = %v, want %v", counts, want)
	}
	wantAgents := routeAgentOrder(progressTestRoute())
	if !reflect.DeepEqual(agents, wantAgents) {
		t.Fatalf("progress agents = %v, want %v", agents, wantAgents)
	}
	_, stoppedCounts, _ := routeProgressMetrics(progressTestRoute(), history, "run-1", "implementing", false)
	wantStopped := []int{1, 1, 1, 1, 0, 0, 0}
	if !reflect.DeepEqual(stoppedCounts, wantStopped) {
		t.Fatalf("stopped execution counts = %v, want %v", stoppedCounts, wantStopped)
	}
	if statuses, executions, agents := routeProgressMetrics(acceptedRoute{}, history, "run-1", "", true); statuses != nil || executions != nil || agents != nil {
		t.Fatalf("empty route metrics = %q, %v, %q, want nil", statuses, executions, agents)
	}
}
