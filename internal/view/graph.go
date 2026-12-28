// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package view

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/eland/internal/view/registry"
	"github.com/ayode-institute/eland/internal/view/render"
	"github.com/ayode-institute/eland/internal/view/textwidth"
	"github.com/ayode-institute/eland/internal/view/tui"
)

// acceptedRoute is the part of a run's accepted route the owning-agent graphic
// reads: the entry, each state's owning agent, the edges between states and the
// terminal states.
type acceptedRoute struct {
	Version  int                          `json:"version"`
	Entry    string                       `json:"entry"`
	Steps    map[string]acceptedRouteStep `json:"steps"`
	Edges    []string                     `json:"edges"`
	Terminal []string                     `json:"terminal"`
}

type acceptedRouteStep struct {
	Agent string `json:"agent"`
}

type routeEdge struct {
	From string
	To   string
}

// readAcceptedRoute reads and validates one run's accepted route. A malformed
// route is refused with its reason rather than rendered as a partial graph.
func readAcceptedRoute(runDir string) (acceptedRoute, error) {
	path := filepath.Join(runDir, "route.accepted.json")
	body, err := os.ReadFile(path)
	if err != nil {
		return acceptedRoute{}, fmt.Errorf("cannot read %s: %v", path, err)
	}
	var route acceptedRoute
	if err := json.Unmarshal(body, &route); err != nil {
		return acceptedRoute{}, fmt.Errorf("decode %s: %v", path, err)
	}
	if route.Version != 2 {
		return acceptedRoute{}, fmt.Errorf("%s declares version %d, want 2", path, route.Version)
	}
	if len(route.Steps) == 0 {
		return acceptedRoute{}, fmt.Errorf("%s declares no steps", path)
	}
	if strings.TrimSpace(route.Entry) == "" {
		return acceptedRoute{}, fmt.Errorf("%s declares no entry state", path)
	}
	if _, ok := route.Steps[route.Entry]; !ok {
		return acceptedRoute{}, fmt.Errorf("%s entry %q is not a declared step", path, route.Entry)
	}
	states := make([]string, 0, len(route.Steps))
	for state := range route.Steps {
		states = append(states, state)
	}
	sort.Strings(states)
	for _, state := range states {
		if strings.TrimSpace(state) == "" {
			return acceptedRoute{}, fmt.Errorf("%s declares a step with an empty name", path)
		}
		if strings.TrimSpace(route.Steps[state].Agent) == "" {
			return acceptedRoute{}, fmt.Errorf("%s step %q declares no owning agent", path, state)
		}
	}
	for _, raw := range route.Edges {
		edge, ok := parseRouteEdge(raw)
		if !ok {
			return acceptedRoute{}, fmt.Errorf("%s edge %q is not in from->to form", path, raw)
		}
		if _, ok := route.Steps[edge.From]; !ok {
			return acceptedRoute{}, fmt.Errorf("%s edge %q names undeclared state %q", path, raw, edge.From)
		}
		if _, ok := route.Steps[edge.To]; !ok {
			return acceptedRoute{}, fmt.Errorf("%s edge %q names undeclared state %q", path, raw, edge.To)
		}
	}
	for _, state := range route.Terminal {
		if _, ok := route.Steps[state]; !ok {
			return acceptedRoute{}, fmt.Errorf("%s terminal state %q is not a declared step", path, state)
		}
	}
	return route, nil
}

func parseRouteEdge(raw string) (routeEdge, bool) {
	parts := strings.Split(raw, "->")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return routeEdge{}, false
	}
	return routeEdge{From: parts[0], To: parts[1]}, true
}

