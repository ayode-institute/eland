// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ayode-institute/eland/internal/view/elandmcp"
	"github.com/ayode-institute/eland/internal/view/render"
)

// Manager is Oribi's client for Eland's assistant-session API. It owns no
// process, configuration, credential or transcript: every action is one Eland
// MCP call and every displayed turn comes from Eland's status snapshot.
type Manager struct {
	client   *elandmcp.Client
	mu       sync.Mutex
	sessions map[string]*remoteSession
	events   chan Event
	closed   bool
}

type remoteSession struct {
	key       string
	question  render.Question
	sessionID string
	known     int
	closed    bool
}

// NewManager creates a client for one Eland MCP endpoint.
func NewManager(endpoint string) (*Manager, error) {
	client, err := elandmcp.New(endpoint)
	if err != nil {
		return nil, err
	}
	return &Manager{client: client, sessions: map[string]*remoteSession{}, events: make(chan Event, 32)}, nil
}

// Events is the channel the TUI reads.
func (m *Manager) Events() <-chan Event { return m.events }

// Start asks Eland to start or reopen the assistant for one question.
func (m *Manager) Start(question render.Question) error {
	key := sessionKey(question)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("assistant client is closed")
	}
	remote, ok := m.sessions[key]
	if ok && !remote.closed {
		m.mu.Unlock()
		go m.reopen(remote, question)
		return nil
	}
	remote = &remoteSession{key: key, question: question}
	m.sessions[key] = remote
	m.mu.Unlock()
	m.events <- Event{Key: key, Pending: "starting"}
	go m.start(remote, question)
	return nil
}

func (m *Manager) reopen(remote *remoteSession, question render.Question) {
	m.events <- Event{Key: remote.key, Pending: "reopening assistant…"}
	m.start(remote, question)
}

func (m *Manager) start(remote *remoteSession, question render.Question) {
	arguments := map[string]any{"ticket": question.Ticket}
	if strings.TrimSpace(question.CorrelationID) != "" {
		arguments["correlation_id"] = question.CorrelationID
	}
	if strings.TrimSpace(question.Issue) != "" {
		arguments["issue"] = question.Issue
	}
	result, err := m.client.Call(context.Background(), "assistant_start", arguments)
	if err != nil {
		m.forget(remote)
		m.events <- Event{Key: remote.key, Err: err.Error()}
		return
	}
	status, err := decodeStatus(result)
	if err != nil {
		m.forget(remote)
		m.events <- Event{Key: remote.key, Err: err.Error()}
		return
	}
	m.mu.Lock()
	if remote.closed || m.closed {
		m.mu.Unlock()
		if status.SessionID != "" {
			_, _ = m.client.Call(context.Background(), "assistant_stop", map[string]any{"session_id": status.SessionID})
		}
		return
	}
	remote.sessionID = status.SessionID
	remote.known = len(status.Messages)
	m.mu.Unlock()
	m.emitStatus(remote, status)
}

func (m *Manager) emitStatus(remote *remoteSession, status Status) {
	if status.Error != "" {
		m.events <- Event{Key: remote.key, Err: status.Error}
		return
	}
	if status.Pending != "" {
		m.events <- Event{Key: remote.key, Pending: status.Pending}
		go m.poll(remote)
		return
	}
	if len(status.Messages) > 0 {
		m.events <- Event{Key: remote.key, Message: status.Messages[len(status.Messages)-1]}
		return
	}
	m.events <- Event{Key: remote.key, Pending: "waiting for the assistant's first answer…"}
	go m.poll(remote)
}

func (m *Manager) poll(remote *remoteSession) {
	for {
		select {
		case <-time.After(500 * time.Millisecond):
		}
		m.mu.Lock()
		if remote.closed || m.closed || remote.sessionID == "" {
			m.mu.Unlock()
			return
		}
		sessionID, known := remote.sessionID, remote.known
		m.mu.Unlock()
		result, err := m.client.Call(context.Background(), "assistant_status", map[string]any{"session_id": sessionID})
		if err != nil {
			m.mu.Lock()
			if !remote.closed && !m.closed {
				m.mu.Unlock()
				m.events <- Event{Key: remote.key, Err: err.Error()}
				return
			}
			m.mu.Unlock()
			return
		}
		status, err := decodeStatus(result)
		if err != nil {
			m.events <- Event{Key: remote.key, Err: err.Error()}
			return
		}
		if status.Error != "" {
			m.events <- Event{Key: remote.key, Err: status.Error}
			return
		}
		if status.State == "stopped" {
			return
		}
		if len(status.Messages) > known {
			advanced := false
			m.mu.Lock()
			if !remote.closed && !m.closed && remote.known < len(status.Messages) {
				remote.known = len(status.Messages)
				advanced = true
			}
			m.mu.Unlock()
			if advanced {
				m.events <- Event{Key: remote.key, Message: status.Messages[len(status.Messages)-1]}
			}
			return
		}
	}
}

