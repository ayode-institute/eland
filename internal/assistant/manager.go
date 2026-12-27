// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package assistant

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Manager owns the assistant sessions Eland launches for operator questions.
// It is the single owner of configuration, credentials, session state and the
// Klipspringer process; Oribi only calls Eland's MCP tools.
type Manager struct {
	config      Config
	storageRoot string
	logger      *log.Logger
	mu          sync.Mutex
	sessions    map[string]*Session
	byID        map[string]*Session
	closed      bool
}

// NewManager creates a manager for one Eland process.
func NewManager(config Config, storageRoot string, logger *log.Logger) (*Manager, error) {
	if logger == nil {
		logger = log.Default()
	}
	if strings.TrimSpace(storageRoot) == "" || !filepath.IsAbs(storageRoot) || filepath.Clean(storageRoot) != storageRoot {
		return nil, fmt.Errorf("assistant sessions need a clean absolute storage root")
	}
	return &Manager{
		config: config, storageRoot: storageRoot, logger: logger,
		sessions: map[string]*Session{}, byID: map[string]*Session{},
	}, nil
}

// Start launches an assistant for one resolved target, or returns the existing
// live session for the same question.
func (m *Manager) Start(target Target) (Status, error) {
	if !m.config.Assistant.Enabled {
		return Status{}, errors.New("assistant is disabled")
	}
	key := targetKey(target)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return Status{}, errors.New("assistant manager is closed")
	}
	if existing, ok := m.sessions[key]; ok && existing.Active() {
		status := existing.status()
		m.mu.Unlock()
		return status, nil
	}
	m.mu.Unlock()

	dir, err := m.sessionDir(target)
	if err != nil {
		return Status{}, err
	}
	session, err := newSession(m.config, target, dir)
	if err != nil {
		return Status{}, err
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		_ = session.Close()
		return Status{}, errors.New("assistant manager is closed")
	}
	if existing, ok := m.sessions[key]; ok && existing.Active() {
		status := existing.status()
		m.mu.Unlock()
		_ = session.Close()
		return status, nil
	}
	m.sessions[key] = session
	m.byID[session.sessionID] = session
	m.mu.Unlock()

	go m.startSession(session)
	return session.status(), nil
}

func (m *Manager) startSession(session *Session) {
	if err := session.start(); err != nil {
		_ = session.Close()
		session.setError(err)
		return
	}
	session.setPending("waiting for the assistant's first answer…")
	go m.waitTurn(session)
}

func (m *Manager) waitTurn(session *Session) {
	turn, err := session.NextTurn(context.Background())
	if err != nil {
		session.setError(err)
		return
	}
	_ = turn
}

// Send delivers one user message and starts waiting for the next turn.
func (m *Manager) Send(sessionID, text string) (Status, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Status{}, errors.New("assistant message is empty")
	}
	session, err := m.session(sessionID)
	if err != nil {
		return Status{}, err
	}
	if !session.Alive() {
		return session.status(), errors.New("assistant is not running")
	}
	if session.Busy() {
		return session.status(), errors.New("assistant is still answering")
	}
	if session.Turns() >= m.config.Assistant.MaxTurns {
		return session.status(), fmt.Errorf("assistant reached its %d-turn limit", m.config.Assistant.MaxTurns)
	}
	session.addTurn()
	session.setPending("assistant is thinking…")
	if err := session.Steer(context.Background(), text); err != nil {
		session.setError(err)
		return session.status(), err
	}
	go m.waitTurn(session)
	return session.status(), nil
}

// Stop terminates one assistant session.
func (m *Manager) Stop(sessionID string) (Status, error) {
	session, err := m.session(sessionID)
	if err != nil {
		return Status{}, err
	}
	status := session.status()
	_ = session.Close()
	status.State = "stopped"
	status.Pending = ""
	status.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	m.mu.Lock()
	delete(m.byID, sessionID)
	for key, value := range m.sessions {
		if value == session {
			delete(m.sessions, key)
		}
	}
	m.mu.Unlock()
	return status, nil
}

// Status returns the current snapshot of one assistant session.
func (m *Manager) Status(sessionID string) (Status, error) {
	session, err := m.session(sessionID)
	if err != nil {
		return Status{}, err
	}
	return session.status(), nil
}

// Select records the option the operator chose, before the answer is submitted.
func (m *Manager) Select(sessionID, label, answer string) error {
	session, err := m.session(sessionID)
	if err != nil {
		return err
	}
	session.appendConversation(map[string]any{
		"role": "selection", "label": strings.TrimSpace(label), "answer": strings.TrimSpace(answer),
	})
	return nil
}

// Close stops every assistant session.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	sessions := make([]*Session, 0, len(m.byID))
	for _, session := range m.byID {
		sessions = append(sessions, session)
	}
	m.sessions = map[string]*Session{}
	m.byID = map[string]*Session{}
	m.mu.Unlock()
	for _, session := range sessions {
		_ = session.Close()
	}
}

func (m *Manager) session(sessionID string) (*Session, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, errors.New("assistant session id is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	session, ok := m.byID[sessionID]
	if !ok {
		return nil, fmt.Errorf("no assistant session %q", sessionID)
	}
	return session, nil
}

func (m *Manager) sessionDir(target Target) (string, error) {
	name := time.Now().UTC().Format("20060102T150405.000000000Z")
	if target.Ticket > 0 {
		name += fmt.Sprintf("-%d", target.Ticket)
	}
	if target.CorrelationID != "" {
		short := target.CorrelationID
		if len(short) > 8 {
			short = short[:8]
		}
		name += "-" + sanitizeName(short)
	}
	dir := filepath.Join(m.storageRoot, "assistant", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create assistant session directory: %w", err)
	}
	return dir, nil
}

func sanitizeName(value string) string {
	var clean strings.Builder
	for _, character := range value {
		switch {
		case character >= 'a' && character <= 'z', character >= 'A' && character <= 'Z',
			character >= '0' && character <= '9', character == '-':
			clean.WriteRune(character)
		}
	}
	if clean.Len() == 0 {
		return "session"
	}
	return clean.String()
}

func targetKey(target Target) string {
	if target.CorrelationID != "" {
		return target.Issue + "\x00" + target.CorrelationID
	}
	return target.Issue + "\x00" + fmt.Sprintf("ticket:%d", target.Ticket)
}