// routeVisitStats is one owning agent's recorded work in the current run.
type routeVisitStats struct {
	// visits counts completed or stopped visits plus the active visit, when one
	// is running.
	visits int
	// duration is the cumulative wall time: recorded visit durations plus the
	// active visit's elapsed time at the redraw instant.
	duration time.Duration
	// activeElapsed is the current visit's elapsed time at the redraw instant.
	activeElapsed time.Duration
	// latest is the most recent recorded visit's duration, or the active visit's
	// elapsed time when active. latestSeq/latestTS/latestIndex order the recorded
	// rows so "most recent" does not depend on input order.
	latest      time.Duration
	latestSet   bool
	latestSeq   uint64
	latestTS    string
	latestIndex int
	// recorded counts visits represented by @state rows; missing is how many of
	// those rows omitted a usable durationMs.
	recorded int
	missing  int
	// active marks a currently running visit that is not yet in @state.
	active        bool
	activeMissing bool
}

// laterRecordedVisit reports whether row at index is more recent than the visit
// stats currently remembered. A recorded seq is the strongest order; a parsed
// timestamp breaks ties and covers fixtures without seq; input order is the
// final fallback.
func laterRecordedVisit(row records.RouteState, index int, stats *routeVisitStats) bool {
	if !stats.latestSet {
		return true
	}
	if row.Seq != stats.latestSeq {
		return row.Seq > stats.latestSeq
	}
	if left, leftErr := time.Parse(time.RFC3339Nano, row.Timestamp()); leftErr == nil {
		if right, rightErr := time.Parse(time.RFC3339Nano, stats.latestTS); rightErr == nil && !left.Equal(right) {
			return left.After(right)
		}
	}
	return index > stats.latestIndex
}

// routeGraphInput is everything the graphic reads for one redraw. The active
// visit's start and the redraw instant are separate inputs so a live frame can
// tick without inventing a start time when the workflow timestamp is absent.
type routeGraphInput struct {
	route          acceptedRoute
	history        []records.RouteState
	currentRun     string
	currentState   string
	running        bool
	activeStart    time.Time
	activeStartErr string
	historyErr     string
	width          int
	now            time.Time
}

