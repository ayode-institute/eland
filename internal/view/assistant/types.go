// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package assistant is Oribi's client for Eland-owned assistant sessions.
// Eland owns configuration, credentials, the Klipspringer process and the
// session transcript; Oribi only displays turns and forwards operator actions.
package assistant

// Event is one assistant state change delivered to the view.
type Event struct {
	Key     string
	Message Message
	Err     string
	Pending string
}

// Message is one conversation line.
type Message struct {
	ID      string   `json:"id,omitempty"`
	Role    string   `json:"role"`
	Text    string   `json:"text"`
	Options []Option `json:"options,omitempty"`
}

// Option is one answer the assistant proposes. Answer is the exact text Oribi
// submits to Eland's answer path; Label and Rationale are for the operator.
type Option struct {
	Label     string `json:"label"`
	Answer    string `json:"answer"`
	Rationale string `json:"rationale,omitempty"`
}

// Status is Eland's assistant session snapshot.
type Status struct {
	SessionID     string    `json:"sessionId"`
	Ticket        uint64    `json:"ticket,omitempty"`
	Issue         string    `json:"issue,omitempty"`
	Step          string    `json:"step,omitempty"`
	CorrelationID string    `json:"correlationId,omitempty"`
	State         string    `json:"state"`
	Pending       string    `json:"pending,omitempty"`
	Error         string    `json:"error,omitempty"`
	Messages      []Message `json:"messages,omitempty"`
	Turns         int       `json:"turns"`
	MaxTurns      int       `json:"maxTurns"`
	PID           int       `json:"pid,omitempty"`
	UpdatedAt     string    `json:"updatedAt,omitempty"`
}
