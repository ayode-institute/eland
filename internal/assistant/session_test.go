// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSessionReadsATurnAndSteers(t *testing.T) {
	var steered map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		user, password, ok := request.BasicAuth()
		if !ok || user != "opencode" || password != "secret" {
			writer.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/message"):
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte(`{"data":[{"id":"msg_1","type":"assistant","finish":"stop","text":"{\"message\":\"Two choices.\",\"options\":[{\"label\":\"One\",\"answer\":\"Answer one\"}]}"}]}`))
		case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/prompt"):
			_ = json.NewDecoder(request.Body).Decode(&steered)
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte(`{"id":"msg_user"}`))
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	session := &Session{
		config: Config{Assistant: AssistantConfig{TurnTimeout: "1s"}},
		dir:    dir, password: "secret", client: server.Client(),
		info: readyDoc{URL: server.URL, SessionID: "ses_1"},
	}
	turn, err := session.NextTurn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if turn.Text != "Two choices." || len(turn.Options) != 1 || turn.Options[0].Answer != "Answer one" {
		t.Fatalf("turn = %+v", turn)
	}
	if err := session.Steer(context.Background(), "Why this one?"); err != nil {
		t.Fatal(err)
	}
	if steered["text"] != "Why this one?" || steered["delivery"] != "queue" {
		t.Fatalf("steer body = %+v", steered)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "conversation.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, `"role":"assistant"`) || !strings.Contains(text, `"role":"user"`) {
		t.Fatalf("conversation = %s", text)
	}
}

func TestSessionDoesNotReuseThePreviousTurn(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"data":[{"id":"msg_1","type":"assistant","finish":"stop","text":"{\"message\":\"old\"}"}]}`))
	}))
	defer server.Close()
	session := &Session{
		config: Config{Assistant: AssistantConfig{TurnTimeout: "200ms"}},
		dir:    t.TempDir(), password: "secret", client: server.Client(),
		info: readyDoc{URL: server.URL, SessionID: "ses_1"}, lastID: "msg_1",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if _, err := session.NextTurn(ctx); err == nil {
		t.Fatal("the previous turn was returned as a new answer")
	}
}
