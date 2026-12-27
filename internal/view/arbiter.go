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

	"github.com/ayode-institute/eland/internal/view/registry"
	"github.com/ayode-institute/eland/internal/view/render"
)

// arbiterDecision is one record Hartebeest writes when a one-shot arbiter
// answers a step question. It is a writer record; the reader only prints it.
type arbiterDecision struct {
	QuestionID string   `json:"questionId"`
	Role       string   `json:"role"`
	Step       string   `json:"step"`
	State      string   `json:"state"`
	Agent      string   `json:"agent"`
	Instance   string   `json:"instance"`
	At         string   `json:"at"`
	Decision   string   `json:"decision"`
	Answer     string   `json:"answer"`
	Artifacts  []string `json:"artifacts"`
	Reason     string   `json:"reason"`
	Owner      string   `json:"owner"`
	Raw        string   `json:"raw"`
}

// arbiterRecord is either a recorded decision or an in-progress directory.
type arbiterRecord struct {
	decision arbiterDecision
	path     string
	inFlight string
}

// readArbiterRecords reads one step's arbiter directories. An absent directory
// is no records, an in-flight directory is reported as in progress, and a
// directory whose decision cannot be read is reported with its reason.
func readArbiterRecords(runDir, step string) ([]arbiterRecord, error) {
	if strings.TrimSpace(runDir) == "" || strings.TrimSpace(step) == "" {
		return nil, nil
	}
	root := filepath.Join(runDir, "steps", step, "arbiter")
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	records := make([]arbiterRecord, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		decisionPath := filepath.Join(root, entry.Name(), "decision.json")
		raw, readErr := os.ReadFile(decisionPath)
		if readErr != nil {
			if os.IsNotExist(readErr) {
				records = append(records, arbiterRecord{inFlight: entry.Name()})
				continue
			}
			records = append(records, arbiterRecord{inFlight: entry.Name() + " (decision unreadable: " + readErr.Error() + ")"})
			continue
		}
		var decision arbiterDecision
		if err := json.Unmarshal(raw, &decision); err != nil {
			records = append(records, arbiterRecord{inFlight: entry.Name() + " (decision unreadable: " + err.Error() + ")"})
			continue
		}
		if strings.TrimSpace(decision.QuestionID) == "" {
			decision.QuestionID = entry.Name()
		}
		records = append(records, arbiterRecord{decision: decision, path: decisionPath})
	}
	return records, nil
}

// arbiterLines reads the selected step's arbiter directories from the run
// directory the leaf's storage reference names. It never writes and never
// derives a decision from the step: an empty or absent directory is no block.
func arbiterLines(leaf *registry.Leaf, instance render.Instance, limit int) []string {
	if leaf == nil || strings.TrimSpace(instance.Step) == "" {
		return nil
	}
	storage, err := leaf.StorageRefs()
	if err != nil || storage == nil || strings.TrimSpace(storage.RunDir) == "" {
		return nil
	}
	records, err := readArbiterRecords(storage.RunDir, instance.Step)
	if err != nil {
		return []string{"arbiter   unreadable: " + err.Error()}
	}
	sort.Slice(records, func(left, right int) bool {
		if records[left].inFlight != "" || records[right].inFlight != "" {
			return records[left].inFlight == "" && records[right].inFlight != ""
		}
		return records[left].decision.At > records[right].decision.At
	})
	if limit > 0 && len(records) > limit {
		records = records[:limit]
	}
	lines := make([]string, 0, len(records)*4)
	for _, record := range records {
		if record.inFlight != "" {
			lines = append(lines, "arbiter   in progress · "+record.inFlight)
			continue
		}
		decision := record.decision
		header := fmt.Sprintf("arbiter   question %s · %s", decision.QuestionID, valueOr(decision.Decision))
		if decision.Role != "" {
			header += " · " + decision.Role
		}
		lines = append(lines, header)
		if decision.At != "" {
			lines = append(lines, "           at "+decision.At)
		}
		if decision.Answer != "" {
			lines = append(lines, "           answer "+decision.Answer)
		}
		if len(decision.Artifacts) > 0 {
			lines = append(lines, "           artifacts "+strings.Join(decision.Artifacts, ", "))
		}
		if decision.Reason != "" {
			lines = append(lines, "           reason "+decision.Reason)
		}
		if decision.Owner != "" {
			lines = append(lines, "           owner "+decision.Owner)
		}
		if record.path != "" {
			lines = append(lines, "           record "+record.path)
		}
	}
	return lines
}

// arbiterLinesForShow is the show-command form: it uses the workflow's step
// when the instance carries one and caps the display at a readable block.
func arbiterLinesForShow(leaf *registry.Leaf, instance render.Instance) []string {
	if instance.Step == "" && instance.Workflow != nil {
		instance.Step = instance.Workflow.Step
	}
	return arbiterLines(leaf, instance, 10)
}
