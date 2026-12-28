// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// AttemptsReference is the per-issue current-attempt projection Eland maintains
// beside its admission log. Every row is a full snapshot of the issue's current
// attempt, and the newest row wins.
//
// The projection exists so a reader can tell a newly admitted ticket from the
// last step the issue completed. The leaf's `@state` collection remains that
// completed history: it is the route the issue walked, not the ticket that is
// waiting or running now.
const AttemptsReference = "@attempts"

const attemptRecordVersion = 2

// AttemptRecord is one row of the current-attempt projection. It carries the
// admission status, the machine state and kind, and the nested suspension or
// terminal a reader needs to display the attempt without the full queue row.
type AttemptRecord struct {
	Version     int               `json:"version"`
	Issue       string            `json:"issue"`
	Ticket      uint64            `json:"ticket"`
	Kind        string            `json:"kind"`
	Title       string            `json:"title,omitempty"`
	Description string            `json:"description,omitempty"`
	Status      string            `json:"status"`
	State       string            `json:"state,omitempty"`
	StateKind   string            `json:"stateKind,omitempty"`
	Suspension  *LaunchSuspension `json:"suspension,omitempty"`
	Terminal    *LaunchTerminal   `json:"terminal,omitempty"`
	RequestedAt string            `json:"requestedAt"`
	TS          string            `json:"ts"`
}

// AttemptWriter appends one projection row to an issue leaf. The production
// implementation is the Sassaby `[_count]` selector; tests can substitute a
// plain recorder.
type AttemptWriter interface {
	AppendAttempt(leaf string, row AttemptRecord) error
}

// SassabyAttempts appends the current-attempt projection through the mount's
// own append selector. It never rewrites an existing row.
type SassabyAttempts struct{}

// AppendAttempt writes one row to <leaf>/@attempts[_count].
func (SassabyAttempts) AppendAttempt(leaf string, row AttemptRecord) error {
	encoded, err := json.Marshal(row)
	if err != nil {
		return err
	}
	path := filepath.Join(leaf, AttemptsReference)
	file, err := os.OpenFile(path+"[_count]", os.O_CREATE|os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(append(encoded, '\n'))
	return errors.Join(writeErr, file.Close())
}

// sameAttemptProjection reports whether two rows describe the same attempt
// transition. The timestamps are excluded: a repeated reconciliation of the same
// state is not a new attempt, so it appends no row.
func sameAttemptProjection(left, right AttemptRecord) bool {
	return left.Issue == right.Issue && left.Ticket == right.Ticket &&
		left.Kind == right.Kind && left.Title == right.Title &&
		left.Description == right.Description && left.Status == right.Status &&
		left.State == right.State && left.StateKind == right.StateKind &&
		sameSuspension(left.Suspension, right.Suspension) &&
		sameTerminal(left.Terminal, right.Terminal)
}

func sameTerminal(left, right *LaunchTerminal) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}

// attemptSupersedes reports which of two tickets is the issue's current attempt.
// An unfinished ticket always outranks a terminal one; among unfinished tickets
// the oldest is the admitted attempt, and among terminal tickets the newest is
// the last one.
func attemptSupersedes(candidate, existing LaunchEntry) bool {
	candidateActive := !terminalLaunchStatus(candidate.Status)
	existingActive := !terminalLaunchStatus(existing.Status)
	if candidateActive != existingActive {
		return candidateActive
	}
	if candidateActive {
		return candidate.Ticket < existing.Ticket
	}
	return candidate.Ticket > existing.Ticket
}