// Send forwards one operator message to Eland and starts waiting for its turn.
func (m *Manager) Send(question render.Question, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("assistant message is empty")
	}
	remote, err := m.session(question)
	if err != nil {
		return err
	}
	m.mu.Lock()
	sessionID := remote.sessionID
	m.mu.Unlock()
	if sessionID == "" {
		return errors.New("assistant is not ready")
	}
	m.events <- Event{Key: remote.key, Pending: "assistant is thinking…"}
	result, err := m.client.Call(context.Background(), "assistant_send", map[string]any{
		"session_id": sessionID, "text": text,
	})
	if err != nil {
		m.events <- Event{Key: remote.key, Err: err.Error()}
		return err
	}
	status, err := decodeStatus(result)
	if err != nil {
		m.events <- Event{Key: remote.key, Err: err.Error()}
		return err
	}
	m.mu.Lock()
	remote.known = len(status.Messages)
	m.mu.Unlock()
	go m.poll(remote)
	return nil
}

// RecordSelection records the chosen option with Eland before answer submission.
func (m *Manager) RecordSelection(question render.Question, option Option) {
	remote, err := m.session(question)
	if err != nil {
		return
	}
	m.mu.Lock()
	sessionID := remote.sessionID
	m.mu.Unlock()
	if sessionID == "" {
		return
	}
	_, _ = m.client.Call(context.Background(), "assistant_select", map[string]any{
		"session_id": sessionID, "label": option.Label, "answer": option.Answer,
	})
}

// Stop asks Eland to stop one assistant session.
func (m *Manager) Stop(question render.Question) {
	key := sessionKey(question)
	m.mu.Lock()
	remote, ok := m.sessions[key]
	delete(m.sessions, key)
	if ok {
		remote.closed = true
	}
	m.mu.Unlock()
	if !ok {
		return
	}
	m.mu.Lock()
	sessionID := remote.sessionID
	m.mu.Unlock()
	if sessionID != "" {
		_, _ = m.client.Call(context.Background(), "assistant_stop", map[string]any{"session_id": sessionID})
	}
}

// Close stops every assistant session Oribi opened and releases its client.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	remotes := make([]*remoteSession, 0, len(m.sessions))
	for _, remote := range m.sessions {
		remote.closed = true
		remotes = append(remotes, remote)
	}
	m.sessions = map[string]*remoteSession{}
	m.mu.Unlock()
	for _, remote := range remotes {
		m.mu.Lock()
		sessionID := remote.sessionID
		m.mu.Unlock()
		if sessionID != "" {
			_, _ = m.client.Call(context.Background(), "assistant_stop", map[string]any{"session_id": sessionID})
		}
	}
}

func (m *Manager) session(question render.Question) (*remoteSession, error) {
	key := sessionKey(question)
	m.mu.Lock()
	defer m.mu.Unlock()
	remote, ok := m.sessions[key]
	if !ok || remote.closed {
		return nil, errors.New("assistant is not running")
	}
	return remote, nil
}

func (m *Manager) forget(remote *remoteSession) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if current, ok := m.sessions[remote.key]; ok && current == remote {
		delete(m.sessions, remote.key)
	}
	remote.closed = true
}

func decodeStatus(result elandmcp.Result) (Status, error) {
	if len(result.Structured) == 0 {
		return Status{}, fmt.Errorf("eland returned no assistant status")
	}
	var status Status
	if err := json.Unmarshal(result.Structured, &status); err != nil {
		return Status{}, fmt.Errorf("decode assistant status: %w", err)
	}
	if strings.TrimSpace(status.SessionID) == "" {
		return Status{}, fmt.Errorf("assistant status has no session id")
	}
	return status, nil
}

func sessionKey(question render.Question) string {
	if question.CorrelationID != "" {
		return question.Issue + "\x00" + question.CorrelationID
	}
	if question.QuestionRecord != "" {
		return question.Issue + "\x00" + question.QuestionRecord
	}
	return question.Issue + "\x00" + question.Step + "\x00" + question.At
}
