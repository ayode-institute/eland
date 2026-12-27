// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package registry

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// journalEntry is what the raw capture recorded for one tool call: the call's
// input, its permissions and its outcome. The run telemetry names the call; the
// journal is where its arguments live, because tools.jsonl carries measurements,
// not payloads.
type journalEntry struct {
	tool        string
	at          string
	status      string
	input       string
	result      string
	permissions []string
}

// JournalEntry renders the raw journal records for one tool call. It is empty
// when the instance has no storage geometry or the call recorded nothing; an
// instance that cannot be found is an error, because that is a caller mistake,
// not an absent entry.
func (l *Leaf) JournalEntry(instance, callID string) ([]string, error) {
	if callID == "" {
		return nil, nil
	}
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
	if span.Storage == nil || strings.TrimSpace(span.Storage.RunDir) == "" || span.Step == "" {
		return nil, nil
	}
	pattern := filepath.Join(span.Storage.RunDir, "steps", span.Step,
		"klipspringer", "raw", "*", "*", span.Instance, "journal", "*.jsonl")
	files, err := filepath.Glob(pattern)
	if err != nil {
		return nil, err
	}
	entry := journalEntry{}
	for _, path := range files {
		readJournalFile(path, callID, &entry)
	}
	return entry.lines(), nil
}

// readJournalFile adds the records in one journal segment that name the call.
// Every record is scanned by bytes first, so a large segment of unrelated
// provider deltas is not decoded line by line.
func readJournalFile(path, callID string, entry *journalEntry) {
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer func() { _ = file.Close() }()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 32<<20)
	needle := []byte(callID)
	for scanner.Scan() {
		line := scanner.Bytes()
		if !bytes.Contains(line, needle) {
			continue
		}
		var envelope struct {
			Kind string          `json:"kind"`
			Data json.RawMessage `json:"data"`
		}
		if json.Unmarshal(line, &envelope) != nil {
			continue
		}
		switch envelope.Kind {
		case "tool.execute.before", "tool.execute.after":
			entry.readToolExecution(envelope.Kind, envelope.Data, callID)
		case "permission.evaluate":
			entry.readPermission(envelope.Data, callID)
		case "live.event":
			entry.readLiveEvent(envelope.Data, callID)
		}
	}
}

// readToolExecution reads the gateway's own before/after record for the call.
func (e *journalEntry) readToolExecution(kind string, raw json.RawMessage, callID string) {
	var data struct {
		ID         string          `json:"id"`
		Tool       string          `json:"tool"`
		ObservedAt string          `json:"observedAt"`
		Status     string          `json:"status"`
		Input      json.RawMessage `json:"input"`
		Result     json.RawMessage `json:"result"`
	}
	if json.Unmarshal(raw, &data) != nil || data.ID != callID {
		return
	}
	if data.Tool != "" {
		e.tool = data.Tool
	}
	if data.ObservedAt != "" {
		e.at = data.ObservedAt
	}
	if len(data.Input) > 0 {
		e.input = prettyJSON(data.Input)
	}
	if kind == "tool.execute.after" {
		if data.Status != "" {
			e.status = data.Status
		}
		if len(data.Result) > 0 {
			e.result = resultText(data.Result)
		}
	}
}

// readPermission records the permission decision the call needed. A call can
// have several (the tool itself, then each path it touches).
func (e *journalEntry) readPermission(raw json.RawMessage, callID string) {
	var data struct {
		Action    string   `json:"action"`
		Effect    string   `json:"effect"`
		Resources []string `json:"resources"`
		Source    struct {
			ID string `json:"id"`
		} `json:"source"`
	}
	if json.Unmarshal(raw, &data) != nil || data.Source.ID != callID {
		return
	}
	line := data.Action + ": " + data.Effect
	if len(data.Resources) > 0 {
		line += " " + strings.Join(data.Resources, ", ")
	}
	for _, existing := range e.permissions {
		if existing == line {
			return
		}
	}
	e.permissions = append(e.permissions, line)
}

