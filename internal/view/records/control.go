// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import (
	"fmt"
	"strings"
	"time"
)

// ControlState is the current pause/resume control state of an instance. The
// newest @control row for the instance is authoritative; the flat audit log is
// not a status source.
type ControlState string

const (
	ControlStateRunning         ControlState = "running"
	ControlStatePauseRequested  ControlState = "pause-requested"
	ControlStatePauseEffective  ControlState = "pause-effective"
	ControlStateResumeRequested ControlState = "resume-requested"
)

// Known reports whether s is a control state this reader defines.
func (s ControlState) Known() bool {
	switch s {
	case ControlStateRunning, ControlStatePauseRequested,
		ControlStatePauseEffective, ControlStateResumeRequested:
		return true
	}
	return false
}

// ControlEventKind names the transition or refusal recorded on a @control row.
// A failed pause or resume records the failure event while state stays at the
// previous effective state.
type ControlEventKind string

const (
	ControlEventRunning         ControlEventKind = "running"
	ControlEventPauseRequested  ControlEventKind = "pause-requested"
	ControlEventPauseEffective  ControlEventKind = "pause-effective"
	ControlEventResumeRequested ControlEventKind = "resume-requested"
	ControlEventPauseFailed     ControlEventKind = "pause-failed"
	ControlEventResumeFailed    ControlEventKind = "resume-failed"
)

// Known reports whether e is a control event this reader defines.
func (e ControlEventKind) Known() bool {
	switch e {
	case ControlEventRunning, ControlEventPauseRequested, ControlEventPauseEffective,
		ControlEventResumeRequested, ControlEventPauseFailed, ControlEventResumeFailed:
		return true
	}
	return false
}

// ControlActiveToolCall is one tool call in flight when a control state was
// recorded.
type ControlActiveToolCall struct {
	CallID string `json:"callId"`
	Tool   string `json:"tool,omitempty"`
	Phase  string `json:"phase"`
	TS     string `json:"ts,omitempty"`
}

// Control is one append-only Sassaby @control row. The newest row for an
// instance is its current control state.
type Control struct {
	V               int                     `json:"v"`
	EventID         string                  `json:"eventId,omitempty"`
	TS              string                  `json:"ts"`
	Issue           Text                    `json:"issue,omitempty"`
	Run             string                  `json:"run,omitempty"`
	Host            string                  `json:"host,omitempty"`
	Step            string                  `json:"step,omitempty"`
	Instance        string                  `json:"instance,omitempty"`
	Agent           string                  `json:"agent,omitempty"`
	Event           ControlEventKind        `json:"event"`
	State           ControlState            `json:"state"`
	PreviousState   ControlState            `json:"previousState,omitempty"`
	PendingOn       []string                `json:"pendingOn,omitempty"`
	ActiveRequests  int                     `json:"activeRequests"`
	ActiveToolCalls []ControlActiveToolCall `json:"activeToolCalls,omitempty"`
	RequestID       string                  `json:"requestId,omitempty"`
	Source          string                  `json:"source,omitempty"`
	Reason          string                  `json:"reason,omitempty"`
}

// DecodeControl decodes one Sassaby @control row. The schema is closed: an
// unknown field, version, event or state is refused rather than guessed at.
func DecodeControl(raw []byte) (Control, error) {
	var row Control
	if err := strictFields(raw, &row); err != nil {
		return Control{}, fmt.Errorf("decode @control: %w", err)
	}
	if row.V != 1 {
		return Control{}, fmt.Errorf("decode @control: version %d is not 1", row.V)
	}
	if strings.TrimSpace(row.TS) == "" {
		return Control{}, fmt.Errorf("decode @control: ts is absent")
	}
	if _, err := time.Parse(time.RFC3339Nano, row.TS); err != nil {
		return Control{}, fmt.Errorf("decode @control: ts %q is not RFC3339: %v", row.TS, err)
	}
	if !row.Event.Known() {
		return Control{}, fmt.Errorf("decode @control: event %q is not recognized", row.Event)
	}
	if !row.State.Known() {
		return Control{}, fmt.Errorf("decode @control: state %q is not recognized", row.State)
	}
	if row.PreviousState != "" && !row.PreviousState.Known() {
		return Control{}, fmt.Errorf("decode @control: previousState %q is not recognized", row.PreviousState)
	}
	return row, nil
}