// routeGraph renders the selected job's route as an owning-agent diagram. Each
// node is an owning agent role, marked 🟩 when it owns the current state of an
// actively running task, 🟨 when it owns the current state of a task that is not
// running, 🟦 when it owns a state the current run has visited, and ⬜ otherwise.
// Each agent label carries the current run's visit count as `x N.` and, when all
// visit durations are known, the current (most recent) visit's elapsed time over
// the cumulative wall time; an actively running visit's current time ticks live.
// Edges are the accepted
// route's state transitions collapsed to the agents that own them; the start
// marker enters the entry state's agent and terminal states point to a [*]
// terminal node. When the available width cannot hold the boxed diagram, it
// falls back to the compact adjacency list rather than wrapping box art.
func routeGraph(input routeGraphInput) []tui.AnalysisLine {
	route := input.route
	history := input.history
	currentRun, currentState := input.currentRun, input.currentState
	running, historyErr, width := input.running, input.historyErr, input.width
	stepAgent := make(map[string]string, len(route.Steps))
	for state, step := range route.Steps {
		stepAgent[state] = step.Agent
	}
	stateEdges := make([]routeEdge, 0, len(route.Edges))
	for _, raw := range route.Edges {
		if edge, ok := parseRouteEdge(raw); ok {
			stateEdges = append(stateEdges, edge)
		}
	}
	// Collapse state edges to owning-agent edges, preserving the route's order.
	agentEdges := []agentEdge{}
	edgeSeen := map[string]bool{}
	addEdge := func(from, to string) {
		if from == "" || to == "" {
			return
		}
		key := from + "\x00" + to
		if edgeSeen[key] {
			return
		}
		edgeSeen[key] = true
		agentEdges = append(agentEdges, agentEdge{From: from, To: to})
	}
	for _, edge := range stateEdges {
		addEdge(stepAgent[edge.From], stepAgent[edge.To])
	}
	// Order agents by walking the route from its entry, then any remaining agents
	// in sorted order so the graphic is deterministic.
	order := []string{}
	seenAgent, seenState := map[string]bool{}, map[string]bool{route.Entry: true}
	adjacent := map[string][]string{}
	for _, edge := range stateEdges {
		adjacent[edge.From] = append(adjacent[edge.From], edge.To)
	}
	queue := []string{route.Entry}
	for len(queue) > 0 {
		state := queue[0]
		queue = queue[1:]
		if agent := stepAgent[state]; agent != "" && !seenAgent[agent] {
			seenAgent[agent] = true
			order = append(order, agent)
		}
		for _, next := range adjacent[state] {
			if !seenState[next] {
				seenState[next] = true
				queue = append(queue, next)
			}
		}
	}
	remaining := []string{}
	remainingSeen := map[string]bool{}
	for _, agent := range stepAgent {
		if seenAgent[agent] || remainingSeen[agent] {
			continue
		}
		remainingSeen[agent] = true
		remaining = append(remaining, agent)
	}
	sort.Strings(remaining)
	for _, agent := range remaining {
		seenAgent[agent] = true
		order = append(order, agent)
	}

	stats := map[string]*routeVisitStats{}
	statFor := func(agent string) *routeVisitStats {
		if agent == "" {
			return nil
		}
		if stats[agent] == nil {
			stats[agent] = &routeVisitStats{}
		}
		return stats[agent]
	}
	historyUnreadable := strings.TrimSpace(historyErr) != ""
	terminalVisited := false
	if !historyUnreadable {
		for index, row := range history {
			if currentRun != "" && row.Run != currentRun {
				continue
			}
			for _, state := range route.Terminal {
				if row.From == state || row.To == state {
					terminalVisited = true
				}
			}
			owner := stepAgent[row.From]
			if owner == "" {
				continue
			}
			visit := statFor(owner)
			visit.visits++
			visit.recorded++
			duration := time.Duration(row.DurationMs) * time.Millisecond
			if row.DurationMs > 0 {
				visit.duration += duration
			} else {
				visit.missing++
			}
			if laterRecordedVisit(row, index, visit) {
				visit.latest = duration
				visit.latestSet = true
				visit.latestSeq = row.Seq
				visit.latestTS = row.Timestamp()
				visit.latestIndex = index
			}
		}
	}
	currentTerminal := false
	for _, state := range route.Terminal {
		if state == currentState {
			currentTerminal = true
			terminalVisited = true
			break
		}
	}
	if running && !historyUnreadable {
		if owner := stepAgent[currentState]; owner != "" {
			visit := statFor(owner)
			visit.visits++
			visit.active = true
			if input.activeStartErr != "" || input.activeStart.IsZero() {
				visit.activeMissing = true
			} else {
				elapsed := input.now.Sub(input.activeStart)
				if elapsed < 0 {
					elapsed = 0
				}
				visit.activeElapsed = elapsed
				visit.duration += elapsed
			}
		}
	}
	visited := map[string]bool{}
	for agent, visit := range stats {
		if visit.visits > 0 {
			visited[agent] = true
		}
	}
	current := ""
	if !currentTerminal {
		current = stepAgent[currentState]
	}
	if owner := stepAgent[currentState]; owner != "" {
		visited[owner] = true
	}
	currentMarker := "🟨"
	if running {
		currentMarker = "🟩"
	}
	marker := func(agent string) string {
		switch {
		case agent == current:
			return currentMarker
		case visited[agent]:
			return "🟦"
		default:
			return "⬜"
		}
	}
	terminalMarker := "⬜"
	switch {
	case currentTerminal:
		terminalMarker = currentMarker
	case terminalVisited:
		terminalMarker = "🟦"
	}

	labels := make(map[string]string, len(order)+1)
	for _, agent := range order {
		label := marker(agent) + " " + agent
		if historyUnreadable {
			label += " x ?"
		} else if visit := stats[agent]; visit == nil || visit.visits == 0 {
			label += " x 0"
		} else {
			label += fmt.Sprintf(" x %d.", visit.visits)
			switch {
			case visit.missing > 0 || visit.activeMissing:
				label += " wall time unavailable"
			default:
				current := visit.latest
				if visit.active {
					current = visit.activeElapsed
				}
				label += " " + formatWallDuration(current) + " / " + formatWallDuration(visit.duration)
			}
		}
		labels[agent] = label
	}
	terminal := ""
	terminalStates := map[string][]string{}
	if len(route.Terminal) > 0 {
		terminal = routeTerminalNode
		label := "[*] terminal"
		switch {
		case len(route.Terminal) == 1:
			label = "[*] " + route.Terminal[0]
		case currentTerminal:
			label = "[*] " + currentState
		}
		// The terminal sink keeps its [*] notation and does not carry an agent's
		// visit count; the owning agent's box carries the closed visit.
		labels[terminal] = terminalMarker + " " + label
		for _, state := range route.Terminal {
			owner := stepAgent[state]
			if owner == "" {
				continue
			}
			terminalStates[owner] = append(terminalStates[owner], state)
			addEdge(owner, terminal)
		}
		order = append(order, terminal)
	}

	lines := []tui.AnalysisLine{
		plain("ROUTE GRAPH"),
		plain("🟩 current running · 🟨 current not running · 🟦 visited · ⬜ future"),
	}
	if historyErr != "" {
		lines = append(lines, adverse("history   unreadable: "+historyErr))
	} else {
		for _, agent := range order {
			visit := stats[agent]
			if visit == nil {
				continue
			}
			if visit.missing > 0 {
				lines = append(lines, adverse(fmt.Sprintf("duration  unavailable: %s: %d of %d recorded visit(s) record no durationMs", agent, visit.missing, visit.recorded)))
			}
			if visit.activeMissing {
				reason := input.activeStartErr
				if reason == "" {
					reason = "active visit start is not recorded"
				}
				lines = append(lines, adverse(fmt.Sprintf("duration  unavailable: %s: active visit start: %s", agent, reason)))
			}
		}
	}
	switch {
	case strings.TrimSpace(currentState) == "":
		lines = append(lines, plain("current   not recorded"))
	case currentTerminal:
		owner := stepAgent[currentState]
		if owner == "" {
			lines = append(lines, plain(fmt.Sprintf("current   %s · terminal", currentState)))
		} else {
			lines = append(lines, plain(fmt.Sprintf("current   %s · %s · terminal", currentState, owner)))
		}
	case current == "":
		lines = append(lines, adverse(fmt.Sprintf("current   %s · not declared by the accepted route", currentState)))
	default:
		lines = append(lines, plain(fmt.Sprintf("current   %s · %s", currentState, current)))
	}
	entry := stepAgent[route.Entry]
	if rows, ok := drawRouteDiagram(order, labels, agentEdges, entry, width); ok {
		for _, row := range rows {
			lines = append(lines, plain(row))
		}
		return lines
	}
	// Too narrow for boxes and routed connectors: keep the compact adjacency
	// list rather than wrapping box art.
	lines = append(lines, plain("[*] → "+labels[entry]))
	for _, agent := range order {
		if agent == terminal {
			continue
		}
		targets := []string{}
		for _, edge := range agentEdges {
			if edge.From == agent && edge.To != terminal {
				targets = append(targets, edge.To)
			}
		}
		if terms := terminalStates[agent]; len(terms) > 0 {
			targets = append(targets, terminalMarker+" [*] ("+strings.Join(terms, ", ")+")")
		}
		line := labels[agent]
		if len(targets) > 0 {
			line += " → " + strings.Join(targets, ", ")
		}
		lines = append(lines, plain(line))
	}
	return lines
}

