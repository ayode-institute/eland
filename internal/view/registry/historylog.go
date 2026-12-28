// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package registry

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ayode-institute/eland/internal/view/textwidth"
)

// historyLog renders one past instance's record: its identity, the tool calls
// and turn summaries the run's telemetry attributes to that instance, and the
// step's launch log when the telemetry has nothing to show. The instance is the
// same identifier the @session history displays, so a reader can select a
// history row's log and get that instance's activity, not the leaf's newest.
func (l *Leaf) historyLog(instance string, limit int) ([]string, error) {
	spans, _, err := l.Sessions(0)
	if err != nil {
		return nil, err
	}
	var span *SessionSpan
	for index := range spans {
		if spans[index].Instance == instance {
			span = &spans[index]
			break
		}
	}
	if span == nil {
		return nil, fmt.Errorf("no instance %q in this leaf's session history", instance)
	}
	header := []string{
		"=== instance " + span.Instance + " ===",
		fmt.Sprintf("step: %s", valueOrDash(span.Step)),
		fmt.Sprintf("agent: %s", valueOrDash(span.Agent)),
		fmt.Sprintf("run: %s", valueOrDash(span.Run)),
		fmt.Sprintf("started: %s", fixedTimestamp(valueOrDash(span.StartedAt))),
	}
	if span.Stopped {
		header = append(header, fmt.Sprintf("stopped: reason=%s exit=%d wall=%s",
			valueOrDash(span.StopReason), span.ExitCode, time.Duration(span.WallMs)*time.Millisecond))
	} else {
		header = append(header, "stopped: no stop row recorded")
	}
	// The log pane draws oldest first and reverses for display, so the identity
	// banner is appended last: it reads first, above the newest activity.
	if span.Storage == nil || strings.TrimSpace(span.Storage.LogDir) == "" {
		return append([]string{"telemetry: the ready row records no storage; no instance log is available", ""}, header...), nil
	}
	telemetry := telemetryDir(span.Storage.LogDir)
	header = append(header, "telemetry: "+telemetry)
	lines := []string{}
	if launch := readTail(filepath.Join(span.Storage.RunDir, "steps", span.Step, "launch.log"), 20); len(launch) > 0 {
		lines = append(lines, "=== launch.log ===")
		lines = append(lines, launch...)
		lines = append(lines, "")
	}
	if rows := readTelemetry(telemetry, instance); len(rows) > 0 {
		// An instance can issue many tool calls; keep the window useful but
		// large enough that a whole visit is readable. The log pane scrolls.
		if limit < 200 {
			limit = 200
		}
		if len(rows) > limit {
			rows = rows[len(rows)-limit:]
		}
		lines = append(lines, "=== tool calls and turns ===")
		lines = append(lines, rows...)
	} else {
		lines = append(lines, "=== tool calls and turns ===", "(no telemetry rows for this instance)")
	}
	lines = append(lines, "")
	lines = append(lines, header...)
	return lines, nil
}

// telemetryDir accepts the run's log directory or its telemetry child, because
// the session row and the launch record name it in different generations.
func telemetryDir(logDir string) string {
	child := filepath.Join(logDir, "telemetry")
	if info, err := os.Stat(child); err == nil && info.IsDir() {
		return child
	}
	return logDir
}

