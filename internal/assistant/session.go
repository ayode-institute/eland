// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package assistant

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Message is one conversation line. The ID is the provider message id; the
// options belong to an assistant turn and are empty for user or selection rows.
type Message struct {
	ID      string   `json:"id,omitempty"`
	Role    string   `json:"role"`
	Text    string   `json:"text"`
	Options []Option `json:"options,omitempty"`
}

// Status is the snapshot Eland exposes for one assistant session.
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

// Session is one running Klipspringer assistant.
type Session struct {
	config    Config
	target    Target
	dir       string
	sessionID string
	request   Request
	launch    string
	ready     string
	password  string
	cmd       *exec.Cmd
	log       *os.File
	done      chan error
	client    *http.Client
	info      readyDoc
	mu        sync.Mutex
	turns     int
	last      *Message
	lastID    string
	messages  []Message
	pending   string
	errText   string
	state     string
	closed    bool
	updatedAt time.Time
}

type readyDoc struct {
	URL       string `json:"url"`
	SessionID string `json:"sessionID"`
	PID       int    `json:"pid"`
	Model     string `json:"model"`
}

func newSession(config Config, target Target, dir string) (*Session, error) {
	if !config.Assistant.Enabled {
		return nil, errors.New("assistant is not enabled")
	}
	if config.Assistant.Access == "read-only" {
		return nil, errors.New("read-only assistant access is not implemented")
	}
	request, err := LoadRequest(target)
	if err != nil {
		return nil, err
	}
	role, err := os.ReadFile(config.Assistant.RoleDocument)
	if err != nil {
		return nil, fmt.Errorf("%w: role document %s: %v", ErrConfig, config.Assistant.RoleDocument, err)
	}
	instructions, err := WriteInstructions(filepath.Join(dir, "instructions"), config.Assistant.Role, role)
	if err != nil {
		return nil, err
	}
	promptPath := filepath.Join(dir, "prompt.txt")
	if err := os.WriteFile(promptPath, []byte(BuildPrompt(target)), 0o600); err != nil {
		return nil, fmt.Errorf("write assistant prompt: %w", err)
	}
	options, err := request.BuildOptions(config, target, dir, instructions, promptPath)
	if err != nil {
		return nil, err
	}
	launchPath := filepath.Join(dir, "launch.json")
	launchRaw, err := json.MarshalIndent(map[string]any{
		"version": 1, "options": options, "parameters": map[string]any{},
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(launchPath, append(launchRaw, '\n'), 0o600); err != nil {
		return nil, fmt.Errorf("write assistant launch: %w", err)
	}
	password, err := randomPassword()
	if err != nil {
		return nil, err
	}
	session := &Session{
		config: config, target: target, dir: dir, sessionID: filepath.Base(dir),
		request: request, launch: launchPath, ready: filepath.Join(dir, "ready.json"),
		password: password, done: make(chan error, 1),
		client: &http.Client{Timeout: 15 * time.Second},
		state:  "starting", updatedAt: time.Now().UTC(),
	}
	session.appendConversation(map[string]any{"role": "question", "text": target.Question})
	return session, nil
}

func (s *Session) start() error {
	binary := strings.TrimSpace(s.config.Assistant.Klipspringer)
	if binary == "" {
		binary = "klipspringer"
	}
	logPath := filepath.Join(s.dir, "supervisor.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open assistant supervisor log: %w", err)
	}
	s.log = logFile
	cmd := exec.Command(binary, "run", "--run-config", s.launch)
	cmd.Dir = s.request.ProjectDirectory
	cmd.Env = assistantEnvironment(os.Environ(), s.password)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return fmt.Errorf("start assistant: %w", err)
	}
	s.cmd = cmd
	go func() { s.done <- cmd.Wait() }()
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		info, err := readReady(s.ready)
		if err == nil {
			s.mu.Lock()
			s.info = info
			s.state = "ready"
			s.updatedAt = time.Now().UTC()
			s.mu.Unlock()
			return nil
		}
		select {
		case err := <-s.done:
			return fmt.Errorf("assistant exited before ready: %v%s", err, logTail(logPath))
		case <-time.After(100 * time.Millisecond):
		}
	}
	return fmt.Errorf("assistant did not become ready within 90s%s", logTail(logPath))
}