// formatWallDuration renders a cumulative visit wall time with seconds always
// shown and hours/minutes when non-zero (for example 2h 3m 12s or 1m 5s).
func formatWallDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int64(d / time.Second)
	hours := total / 3600
	minutes := (total % 3600) / 60
	seconds := total % 60
	switch {
	case hours > 0:
		return fmt.Sprintf("%dh %dm %ds", hours, minutes, seconds)
	case minutes > 0:
		return fmt.Sprintf("%dm %ds", minutes, seconds)
	default:
		return fmt.Sprintf("%ds", seconds)
	}
}

const routeTerminalNode = "\x00terminal"

type agentEdge struct {
	From string
	To   string
}

// graphCanvas is a fixed-width terminal canvas. Line connectors live in a bit
// mask and are rendered with box-drawing glyphs, so overlapping paths join or
// cross instead of overwriting each other. A wide glyph stores an empty cell
// after it so joining the row keeps the visual column count exact.
type graphCanvas struct {
	width  int
	height int
	cells  [][]string
	bits   [][]uint8
}

const (
	graphUp uint8 = 1 << iota
	graphDown
	graphLeft
	graphRight
)

func newGraphCanvas(width, height int) *graphCanvas {
	cells := make([][]string, height)
	bits := make([][]uint8, height)
	for row := range cells {
		cells[row] = make([]string, width)
		for col := range cells[row] {
			cells[row][col] = " "
		}
		bits[row] = make([]uint8, width)
	}
	return &graphCanvas{width: width, height: height, cells: cells, bits: bits}
}

