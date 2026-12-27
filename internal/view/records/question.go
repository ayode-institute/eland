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

// QuestionRecord is the step record Klipspringer writes when a step asks a
// question. It is the request, not the answer: the response lives beside it in
// QueryResponse, or in the escalation record when the arbiter refuses.
type QuestionRecord struct {
	Version       int             `json:"version"`
	CorrelationID string          `json:"correlationId"`
	At            string          `json:"at,omitempty"`
	Step          string          `json:"step,omitempty"`
	Question      json.RawMessage `json:"question"`
}

// DecodeQuestion decodes one version-1 question record. An unknown field,
// version, missing correlation or missing question is refused; there is no
// compatibility path.
func DecodeQuestion(raw []byte) (QuestionRecord, error) {
	var record QuestionRecord
	if err := strictFields(raw, &record); err != nil {
		return QuestionRecord{}, fmt.Errorf("decode question: %w", err)
	}
	if record.Version != 1 {
		return QuestionRecord{}, fmt.Errorf("decode question: version %d is not 1", record.Version)
	}
	if strings.TrimSpace(record.CorrelationID) == "" {
		return QuestionRecord{}, fmt.Errorf("decode question: correlationId is absent")
	}
	if len(record.Question) == 0 || string(record.Question) == "null" {
		return QuestionRecord{}, fmt.Errorf("decode question: question is absent")
	}
	if strings.TrimSpace(record.At) != "" {
		if _, err := time.Parse(time.RFC3339, strings.TrimSpace(record.At)); err != nil {
			return QuestionRecord{}, fmt.Errorf("decode question: at %q is not RFC3339: %v", record.At, err)
		}
	}
	return record, nil
}

// Text is the question the step asked, as recorded. The writer stores the
// question tool's input object; a record that named a plain string is read the
// same way. An object with no readable question text returns "".
func (q QuestionRecord) Text() string {
	return QuestionText(q.Question)
}

// QuestionText extracts the readable question from the question tool's input.
func QuestionText(raw json.RawMessage) string {
	var object struct {
		Questions []struct {
			Header   string `json:"header"`
			Question string `json:"question"`
		} `json:"questions"`
	}
	if err := json.Unmarshal(raw, &object); err == nil && len(object.Questions) > 0 {
		parts := make([]string, 0, len(object.Questions))
		for _, question := range object.Questions {
			if text := strings.TrimSpace(question.Question); text != "" {
				parts = append(parts, text)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, " ")
		}
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return strings.TrimSpace(text)
	}
	return ""
}

// QueryResponse is Klipspringer's record of an arbiter's answer to one
// question. It carries the request it answered so a reader can correlate the
// answer without assuming the question file is still present.
type QueryResponse struct {
	Version       int             `json:"version"`
	At            string          `json:"at,omitempty"`
	Step          string          `json:"step,omitempty"`
	CorrelationID string          `json:"correlationId"`
	Request       json.RawMessage `json:"request"`
	Response      struct {
		Decision  string   `json:"decision"`
		Answer    string   `json:"answer,omitempty"`
		Artifacts []string `json:"artifacts,omitempty"`
		Reason    string   `json:"reason,omitempty"`
		Owner     string   `json:"owner,omitempty"`
	} `json:"response"`
}

// DecodeQueryResponse decodes one version-1 arbiter response. An unknown
// field, version, missing correlation or unrecognized decision is refused.
func DecodeQueryResponse(raw []byte) (QueryResponse, error) {
	var record QueryResponse
	if err := strictFields(raw, &record); err != nil {
		return QueryResponse{}, fmt.Errorf("decode query response: %w", err)
	}
	if record.Version != 1 {
		return QueryResponse{}, fmt.Errorf("decode query response: version %d is not 1", record.Version)
	}
	if strings.TrimSpace(record.CorrelationID) == "" {
		return QueryResponse{}, fmt.Errorf("decode query response: correlationId is absent")
	}
	switch record.Response.Decision {
	case "answer", "escalate", "stop":
	default:
		return QueryResponse{}, fmt.Errorf("decode query response: decision %q is not answer, escalate or stop", record.Response.Decision)
	}
	if strings.TrimSpace(record.At) != "" {
		if _, err := time.Parse(time.RFC3339, strings.TrimSpace(record.At)); err != nil {
			return QueryResponse{}, fmt.Errorf("decode query response: at %q is not RFC3339: %v", record.At, err)
		}
	}
	return record, nil
}

// Decision is the human decision Eland writes when answer_queue_entry resumes a
// suspended escalation. It is the response Hartebeest consumes.
type Decision struct {
	V             int    `json:"v"`
	CorrelationID string `json:"correlationId"`
	Route         string `json:"route,omitempty"`
	Issue         string `json:"issue,omitempty"`
	Decision      string `json:"decision"`
	Question      string `json:"question,omitempty"`
	Answer        string `json:"answer,omitempty"`
	Outcome       string `json:"outcome,omitempty"`
	AuthorizedBy  string `json:"authorizedBy,omitempty"`
	Reason        string `json:"reason,omitempty"`
	DecidedAt     string `json:"decidedAt,omitempty"`
	SupersededBy  string `json:"supersededBy,omitempty"`
	IssueStatus   string `json:"issueStatus,omitempty"`
}

// DecodeDecision decodes one version-1 human decision. An unknown field,
// version, missing correlation or unrecognized decision is refused.
func DecodeDecision(raw []byte) (Decision, error) {
	var record Decision
	if err := strictFields(raw, &record); err != nil {
		return Decision{}, fmt.Errorf("decode decision: %w", err)
	}
	if record.V != 1 {
		return Decision{}, fmt.Errorf("decode decision: v %d is not 1", record.V)
	}
	if strings.TrimSpace(record.CorrelationID) == "" {
		return Decision{}, fmt.Errorf("decode decision: correlationId is absent")
	}
	switch record.Decision {
	case "answer", "revise", "repair", "disposition":
	default:
		return Decision{}, fmt.Errorf("decode decision: decision %q is not answer, revise, repair or disposition", record.Decision)
	}
	if strings.TrimSpace(record.DecidedAt) != "" {
		if _, err := time.Parse(time.RFC3339, strings.TrimSpace(record.DecidedAt)); err != nil {
			return Decision{}, fmt.Errorf("decode decision: decidedAt %q is not RFC3339: %v", record.DecidedAt, err)
		}
	}
	return record, nil
}
