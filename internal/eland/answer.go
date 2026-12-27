// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// AnswerRequest is one human response to a suspended escalation. The question
// always comes from the escalation record, never from the caller: an answer is
// bound to what was actually asked.
type AnswerRequest struct {
	Decision      string `json:"decision"`
	Answer        string `json:"answer,omitempty"`
	Outcome       string `json:"outcome,omitempty"`
	AuthorizedBy  string `json:"authorizedBy,omitempty"`
	Reason        string `json:"reason,omitempty"`
	DecidedAt     string `json:"decidedAt,omitempty"`
	CorrelationID string `json:"correlationId,omitempty"`
}

// escalationRecord is the versioned handoff Klipspringer writes when a question
// is refused. It is the only record this path consumes; question.json and
// query.response.json stay private to Klipspringer.
type escalationRecord struct {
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

// answerDecision is the decision record Hartebeest accepts. It carries only the
// fields Hartebeest's strict decoder knows, so the file can be passed straight
// to `hartebeest resume --decision-file`.
type answerDecision struct {
	V             int      `json:"v"`
	CorrelationID string   `json:"correlationId,omitempty"`
	Route         string   `json:"route,omitempty"`
	Issue         string   `json:"issue,omitempty"`
	Decision      string   `json:"decision"`
	Question      string   `json:"question,omitempty"`
	Answer        string   `json:"answer,omitempty"`
	Outcome       string   `json:"outcome,omitempty"`
	AuthorizedBy  string   `json:"authorizedBy,omitempty"`
	Reason        string   `json:"reason,omitempty"`
	DecidedAt     string   `json:"decidedAt,omitempty"`
	SupersededBy  string   `json:"supersededBy,omitempty"`
	IssueStatus   string   `json:"issueStatus,omitempty"`
	Checks        []string `json:"checks,omitempty"`
}

// AnswerQueueEntry turns a human response into the authorised decision that
// resumes one suspended ticket. Eland owns this transition: it confirms the
// escalation, writes the decision atomically, and requeues the ticket with the
// decision file the scheduler passes to Hartebeest.
func (q *LaunchQueue) AnswerQueueEntry(ticket uint64, request AnswerRequest) (LaunchEntry, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok {
		return LaunchEntry{}, fmt.Errorf("no queue entry for ticket %d", ticket)
	}
	if terminalLaunchStatus(entry.Status) {
		return entry, fmt.Errorf("ticket %d is already terminal", ticket)
	}
	if entry.PID > 0 {
		return entry, fmt.Errorf("ticket %d is owned by a live Hartebeest process (pid %d); stop it first", ticket, entry.PID)
	}
	if entry.Status != LaunchStatusSuspended || entry.Suspension == nil {
		return entry, fmt.Errorf("ticket %d is %s, not suspended for a human decision", ticket, entry.Status)
	}
	escalation, err := readAnswerEscalation(entry.Suspension)
	if err != nil {
		return entry, err
	}
	if supplied := strings.TrimSpace(request.CorrelationID); supplied != "" && supplied != escalation.CorrelationID {
		return entry, fmt.Errorf("correlationId %q does not match the escalation %q", supplied, escalation.CorrelationID)
	}
	decision, err := buildAnswerDecision(entry, escalation, request, q.now)
	if err != nil {
		return entry, err
	}
	storageRoot := strings.TrimSpace(q.storageRoot)
	if storageRoot == "" {
		return entry, fmt.Errorf("answering ticket %d needs a storage root for the decision record", ticket)
	}
	decisionFile, err := writeAnswerDecision(storageRoot, entry, escalation, decision)
	if err != nil {
		return entry, err
	}
	resumed, _, err := q.resumeSuspendedLocked(entry, decisionFile)
	return resumed, err
}

// readAnswerEscalation reads the record a human-decision suspension points at.
// Lease, dependency, completion and failure suspensions are not human
// decisions and are refused here, not at the call site.
func readAnswerEscalation(suspension *LaunchSuspension) (escalationRecord, error) {
	switch suspension.Reason {
	case SuspensionQuestion, SuspensionDecision:
	default:
		return escalationRecord{}, fmt.Errorf("suspension reason %q is not a human decision", suspension.Reason)
	}
	reference := strings.TrimSpace(suspension.DecisionRef)
	if reference == "" {
		return escalationRecord{}, fmt.Errorf("the suspension names no escalation record")
	}
	if !filepath.IsAbs(reference) || filepath.Clean(reference) != reference {
		return escalationRecord{}, fmt.Errorf("escalation record %q must be a clean absolute path", reference)
	}
	raw, err := os.ReadFile(reference)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return escalationRecord{}, fmt.Errorf("escalation record %s does not exist", reference)
		}
		return escalationRecord{}, fmt.Errorf("read escalation record %s: %w", reference, err)
	}
	var record escalationRecord
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&record); err != nil {
		return escalationRecord{}, fmt.Errorf("decode escalation record %s: %w", reference, err)
	}
	if record.Version != 1 {
		return escalationRecord{}, fmt.Errorf("escalation record %s has version %d, not 1", reference, record.Version)
	}
	if strings.TrimSpace(record.CorrelationID) == "" {
		return escalationRecord{}, fmt.Errorf("escalation record %s has no correlationId", reference)
	}
	if strings.TrimSpace(record.Question) == "" {
		return escalationRecord{}, fmt.Errorf("escalation record %s has no question", reference)
	}
	switch record.Decision {
	case "escalate", "stop", "unavailable":
	default:
		return escalationRecord{}, fmt.Errorf("escalation record %s has decision %q, not escalate, stop or unavailable", reference, record.Decision)
	}
	if strings.TrimSpace(record.At) != "" {
		if _, err := time.Parse(time.RFC3339, strings.TrimSpace(record.At)); err != nil {
			return escalationRecord{}, fmt.Errorf("escalation record %s has at %q, not RFC3339: %v", reference, record.At, err)
		}
	}
	return record, nil
}

