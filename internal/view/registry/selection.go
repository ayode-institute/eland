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
	"sort"
	"strings"
)

// SelectionPrice is one model's price captured in a gateway selection audit.
type SelectionPrice struct {
	InputPerMillion  float64 `json:"input_per_million"`
	OutputPerMillion float64 `json:"output_per_million"`
	ObservedAt       string  `json:"observed_at,omitempty"`
}

// SelectionChoice is one candidate the gateway weighed when pinning a role's
// sticky order.
type SelectionChoice struct {
	Provider           string          `json:"provider"`
	Profile            string          `json:"profile"`
	Model              string          `json:"model"`
	Effort             string          `json:"effort"`
	ConfiguredPosition int             `json:"configured_position"`
	Eligible           bool            `json:"eligible"`
	Rank               int             `json:"rank"`
	Selected           bool            `json:"selected"`
	SkipReason         string          `json:"skip_reason,omitempty"`
	Price              *SelectionPrice `json:"price,omitempty"`
}

// SelectionAudit is the gateway's persisted comparison for one role selection.
type SelectionAudit struct {
	Role            string            `json:"role"`
	Selection       string            `json:"selection"`
	Source          string            `json:"source,omitempty"`
	RequestID       string            `json:"request_id,omitempty"`
	Chosen          string            `json:"chosen,omitempty"`
	ChosenProvider  string            `json:"chosen_provider,omitempty"`
	ChosenProfile   string            `json:"chosen_profile,omitempty"`
	ChosenModel     string            `json:"chosen_model,omitempty"`
	ChosenEffort    string            `json:"chosen_effort,omitempty"`
	Reason          string            `json:"reason,omitempty"`
	RankingCriteria []string          `json:"ranking_criteria,omitempty"`
	PriceLookup     string            `json:"price_lookup,omitempty"`
	Choices         []SelectionChoice `json:"choices,omitempty"`
}

// SelectionAudit reads the newest selection audit row from one instance's raw
// run journal. It returns nil when no selection row was recorded (for example a
// run from a gateway that predates selection auditing).
func (l *Leaf) SelectionAudit(instance string) (*SelectionAudit, error) {
	if instance == "" {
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
	sort.Strings(files)
	for _, path := range files {
		if audit := selectionAuditFromFile(path); audit != nil {
			return audit, nil
		}
	}
	return nil, nil
}

func selectionAuditFromFile(path string) *SelectionAudit {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = file.Close() }()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 32<<20)
	needle := []byte(`"collection":"selection"`)
	for scanner.Scan() {
		line := scanner.Bytes()
		if !bytes.Contains(line, needle) {
			continue
		}
		var envelope struct {
			Collection string          `json:"collection"`
			Data       json.RawMessage `json:"data"`
		}
		if json.Unmarshal(line, &envelope) != nil {
			continue
		}
		raw := envelope.Data
		if envelope.Collection != "selection" {
			var nested struct {
				Line struct {
					Collection string          `json:"collection"`
					Data       json.RawMessage `json:"data"`
				} `json:"line"`
			}
			if json.Unmarshal(envelope.Data, &nested) != nil || nested.Line.Collection != "selection" {
				continue
			}
			raw = nested.Line.Data
		}
		var audit SelectionAudit
		if json.Unmarshal(raw, &audit) != nil || len(audit.Choices) == 0 {
			continue
		}
		return &audit
	}
	return nil
}