// readTelemetry collects the summary and tool rows attributed to one instance,
// oldest first, with labels aligned across identical line formats. Provider
// deltas are deliberately omitted: they are per-frame counters, and the turn
// summaries already state what the instance did.
func readTelemetry(dir, instance string) []string {
	var rows []telemetryRow
	for _, name := range []string{"summary.jsonl", "tools.jsonl"} {
		file, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 64*1024), 4<<20)
		for scanner.Scan() {
			raw := scanner.Bytes()
			var event struct {
				TS              string `json:"ts"`
				Instance        string `json:"instance"`
				Agent           string `json:"agent"`
				Step            string `json:"step"`
				Tool            string `json:"tool"`
				Phase           string `json:"phase"`
				CallID          string `json:"callId"`
				Turns           int    `json:"turns"`
				ModelCalls      int    `json:"modelCalls"`
				ToolCalls       int    `json:"toolCalls"`
				LongestTurnMs   int64  `json:"longestTurnMs"`
				LongestGapMs    int64  `json:"longestGapMs"`
				InputCharsSoFar int64  `json:"inputCharsSoFar"`
				ElapsedMs       int64  `json:"elapsedMs"`
				InputBytes      int64  `json:"inputBytes"`
				OutputBytes     int64  `json:"outputBytes"`
				Status          string `json:"status"`
				DurationMs      int64  `json:"durationMs"`
				Truncated       bool   `json:"truncated"`
				ExitCode        *int   `json:"exitCode"`
			}
			if json.Unmarshal(raw, &event) != nil || event.Instance != instance {
				continue
			}
			timestamp := fixedTimestamp(event.TS)
			switch name {
			case "summary.jsonl":
				rows = append(rows, telemetryRow{
					at: event.TS, timestamp: timestamp, format: "summary", prefix: []string{"turn", "summary"},
					fields: []telemetryField{
						{name: "turns", value: fmt.Sprintf("%d", event.Turns)},
						{name: "modelCalls", value: fmt.Sprintf("%d", event.ModelCalls)},
						{name: "toolCalls", value: fmt.Sprintf("%d", event.ToolCalls)},
						{name: "longestTurnMs", value: fmt.Sprintf("%d", event.LongestTurnMs)},
						{name: "longestGapMs", value: fmt.Sprintf("%d", event.LongestGapMs)},
					},
				})
			case "tools.jsonl":
				row := telemetryRow{
					at: event.TS, timestamp: timestamp, format: "tool:" + valueOrDash(event.Phase),
					fields: []telemetryField{
						{name: "tool", value: valueOrDash(event.Tool)},
						{name: "phase", value: valueOrDash(event.Phase)},
						{name: "callId", value: valueOrDash(event.CallID)},
					},
				}
				if event.Phase == "input" {
					if event.InputCharsSoFar > 0 {
						row.fields = append(row.fields, telemetryField{name: "chars", value: fmt.Sprintf("%d", event.InputCharsSoFar)})
					}
					if event.ElapsedMs > 0 {
						row.fields = append(row.fields, telemetryField{name: "elapsed", value: (time.Duration(event.ElapsedMs) * time.Millisecond).String()})
					}
				} else {
					if event.Status != "" {
						row.fields = append(row.fields, telemetryField{name: "status", value: event.Status})
					}
					if event.DurationMs > 0 {
						row.fields = append(row.fields, telemetryField{name: "duration", value: (time.Duration(event.DurationMs) * time.Millisecond).String()})
					}
					if event.InputBytes > 0 {
						row.fields = append(row.fields, telemetryField{name: "in", value: fmt.Sprintf("%dB", event.InputBytes)})
					}
					if event.OutputBytes > 0 {
						row.fields = append(row.fields, telemetryField{name: "out", value: fmt.Sprintf("%dB", event.OutputBytes)})
					}
					if event.Truncated {
						row.fields = append(row.fields, telemetryField{name: "truncated", bare: true})
					}
					if event.ExitCode != nil {
						row.fields = append(row.fields, telemetryField{name: "exit", value: fmt.Sprintf("%d", *event.ExitCode)})
					}
				}
				rows = append(rows, row)
			}
		}
		_ = file.Close()
	}
	// Keep each row's normalized timestamp in its sorted instant.
	sort.SliceStable(rows, func(left, right int) bool { return rows[left].at < rows[right].at })
	return renderTelemetryRows(rows)
}

type telemetryField struct {
	name  string
	value string
	bare  bool
}

type telemetryRow struct {
	at        string
	timestamp string
	format    string
	prefix    []string
	fields    []telemetryField
}

func renderTelemetryRows(rows []telemetryRow) []string {
	valueWidths := map[string]int{}
	bareFields := map[string]bool{}
	orders := map[string][]string{}
	for _, row := range rows {
		for _, field := range row.fields {
			if width := textwidth.DisplayWidth(field.value); width > valueWidths[field.name] {
				valueWidths[field.name] = width
			}
			if field.bare {
				bareFields[field.name] = true
			}
		}
		order := orders[row.format]
		for index, field := range row.fields {
			if fieldIndex(order, field.name) >= 0 {
				continue
			}
			at := len(order)
			for next := index + 1; next < len(row.fields); next++ {
				if known := fieldIndex(order, row.fields[next].name); known >= 0 {
					at = known
					break
				}
			}
			order = append(order, "")
			copy(order[at+1:], order[at:])
			order[at] = field.name
		}
		orders[row.format] = order
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		var builder strings.Builder
		if row.timestamp == "" {
			builder.WriteString(strings.Repeat(" ", 30))
		} else {
			builder.WriteString(row.timestamp)
		}
		if len(row.prefix) > 0 {
			builder.WriteString(" ")
			builder.WriteString(strings.Join(row.prefix, " "))
		}
		byName := map[string]telemetryField{}
		for _, field := range row.fields {
			byName[field.name] = field
		}
		for _, name := range orders[row.format] {
			builder.WriteString(" ")
			field, present := byName[name]
			if !present {
				width := len(name) + 1 + valueWidths[name]
				if bareFields[name] {
					width = len(name)
				}
				builder.WriteString(strings.Repeat(" ", width))
				continue
			}
			builder.WriteString(name)
			if field.bare {
				continue
			}
			builder.WriteString("=")
			builder.WriteString(textwidth.PadRight(field.value, valueWidths[name]))
		}
		out = append(out, strings.TrimRight(builder.String(), " "))
	}
	return out
}

