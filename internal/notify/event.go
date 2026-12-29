// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package notify writes and delivers Eland's best-effort issue notifications.
// Eland's queue and journals remain authoritative; these packets are only a
// transient signal to a designated operator OpenCode session.
package notify

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const EventVersion = 1

const (
	EventCompleted         = "issue.completed"
	EventHumanAttention    = "issue.human_attention"
	EventAgentAttention    = "issue.agent_attention"
	EventBlocked           = "issue.blocked"
	EventResumed           = "issue.resumed"
	EventSessionDesignated = "dispatcher.session_designated"
)

// Event is one transient JSON notification packet. It is deliberately small:
// details carry the state that matters and refs point at the authoritative log
// or run rather than embedding bulky artifacts.
type Event struct {
	Version        int               `json:"version"`
	EventID        string            `json:"eventId"`
	OccurredAt     string            `json:"occurredAt"`
	Type           string            `json:"type"`
	Issue          string            `json:"issue,omitempty"`
	Ticket         uint64            `json:"ticket,omitempty"`
	Kind           string            `json:"kind,omitempty"`
	State          string            `json:"state,omitempty"`
	StateKind      string            `json:"stateKind,omitempty"`
	Reason         string            `json:"reason,omitempty"`
	Summary        string            `json:"summary,omitempty"`
	RequiresAction bool              `json:"requiresAction"`
	Details        map[string]any    `json:"details,omitempty"`
	Refs           map[string]string `json:"refs,omitempty"`
}

func ValidEventType(value string) bool {
	switch value {
	case EventCompleted, EventHumanAttention, EventAgentAttention, EventBlocked, EventResumed, EventSessionDesignated:
		return true
	default:
		return false
	}
}

func (event Event) Validate() error {
	if event.Version != EventVersion {
		return fmt.Errorf("event version must be %d", EventVersion)
	}
	if event.EventID == "" {
		return fmt.Errorf("eventId is required")
	}
	if err := validEventID(event.EventID); err != nil {
		return err
	}
	if event.OccurredAt == "" {
		return fmt.Errorf("occurredAt is required")
	}
	if _, err := time.Parse(time.RFC3339Nano, event.OccurredAt); err != nil {
		return fmt.Errorf("occurredAt %q is not RFC3339: %v", event.OccurredAt, err)
	}
	if !ValidEventType(event.Type) {
		return fmt.Errorf("type %q is not recognized", event.Type)
	}
	return nil
}

func validEventID(id string) error {
	if id == "" || strings.HasPrefix(id, ".") {
		return fmt.Errorf("eventId %q is not a safe file name", id)
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
		default:
			return fmt.Errorf("eventId %q contains an unsafe character", id)
		}
	}
	return nil
}

// Writer writes one immutable JSON file per event using a temporary file and
// atomic rename. It never uses Sassaby or CAS: packets are transient and removed
// by the relay after delivery.
type Writer struct {
	dir    string
	now    func() time.Time
	random io.Reader
}

func NewWriter(dir string) *Writer {
	return &Writer{dir: dir, now: time.Now, random: rand.Reader}
}

func (w *Writer) Dir() string { return w.dir }

func (w *Writer) Write(event Event) (string, error) {
	if w == nil {
		return "", fmt.Errorf("notification writer is nil")
	}
	if strings.TrimSpace(w.dir) == "" {
		return "", fmt.Errorf("notification directory is empty")
	}
	if !filepath.IsAbs(w.dir) || filepath.Clean(w.dir) != w.dir {
		return "", fmt.Errorf("notification directory %q must be a clean absolute path", w.dir)
	}
	if event.Version == 0 {
		event.Version = EventVersion
	}
	now := time.Now
	if w.now != nil {
		now = w.now
	}
	if event.OccurredAt == "" {
		event.OccurredAt = now().UTC().Format(time.RFC3339Nano)
	}
	if event.EventID == "" {
		id, err := newEventID(now(), w.random)
		if err != nil {
			return "", err
		}
		event.EventID = id
	}
	if err := event.Validate(); err != nil {
		return "", err
	}
	encoded, err := json.Marshal(event)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(w.dir, 0o700); err != nil {
		return "", fmt.Errorf("create notification directory: %w", err)
	}
	if err := os.Chmod(w.dir, 0o700); err != nil {
		return "", fmt.Errorf("secure notification directory: %w", err)
	}
	temporary, err := os.CreateTemp(w.dir, "."+event.EventID+".*.tmp")
	if err != nil {
		return "", fmt.Errorf("create notification temporary file: %w", err)
	}
	temporaryPath := temporary.Name()
	cleanup := func() { _ = os.Remove(temporaryPath) }
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		cleanup()
		return "", fmt.Errorf("secure notification temporary file: %w", err)
	}
	if _, err := temporary.Write(append(encoded, '\n')); err != nil {
		_ = temporary.Close()
		cleanup()
		return "", fmt.Errorf("write notification: %w", err)
	}
	if err := temporary.Close(); err != nil {
		cleanup()
		return "", fmt.Errorf("close notification: %w", err)
	}
	finalPath := filepath.Join(w.dir, event.EventID+".json")
	if err := os.Rename(temporaryPath, finalPath); err != nil {
		cleanup()
		return "", fmt.Errorf("publish notification: %w", err)
	}
	if err := os.Chmod(finalPath, 0o600); err != nil {
		return "", fmt.Errorf("secure notification: %w", err)
	}
	return finalPath, nil
}

func newEventID(now time.Time, reader io.Reader) (string, error) {
	if reader == nil {
		reader = rand.Reader
	}
	buffer := make([]byte, 8)
	if _, err := io.ReadFull(reader, buffer); err != nil {
		return "", fmt.Errorf("generate eventId: %w", err)
	}
	return "evt_" + now.UTC().Format("20060102T150405Z") + "_" + hex.EncodeToString(buffer), nil
}