// Steer delivers one user message into the running session.
func (s *Session) Steer(ctx context.Context, text string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("assistant message is empty")
	}
	body, _ := json.Marshal(map[string]any{"text": text, "delivery": "queue"})
	response, err := s.api(ctx, http.MethodPost, "/api/session/"+url.PathEscape(s.info.SessionID)+"/prompt", body)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("assistant prompt failed (HTTP %d)", response.StatusCode)
	}
	s.appendConversation(map[string]any{"role": "user", "text": text})
	return nil
}

// NextTurn waits for a new completed assistant message and records it.
func (s *Session) NextTurn(ctx context.Context) (Message, error) {
	limit := s.config.Assistant.TurnLimit()
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		turn, id, pending, err := s.readTurn(ctx)
		if err != nil {
			return Message{}, err
		}
		if !pending && id != "" {
			s.mu.Lock()
			s.lastID = id
			s.last = &turn
			s.messages = append(s.messages, turn)
			s.pending = ""
			s.errText = ""
			s.state = "idle"
			s.updatedAt = time.Now().UTC()
			s.mu.Unlock()
			s.appendConversation(map[string]any{
				"role": "assistant", "text": turn.Text, "options": turn.Options, "messageId": id,
			})
			return turn, nil
		}
		select {
		case <-ctx.Done():
			return Message{}, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return Message{}, fmt.Errorf("assistant did not answer within %s", limit)
}

func (s *Session) readTurn(ctx context.Context) (Message, string, bool, error) {
	s.mu.Lock()
	since := s.lastID
	s.mu.Unlock()
	response, err := s.api(ctx, http.MethodGet, "/api/session/"+url.PathEscape(s.info.SessionID)+"/message?limit=32&order=desc&type=assistant", nil)
	if err != nil {
		return Message{}, "", true, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Message{}, "", true, fmt.Errorf("assistant message read failed (HTTP %d)", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 16<<20))
	if err != nil {
		return Message{}, "", true, err
	}
	var page struct {
		Data []struct {
			ID      string `json:"id"`
			Type    string `json:"type"`
			Finish  string `json:"finish"`
			Text    string `json:"text"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return Message{}, "", true, fmt.Errorf("assistant messages are not JSON: %v", err)
	}
	if len(page.Data) == 0 {
		return Message{}, "", true, nil
	}
	newest := page.Data[0]
	text := strings.TrimSpace(newest.Text)
	if text == "" {
		for _, part := range newest.Content {
			if part.Type == "text" {
				text += part.Text
			}
		}
		text = strings.TrimSpace(text)
	}
	switch newest.Finish {
	case "", "tool-calls":
		return Message{}, newest.ID, true, nil
	case "stop":
		if text == "" {
			return Message{}, "", true, errors.New("assistant completed a turn without text")
		}
		if newest.ID == since {
			return Message{}, newest.ID, true, nil
		}
		turn := ParseTurn(text)
		return Message{ID: newest.ID, Role: "assistant", Text: turn.Message, Options: turn.Options}, newest.ID, false, nil
	case "length":
		return Message{}, "", true, errors.New("assistant turn was truncated at the model output limit")
	case "error":
		return Message{}, "", true, errors.New("assistant turn ended with an error")
	default:
		return Message{}, "", true, fmt.Errorf("assistant turn ended with finish=%q", newest.Finish)
	}
}

func (s *Session) api(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(s.info.URL, "/")+path, reader)
	if err != nil {
		return nil, err
	}
	request.SetBasicAuth("opencode", s.password)
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	return s.client.Do(request)
}

// Close stops the assistant and its children.
func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.state = "stopped"
	s.pending = ""
	s.updatedAt = time.Now().UTC()
	s.mu.Unlock()
	if s.log != nil {
		defer s.log.Close()
	}
	if s.cmd == nil || s.cmd.Process == nil {
		return nil
	}
	_ = s.cmd.Process.Signal(os.Interrupt)
	select {
	case <-s.done:
	case <-time.After(10 * time.Second):
		_ = s.cmd.Process.Kill()
		<-s.done
	}
	return nil
}

// Active reports whether the session has not been closed. It covers a session
// that is still starting as well as one whose supervisor process is running.
func (s *Session) Active() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed
}

// Alive reports whether the supervisor process is still running.
func (s *Session) Alive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed && s.cmd != nil && s.cmd.Process != nil && s.cmd.ProcessState == nil
}

// Busy reports whether the session is waiting for an assistant turn.
func (s *Session) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == "starting" || s.state == "thinking"
}

// Turns returns the number of user turns sent.
func (s *Session) Turns() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turns
}

func (s *Session) status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := Status{
		SessionID: s.sessionID, Ticket: s.target.Ticket, Issue: s.target.Issue, Step: s.target.Step,
		CorrelationID: s.target.CorrelationID, State: s.state,
		Pending: s.pending, Error: s.errText,
		Messages: append([]Message(nil), s.messages...),
		Turns:    s.turns, MaxTurns: s.config.Assistant.MaxTurns,
		PID: s.info.PID, UpdatedAt: s.updatedAt.UTC().Format(time.RFC3339Nano),
	}
	return status
}

func (s *Session) setPending(pending string) {
	s.mu.Lock()
	s.pending = pending
	s.errText = ""
	s.state = "thinking"
	s.updatedAt = time.Now().UTC()
	s.mu.Unlock()
}

func (s *Session) setError(err error) {
	s.mu.Lock()
	s.pending = ""
	if err != nil {
		s.errText = err.Error()
	}
	s.state = "error"
	s.updatedAt = time.Now().UTC()
	s.mu.Unlock()
}

func (s *Session) addTurn() {
	s.mu.Lock()
	s.turns++
	s.mu.Unlock()
}

func (s *Session) appendConversation(row map[string]any) {
	row["v"] = 1
	row["ts"] = time.Now().UTC().Format(time.RFC3339Nano)
	raw, err := json.Marshal(row)
	if err != nil {
		return
	}
	file, err := os.OpenFile(filepath.Join(s.dir, "conversation.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, _ = file.Write(append(raw, '\n'))
	_ = file.Close()
}

func readReady(path string) (readyDoc, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return readyDoc{}, err
	}
	var info readyDoc
	if err := json.Unmarshal(raw, &info); err != nil {
		return readyDoc{}, err
	}
	if strings.TrimSpace(info.URL) == "" || strings.TrimSpace(info.SessionID) == "" || info.PID <= 0 {
		return readyDoc{}, errors.New("ready file carries no url, sessionID and pid")
	}
	return info, nil
}

// assistantEnvironment sets the one password Klipspringer reads, replacing any
// inherited value rather than leaving two keys for the child to choose between.
func assistantEnvironment(environment []string, password string) []string {
	out := make([]string, 0, len(environment)+1)
	for _, entry := range environment {
		if strings.HasPrefix(entry, "KLIP_OPENCODE_PASSWORD=") {
			continue
		}
		out = append(out, entry)
	}
	return append(out, "KLIP_OPENCODE_PASSWORD="+password)
}

func randomPassword() (string, error) {
	var data [32]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(data[:]), nil
}

func logTail(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return ""
	}
	const window = 8 << 10
	offset := info.Size() - window
	if offset < 0 {
		offset = 0
	}
	if _, err := file.Seek(offset, 0); err != nil {
		return ""
	}
	data, _ := io.ReadAll(file)
	text := strings.TrimSpace(string(data))
	if len(text) > 2000 {
		text = text[len(text)-2000:]
	}
	if text == "" {
		return ""
	}
	return "\n" + text
}