// readLiveEvent reads the session stream's own tool events. They are the only
// record of a call whose input is still streaming when the run ends, so a
// streaming patch is not left with an empty journal entry.
func (e *journalEntry) readLiveEvent(raw json.RawMessage, callID string) {
	var data struct {
		SSE string `json:"sse"`
	}
	if json.Unmarshal(raw, &data) != nil {
		return
	}
	payload := strings.TrimSpace(data.SSE)
	if index := strings.Index(payload, "data:"); index >= 0 {
		payload = strings.TrimSpace(payload[index+len("data:"):])
	}
	var event struct {
		Type string `json:"type"`
		Data struct {
			ID      string          `json:"id"`
			Name    string          `json:"name"`
			Text    string          `json:"text"`
			Input   json.RawMessage `json:"input"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"data"`
	}
	if json.Unmarshal([]byte(payload), &event) != nil || event.Data.ID != callID {
		return
	}
	if event.Data.Name != "" {
		e.tool = event.Data.Name
	}
	switch event.Type {
	case "session.tool.input.ended":
		if event.Data.Text != "" {
			e.input = prettyJSON([]byte(event.Data.Text))
		}
	case "session.tool.called":
		if len(event.Data.Input) > 0 && e.input == "" {
			e.input = prettyJSON(event.Data.Input)
		}
	case "session.tool.success":
		var texts []string
		for _, part := range event.Data.Content {
			if part.Text != "" {
				texts = append(texts, part.Text)
			}
		}
		if len(texts) > 0 {
			e.result = clipText(strings.Join(texts, "\n"), journalTextLimit)
		}
	}
}

// lines renders the entry in the order a reader needs it: what ran, whether it
// finished, then the arguments and the result.
func (e journalEntry) lines() []string {
	if e.tool == "" && e.input == "" && e.result == "" && e.status == "" && len(e.permissions) == 0 {
		return nil
	}
	var out []string
	if e.tool != "" {
		out = append(out, "tool: "+e.tool)
	}
	if e.status != "" {
		out = append(out, "status: "+e.status)
	}
	if e.at != "" {
		out = append(out, "at: "+e.at)
	}
	for _, permission := range e.permissions {
		out = append(out, "permission: "+permission)
	}
	if e.input != "" {
		out = append(out, "input:")
		out = append(out, indentLines(e.input)...)
	}
	if e.result != "" {
		out = append(out, "result:")
		out = append(out, indentLines(e.result)...)
	}
	return out
}

// journalTextLimit bounds one input or result. The details column is a window;
// a file read does not need to be held whole to be useful.
const journalTextLimit = 32 * 1024

// prettyJSON renders a journal payload for a person: indented when it is valid
// JSON, and clipped when it is enormous.
func prettyJSON(raw []byte) string {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return clipText(string(raw), journalTextLimit)
	}
	pretty, err := json.MarshalIndent(expandJSONStrings(value, 0), "", "  ")
	if err != nil {
		return clipText(string(raw), journalTextLimit)
	}
	return clipText(string(pretty), journalTextLimit)
}

// maxEmbeddedJSONDepth bounds how many string-encoded documents deep the
// expansion will follow. A tool can carry a JSON document as a string inside
// another; past a few levels that is more likely a cycle in the data than an
// answer a reader needs.
const maxEmbeddedJSONDepth = 8

// expandJSONStrings replaces a string whose value is itself a JSON object or
// array with that decoded value, so a payload passed as a string is laid out as
// JSON instead of as one escaped line. Scalars are left as strings: "42" is a
// string the tool wrote, not the number 42.
func expandJSONStrings(value any, depth int) any {
	if depth >= maxEmbeddedJSONDepth {
		return value
	}
	switch typed := value.(type) {
	case string:
		trimmed := strings.TrimSpace(typed)
		if !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
			return typed
		}
		var nested any
		if json.Unmarshal([]byte(trimmed), &nested) != nil {
			return typed
		}
		switch nested.(type) {
		case map[string]any, []any:
			return expandJSONStrings(nested, depth+1)
		}
		return typed
	case map[string]any:
		for name, item := range typed {
			typed[name] = expandJSONStrings(item, depth+1)
		}
		return typed
	case []any:
		for index, item := range typed {
			typed[index] = expandJSONStrings(item, depth+1)
		}
		return typed
	}
	return value
}

// resultText renders a tool's result. The content parts are the result's text;
// the metadata and structured output are already reflected in them, so printing
// the whole envelope would repeat the same answer in a less readable form.
func resultText(raw json.RawMessage) string {
	var result struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		Metadata struct {
			Truncated bool `json:"truncated"`
		} `json:"metadata"`
	}
	if json.Unmarshal(raw, &result) == nil && len(result.Content) > 0 {
		var texts []string
		for _, part := range result.Content {
			if part.Text != "" {
				texts = append(texts, part.Text)
			}
		}
		text := strings.Join(texts, "\n")
		// A result that is itself a JSON document gets the same layout as an
		// input, so a tool that answers in JSON is readable without escaping.
		if trimmed := strings.TrimSpace(text); strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			if json.Valid([]byte(trimmed)) {
				text = prettyJSON([]byte(trimmed))
			}
		}
		text = clipText(text, journalTextLimit)
		if result.Metadata.Truncated {
			text += "\n(tool marked the result truncated)"
		}
		return text
	}
	return prettyJSON(raw)
}

func clipText(text string, limit int) string {
	if limit <= 0 || len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "\n… (journal entry clipped)"
}

func indentLines(text string) []string {
	lines := strings.Split(text, "\n")
	for index, line := range lines {
		lines[index] = "  " + line
	}
	return lines
}