// buildAnswerDecision validates the response against the escalation and returns
// the exact record Hartebeest accepts.
func buildAnswerDecision(entry LaunchEntry, escalation escalationRecord, request AnswerRequest, now func() time.Time) (answerDecision, error) {
	decision := answerDecision{
		V: 1, CorrelationID: escalation.CorrelationID, Issue: entry.Issue,
		Decision:     strings.TrimSpace(request.Decision),
		Question:     escalation.Question,
		Answer:       strings.TrimSpace(request.Answer),
		Outcome:      strings.TrimSpace(request.Outcome),
		AuthorizedBy: strings.TrimSpace(request.AuthorizedBy),
		Reason:       strings.TrimSpace(request.Reason),
		DecidedAt:    strings.TrimSpace(request.DecidedAt),
	}
	if decision.DecidedAt == "" {
		decision.DecidedAt = now().UTC().Format(time.RFC3339)
	}
	if _, err := time.Parse(time.RFC3339, decision.DecidedAt); err != nil {
		return answerDecision{}, fmt.Errorf("decidedAt %q is not RFC3339: %v", decision.DecidedAt, err)
	}
	switch decision.Decision {
	case "answer":
		if decision.Answer == "" {
			return answerDecision{}, fmt.Errorf("answer decision needs the answer")
		}
	case "revise":
		if decision.Answer == "" {
			return answerDecision{}, fmt.Errorf("revise decision needs the revision in answer")
		}
	case "repair":
		if decision.Reason == "" {
			return answerDecision{}, fmt.Errorf("repair decision needs a reason")
		}
	case "disposition":
		if !validOutcome(decision.Outcome) || decision.Outcome == OutcomeDelivered {
			return answerDecision{}, fmt.Errorf("disposition decision needs a non-delivery outcome")
		}
		if err := validateTerminalAuthority(decision.AuthorizedBy, decision.Reason, decision.DecidedAt); err != nil {
			return answerDecision{}, err
		}
	default:
		return answerDecision{}, fmt.Errorf("decision %q must be answer, revise, disposition or repair", decision.Decision)
	}
	return decision, nil
}

// writeAnswerDecision writes the decision atomically under the issue's storage
// state. The file is private to the queue and Hartebeest; the ticket row keeps
// its path so a restart can still pass it to the resume.
func writeAnswerDecision(storageRoot string, entry LaunchEntry, escalation escalationRecord, decision answerDecision) (string, error) {
	sum := sha256.Sum256([]byte(escalation.CorrelationID))
	return writeQueueDecisionFile(storageRoot, entry, hex.EncodeToString(sum[:6]), decision)
}

// writeDecisionFile writes one authorised decision atomically under the
// issue's private decision directory.
func writeQueueDecisionFile(storageRoot string, entry LaunchEntry, tag string, decision answerDecision) (string, error) {
	dir, err := answerDecisionDirectory(storageRoot, entry.Issue)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create decision directory %s: %w", dir, err)
	}
	name := fmt.Sprintf("ticket-%d-%s.json", entry.Ticket, tag)
	target := filepath.Join(dir, name)
	encoded, err := json.Marshal(decision)
	if err != nil {
		return "", err
	}
	temporary, err := os.CreateTemp(dir, ".decision-*")
	if err != nil {
		return "", fmt.Errorf("create decision record: %w", err)
	}
	temporaryName := temporary.Name()
	cleanup := func() {
		temporary.Close()
		os.Remove(temporaryName)
	}
	if err := temporary.Chmod(0o600); err != nil {
		cleanup()
		return "", fmt.Errorf("set decision record mode: %w", err)
	}
	if _, err := temporary.Write(append(encoded, '\n')); err != nil {
		cleanup()
		return "", fmt.Errorf("write decision record: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		cleanup()
		return "", fmt.Errorf("sync decision record: %w", err)
	}
	if err := temporary.Close(); err != nil {
		os.Remove(temporaryName)
		return "", fmt.Errorf("close decision record: %w", err)
	}
	if err := os.Rename(temporaryName, target); err != nil {
		os.Remove(temporaryName)
		return "", fmt.Errorf("publish decision record: %w", err)
	}
	return target, nil
}

// answerDecisionDirectory is the issue's private decision directory. A ticket
// with no issue is still answerable: its decision lives under the queue's own
// storage area rather than being attributed to an issue it does not have.
func answerDecisionDirectory(storageRoot, issue string) (string, error) {
	if project, number, ok := splitIssueRef(issue); ok {
		return filepath.Join(storageRoot, project, number, "decisions"), nil
	}
	if strings.TrimSpace(storageRoot) == "" {
		return "", fmt.Errorf("a storage root is required for a queue decision")
	}
	return filepath.Join(storageRoot, "_queue", "decisions"), nil
}