func (c *graphCanvas) put(row, col int, text string) {
	if row < 0 || row >= c.height {
		return
	}
	for _, character := range text {
		width := textwidth.DisplayWidth(string(character))
		if width < 1 {
			width = 1
		}
		if col >= 0 && col < c.width {
			c.cells[row][col] = string(character)
			if width == 2 && col+1 < c.width {
				c.cells[row][col+1] = ""
			}
		}
		col += width
		if col >= c.width {
			return
		}
	}
}

func (c *graphCanvas) add(row, col int, bit uint8) {
	if row >= 0 && row < c.height && col >= 0 && col < c.width {
		c.bits[row][col] |= bit
	}
}

func (c *graphCanvas) hsegment(row, a, b int) {
	if a > b {
		a, b = b, a
	}
	for col := a; col < b; col++ {
		c.add(row, col, graphRight)
		c.add(row, col+1, graphLeft)
	}
}

func (c *graphCanvas) vsegment(col, a, b int) {
	if a > b {
		a, b = b, a
	}
	for row := a; row < b; row++ {
		c.add(row, col, graphDown)
		c.add(row+1, col, graphUp)
	}
}

func graphLineGlyph(bits uint8) string {
	switch bits {
	case graphUp, graphDown, graphUp | graphDown:
		return "│"
	case graphLeft, graphRight, graphLeft | graphRight:
		return "─"
	case graphUp | graphRight:
		return "└"
	case graphUp | graphLeft:
		return "┘"
	case graphDown | graphRight:
		return "┌"
	case graphDown | graphLeft:
		return "┐"
	case graphUp | graphDown | graphRight:
		return "├"
	case graphUp | graphDown | graphLeft:
		return "┤"
	case graphUp | graphLeft | graphRight:
		return "┴"
	case graphDown | graphLeft | graphRight:
		return "┬"
	case graphUp | graphDown | graphLeft | graphRight:
		return "┼"
	}
	return "·"
}

func (c *graphCanvas) rows() []string {
	rows := make([]string, c.height)
	for row := 0; row < c.height; row++ {
		var builder strings.Builder
		for col := 0; col < c.width; col++ {
			if bits := c.bits[row][col]; bits != 0 && c.cells[row][col] == " " {
				c.cells[row][col] = graphLineGlyph(bits)
			}
			if c.cells[row][col] == "" {
				continue
			}
			builder.WriteString(c.cells[row][col])
		}
		rows[row] = strings.TrimRight(builder.String(), " ")
	}
	return rows
}

