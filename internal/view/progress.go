// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package view

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/eland/internal/view/registry"
	"github.com/ayode-institute/eland/internal/view/render"
)

const (
	progressCurrentRunning    = "current-running"
	progressCurrentNotRunning = "current-not-running"
	progressVisited           = "visited"
	progressFuture            = "future"
)

// routeProgressStatuses returns one status per unique agent on the accepted
// route, ordered along the canonical delivery path and then any remaining
// branch-only agents. The current agent is marked running or not running, any
// other visited agent is visited, and the rest are future.
func routeProgressStatuses(route acceptedRoute, history []records.RouteState, currentRun, currentState string, running bool) []string {
	order := routeAgentOrder(route)
	if len(order) == 0 {
		return nil
	}
	stepAgent := make(map[string]string, len(route.Steps))
	for state, step := range route.Steps {
		stepAgent[state] = step.Agent
	}
	visited := map[string]bool{}
	for _, row := range history {
		if currentRun != "" && row.Run != currentRun {
			continue
		}
		if owner := stepAgent[row.From]; owner != "" {
			visited[owner] = true
		}
	}
	currentAgent := stepAgent[currentState]
	if currentAgent != "" {
		visited[currentAgent] = true
	}
	statuses := make([]string, len(order))
	for index, agent := range order {
		switch {
		case agent == currentAgent:
			if running {
				statuses[index] = progressCurrentRunning
			} else {
				statuses[index] = progressCurrentNotRunning
			}
		case visited[agent]:
			statuses[index] = progressVisited
		default:
			statuses[index] = progressFuture
		}
	}
	return statuses
}

// routeAgentOrder produces the serial list of unique agents from the accepted
// route: the canonical simple path from entry to a terminal state first, then
// any remaining agents from the route graph in deterministic order.
func routeAgentOrder(route acceptedRoute) []string {
	stepAgent := make(map[string]string, len(route.Steps))
	for state, step := range route.Steps {
		stepAgent[state] = step.Agent
	}
	adjacency := map[string][]string{}
	for _, raw := range route.Edges {
		if edge, ok := parseRouteEdge(raw); ok {
			adjacency[edge.From] = append(adjacency[edge.From], edge.To)
		}
	}
	terminals := map[string]bool{}
	for _, state := range route.Terminal {
		terminals[state] = true
	}
	var path []string
	seenState := map[string]bool{}
	var findPath func(state string) bool
	findPath = func(state string) bool {
		if seenState[state] {
			return false
		}
		seenState[state] = true
		path = append(path, state)
		if terminals[state] {
			return true
		}
		for _, next := range adjacency[state] {
			if findPath(next) {
				return true
			}
		}
		path = path[:len(path)-1]
		delete(seenState, state)
		return false
	}
	if route.Entry != "" {
		findPath(route.Entry)
	}
	order := []string{}
	seenAgent := map[string]bool{}
	addAgent := func(agent string) {
		if agent == "" || seenAgent[agent] {
			return
		}
		seenAgent[agent] = true
		order = append(order, agent)
	}
	for _, state := range path {
		addAgent(stepAgent[state])
	}
	// Walk the whole route from the entry for branch-only agents, then any
	// remaining states in sorted order so the order is deterministic.
	seenAll := map[string]bool{route.Entry: true}
	queue := []string{}
	if route.Entry != "" {
		queue = append(queue, route.Entry)
	}
	for len(queue) > 0 {
		state := queue[0]
		queue = queue[1:]
		addAgent(stepAgent[state])
		for _, next := range adjacency[state] {
			if !seenAll[next] {
				seenAll[next] = true
				queue = append(queue, next)
			}
		}
	}
	remainingAgents := []string{}
	remainingSeen := map[string]bool{}
	for _, agent := range stepAgent {
		if agent == "" || seenAgent[agent] || remainingSeen[agent] {
			continue
		}
		remainingSeen[agent] = true
		remainingAgents = append(remainingAgents, agent)
	}
	sort.Strings(remainingAgents)
	for _, agent := range remainingAgents {
		addAgent(agent)
	}
	return order
}

// routeProgress computes the live-row route progress bar statuses for one leaf
// and instance. It is empty when no accepted route can be read.
func routeProgress(leaf *registry.Leaf, instance render.Instance) []string {
	if leaf == nil {
		return nil
	}
	issueDir, ok := leaf.DerivedIssueDir()
	if !ok {
		return nil
	}
	states, _, stateErr := leaf.RouteStates(0)
	if stateErr != nil {
		return nil
	}
	workflow := instance.Workflow
	running := workflow != nil && workflow.Status == records.StatusRunning && instance.Verdict == "working"
	currentRun, currentState := "", ""
	if workflow != nil {
		currentRun, currentState = workflow.Run, workflow.State
	}
	if currentRun == "" && len(states) > 0 {
		currentRun = states[0].Run
		if currentState == "" {
			currentState = states[0].To
		}
	}
	runDir := newestRunDir(issueDir)
	if currentRun != "" {
		runDir = filepath.Join(issueDir, "logs", currentRun)
	}
	if strings.TrimSpace(runDir) == "" {
		return nil
	}
	route, err := readAcceptedRoute(runDir)
	if err != nil {
		return nil
	}
	return routeProgressStatuses(route, states, currentRun, currentState, running)
}