// readTail returns the last n lines of a file, or none when it is absent.
func readTail(path string, n int) []string {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 1<<20)
	var lines []string
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// archivistReport returns the archive record a specific archivist instance
// wrote. The record is the step's evidence artifact, the same artifact every
// agent produces; the leaf's own `@state` row names its path, so there is no
// second place to write and no convention for an agent to infer. Leaves written
// before `@state` carried evidence kept one append-only `state/archivist.md`
// with a banner per run; that file remains the fallback for those runs.
func (l *Leaf) archivistReport(instance string) ([]string, error) {
	spans, _, err := l.Sessions(0)
	if err != nil {
		return nil, err
	}
	var span *SessionSpan
	for index := range spans {
		if spans[index].Instance == instance {
			span = &spans[index]
			break
		}
	}
	if span == nil {
		return nil, fmt.Errorf("no instance %q in this leaf's session history", instance)
	}
	if span.Agent != "archivist" {
		return nil, fmt.Errorf("instance %q is not an archivist", instance)
	}
	if lines, ok := l.archivistEvidence(instance, span); ok {
		return lines, nil
	}
	stateDir, _, err := l.currentStateDir()
	if err != nil {
		return nil, err
	}
	if stateDir == "" {
		return nil, fmt.Errorf("no state directory resolves for %s", l.Path)
	}
	body, err := os.ReadFile(filepath.Join(stateDir, "archivist.md"))
	if err != nil {
		return nil, err
	}
	route := ""
	if span.Storage != nil && span.Storage.RunDir != "" {
		route = filepath.Base(span.Storage.RunDir)
	}
	var matched *archivistSection
	sections := archivistSections(body)
	for index := range sections {
		if sections[index].step != span.Step {
			continue
		}
		if route == "" || sections[index].route == "" || sections[index].route == route {
			// The file is append-only: the newest matching section is this
			// instance's, even if an older run recorded the same step id.
			matched = &sections[index]
		}
	}
	if matched != nil {
		return matched.lines, nil
	}
	return nil, fmt.Errorf("no archive record for step %q of %s", span.Step, instance)
}

// archivistEvidence reads the artifact this instance's `@state` row names. The
// instance is the exact match; the run field differs between the session and
// route collections, so it is not compared. A row written before the instance
// field existed is matched by step and agent, newest first.
func (l *Leaf) archivistEvidence(instance string, span *SessionSpan) ([]string, bool) {
	states, _, err := l.RouteStates(0)
	if err != nil {
		return nil, false
	}
	for _, row := range states {
		switch {
		case row.Instance != "":
			if row.Instance != instance {
				continue
			}
		case row.Step == span.Step && (row.Agent == "" || row.Agent == span.Agent):
		default:
			continue
		}
		for _, artifact := range row.Evidence {
			body, err := os.ReadFile(artifact)
			if err != nil || strings.TrimSpace(string(body)) == "" {
				continue
			}
			return strings.Split(strings.TrimRight(string(body), "\n"), "\n"), true
		}
	}
	return nil, false
}

// archivistSection is one banner-delimited record in state/archivist.md.
type archivistSection struct {
	route string
	step  string
	lines []string
}

// archivistSections splits the append-only report at its `===== ... =====`
// banners. A file without a banner is returned whole as one unnamed section, so
// a hand-written report is still readable.
func archivistSections(body []byte) []archivistSection {
	var sections []archivistSection
	var current *archivistSection
	for _, line := range strings.Split(strings.TrimRight(string(body), "\n"), "\n") {
		if strings.HasPrefix(line, "===== ") && strings.HasSuffix(line, " =====") {
			section := archivistSection{}
			for _, field := range strings.Fields(line) {
				switch {
				case strings.HasPrefix(field, "route="):
					section.route = strings.TrimPrefix(field, "route=")
				case strings.HasPrefix(field, "step="):
					section.step = strings.TrimPrefix(field, "step=")
				}
			}
			sections = append(sections, section)
			current = &sections[len(sections)-1]
		}
		if current != nil {
			current.lines = append(current.lines, line)
		}
	}
	if len(sections) == 0 && strings.TrimSpace(string(body)) != "" {
		sections = append(sections, archivistSection{lines: strings.Split(strings.TrimRight(string(body), "\n"), "\n")})
	}
	return sections
}