// drawRouteDiagram lays the owning agents out vertically as boxes and routes
// each source agent's outgoing edges through one rail in the right margin. The
// rule is a schematic: boxes are nodes, ▼ enters a node, and the rails are the
// directed edges, with one rail per owning agent. Direction arrows repeat along
// each rail over intermediate nodes, and the whole diagram is centred in the
// available width.
func drawRouteDiagram(order []string, labels map[string]string, edges []agentEdge, entry string, width int) ([]string, bool) {
	if width < 1 || len(order) == 0 || entry == "" {
		return nil, false
	}
	boxWidth := 0
	for _, node := range order {
		if nodeWidth := textwidth.DisplayWidth(labels[node]); nodeWidth > boxWidth {
			boxWidth = nodeWidth
		}
	}
	boxWidth += 2
	railStart := boxWidth + 1
	outgoing := map[string][]agentEdge{}
	sources := []string{}
	for _, node := range order {
		for _, edge := range edges {
			if edge.From != node {
				continue
			}
			if len(outgoing[node]) == 0 {
				sources = append(sources, node)
			}
			outgoing[node] = append(outgoing[node], edge)
		}
	}
	available := width - railStart
	if boxWidth+2 > width || available < len(sources) || len(sources) == 0 {
		return nil, false
	}
	step := 1
	if len(sources) > 1 {
		if step = (available - 1) / (len(sources) - 1); step > 3 {
			step = 3
		}
		if step < 1 {
			step = 1
		}
	}
	railColumn := make(map[string]int, len(sources))
	for index, source := range sources {
		railColumn[source] = railStart + index*step
	}
	const topStart = 2
	const rowStride = 5
	rowOf := make(map[string]int, len(order))
	for index, node := range order {
		rowOf[node] = topStart + index*rowStride
	}
	sourceGap := func(node string) int { return rowOf[node] + 3 }
	entryGap := func(node string) int { return rowOf[node] - 1 }
	height := rowOf[order[len(order)-1]] + 3
	localWidth := boxWidth
	for _, source := range sources {
		if right := railColumn[source] + 1; right > localWidth {
			localWidth = right
		}
	}
	if localWidth > width {
		return nil, false
	}
	canvas := newGraphCanvas(localWidth, height)

	for _, node := range order {
		top, content, bottom := rowOf[node], rowOf[node]+1, rowOf[node]+2
		canvas.put(top, 0, "┌"+strings.Repeat("─", boxWidth-2)+"┐")
		canvas.put(bottom, 0, "└"+strings.Repeat("─", boxWidth-2)+"┘")
		canvas.put(content, 0, "│")
		label := labels[node]
		padding := (boxWidth - 2 - textwidth.DisplayWidth(label)) / 2
		if padding < 0 {
			padding = 0
		}
		canvas.put(content, 1+padding, label)
		canvas.put(content, boxWidth-1, "│")
	}

	for _, source := range sources {
		port := boxWidth / 2
		canvas.put(rowOf[source]+2, port, "┬")
		rail := railColumn[source]
		row := sourceGap(source)
		canvas.add(row, port, graphUp)
		canvas.hsegment(row, port, rail)
		low, high := row, row
		for _, edge := range outgoing[source] {
			targetRow := entryGap(edge.To)
			if targetRow < low {
				low = targetRow
			}
			if targetRow > high {
				high = targetRow
			}
		}
		canvas.vsegment(rail, low, high)
	}

	incoming := map[string][]agentEdge{}
	for _, edge := range edges {
		incoming[edge.To] = append(incoming[edge.To], edge)
	}
	for _, target := range order {
		list := incoming[target]
		if len(list) == 0 {
			continue
		}
		arrow := boxWidth / 2
		if target == entry && arrow == 2 {
			arrow = 3
		}
		canvas.put(rowOf[target], arrow, "▼")
		row := entryGap(target)
		for _, edge := range list {
			canvas.hsegment(row, arrow, railColumn[edge.From])
		}
		canvas.add(row, arrow, graphDown)
	}

	const startColumn = 2
	canvas.put(rowOf[entry], startColumn, "▼")
	canvas.add(entryGap(entry), startColumn, graphDown)
	canvas.put(rowOf[entry]-2, startColumn-1, "[*]")

	// Repeat direction arrows along each rail at intermediate nodes so long
	// vertical runs show which way their flow travels. Rows strictly between a
	// source and its target are box content rows, clear of horizontal joins.
	indexOf := make(map[string]int, len(order))
	for index, node := range order {
		indexOf[node] = index
	}
	arrows := map[[2]int]string{}
	for _, source := range sources {
		sourceIndex, ok := indexOf[source]
		if !ok {
			continue
		}
		rail := railColumn[source]
		for _, edge := range outgoing[source] {
			targetIndex, ok := indexOf[edge.To]
			if !ok || targetIndex == sourceIndex {
				continue
			}
			glyph := "▼"
			if targetIndex < sourceIndex {
				glyph = "▲"
			}
			low, high := sourceIndex, targetIndex
			if low > high {
				low, high = high, low
			}
			for index := low + 1; index < high; index++ {
				row := rowOf[order[index]] + 1
				arrows[[2]int{row, rail}] = glyph
			}
		}
	}
	for position, glyph := range arrows {
		canvas.put(position[0], position[1], glyph)
	}

	rows := canvas.rows()
	for len(rows) > 0 && strings.TrimSpace(rows[len(rows)-1]) == "" {
		rows = rows[:len(rows)-1]
	}
	offset := (width - localWidth) / 2
	if offset < 0 {
		offset = 0
	}
	padding := strings.Repeat(" ", offset)
	for index, row := range rows {
		if row = strings.TrimRight(row, " "); row != "" {
			row = padding + row
		}
		if textwidth.DisplayWidth(row) > width {
			return nil, false
		}
		rows[index] = row
	}
	return rows, true
}

