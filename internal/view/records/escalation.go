// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Escalation is the versioned handoff Klipspringer writes when a question is
// refused. It is the record a human answers and the correlation a decision must
// carry; `question.json` and `query.response.json` stay private to Klipspringer.
type Escalation struct {
	Version       int             `json:"version"`
	CorrelationID string          `json:"correlationId"`
	Step          string          `json:"step,omitempty"`
	At            string          `json:"at,omitempty"`
	Question      string          `json:"question"`
	Decision      string          `json:"decision"`
	Reason        string          `json:"reason,omitempty"`
	Owner         string          `json:"owner,omitempty"`
	Response      json.RawMessage `json:"response,omitempty"`
}

// DecodeEscalation decodes one version-1 escalation record. An unknown field,
// version, decision or missing correlation/question is refused; there is no
// compatibility path.
func DecodeEscalation(raw []byte) (Escalation, error) {
	var record Escalation
	if err := strictFields(raw, &record); err != nil {
		return Escalation{}, fmt.Errorf("decode escalation: %w", err)
	}
	if record.Version != 1 {
		return Escalation{}, fmt.Errorf("decode escalation: version %d is not 1", record.Version)
	}
	if strings.TrimSpace(record.CorrelationID) == "" {
		return Escalation{}, fmt.Errorf("decode escalation: correlationId is absent")
	}
	if strings.TrimSpace(record.Question) == "" {
		return Escalation{}, fmt.Errorf("decode escalation: question is absent")
	}
	switch record.Decision {
	case "escalate", "stop", "unavailable":
	default:
		return Escalation{}, fmt.Errorf("decode escalation: decision %q is not escalate, stop or unavailable", record.Decision)
	}
	if strings.TrimSpace(record.At) != "" {
		if _, err := time.Parse(time.RFC3339, strings.TrimSpace(record.At)); err != nil {
			return Escalation{}, fmt.Errorf("decode escalation: at %q is not RFC3339: %v", record.At, err)
		}
	}
	return record, nil
}