// graphUnavailable states why no route graphic can be shown.
func graphUnavailable(reason string) []tui.AnalysisLine {
	return []tui.AnalysisLine{
		plain("ROUTE GRAPH"),
		plain(""),
		adverse("route graph unavailable: " + reason),
	}
}

// graphIssue reads the selected job's accepted route and current-run state
// history and returns its owning-agent graphic.
func graphIssue(leaf *registry.Leaf, instance render.Instance, width int, now time.Time) []tui.AnalysisLine {
	if leaf == nil {
		return graphUnavailable("no leaf record is available for this job")
	}
	issueDir, ok := leaf.DerivedIssueDir()
	if !ok {
		return graphUnavailable("no storage issue directory is derived for this leaf")
	}
	states, _, stateErr := leaf.RouteStates(0)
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
	activeStart := time.Time{}
	activeStartErr := ""
	if running {
		raw := ""
		if workflow != nil {
			raw = strings.TrimSpace(workflow.TS)
		}
		if raw == "" {
			activeStartErr = "workflow timestamp is absent"
		} else if parsed, parseErr := time.Parse(time.RFC3339Nano, raw); parseErr != nil {
			activeStartErr = fmt.Sprintf("workflow timestamp %q is not RFC3339: %v", raw, parseErr)
		} else {
			activeStart = parsed
		}
	}
	runDir := newestRunDir(issueDir)
	if currentRun != "" {
		runDir = filepath.Join(issueDir, "logs", currentRun)
	}
	if runDir == "" {
		return graphUnavailable(fmt.Sprintf("no run directory is recorded under %s", filepath.Join(issueDir, "logs")))
	}
	route, err := readAcceptedRoute(runDir)
	if err != nil {
		return graphUnavailable(err.Error())
	}
	historyErr := ""
	if stateErr != nil {
		historyErr = stateErr.Error()
	}
	return routeGraph(routeGraphInput{
		route: route, history: states,
		currentRun: currentRun, currentState: currentState, running: running,
		activeStart: activeStart, activeStartErr: activeStartErr,
		historyErr: historyErr, width: width, now: now,
	})
}
