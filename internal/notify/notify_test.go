// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWriterPublishesOneSecureJSONPacket(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "daemon-notification")
	now := time.Date(2026, 12, 29, 16, 0, 0, 0, time.UTC)
	writer := NewWriter(dir)
	writer.now = func() time.Time { return now }
	writer.random = bytes.NewReader([]byte{1, 2, 3, 4, 5, 6, 7, 8})
	event := Event{
		Version: EventVersion, Type: EventCompleted, Issue: "owner/project#1", Ticket: 42,
		Kind: "route", State: "closed", StateKind: "terminal", Summary: "issue completed: delivered",
		Details: map[string]any{"terminal": map[string]any{"outcome": "delivered", "delivered": true}},
		Refs:    map[string]string{"log": "/tmp/route.log"},
	}
	path, err := writer.Write(event)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("event mode = %o, want 600", got)
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("dir mode = %o, want 700", got)
	}
	if strings.Contains(filepath.Base(path), "..") || !strings.HasSuffix(path, ".json") {
		t.Fatalf("path = %q", path)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got Event
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode event: %v", err)
	}
	if got.EventID == "" || got.EventID != strings.TrimSuffix(filepath.Base(path), ".json") {
		t.Fatalf("event id %q does not match file %q", got.EventID, path)
	}
	if got.OccurredAt != now.Format(time.RFC3339Nano) || got.Type != EventCompleted || got.Ticket != 42 {
		t.Fatalf("event = %+v", got)
	}
}

func TestEventValidationRefusesUnsafeOrUnknownPackets(t *testing.T) {
	valid := Event{Version: EventVersion, EventID: "evt_1", OccurredAt: "2026-12-29T16:00:00Z", Type: EventBlocked}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid event: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*Event)
		want   string
	}{
		{"version", func(e *Event) { e.Version = 2 }, "version"},
		{"unsafe id", func(e *Event) { e.EventID = "../escape" }, "safe file name"},
		{"empty occurrence", func(e *Event) { e.OccurredAt = "" }, "occurredAt"},
		{"bad time", func(e *Event) { e.OccurredAt = "not-a-time" }, "not RFC3339"},
		{"unknown type", func(e *Event) { e.Type = "issue.mystery" }, "not recognized"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			event := valid
			test.mutate(&event)
			err := event.Validate()
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Validate = %v, want %q", err, test.want)
			}
		})
	}
}

func TestConfigRoundTripAndValidation(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	path, err := DefaultConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(xdg, "eland", "opencode", "config.json") {
		t.Fatalf("config path = %q", path)
	}
	passwordFile := filepath.Join(t.TempDir(), "service.json")
	if err := os.WriteFile(passwordFile, []byte(`{"password":"secret"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	config := Config{Version: 1, Enabled: true, SessionID: "ses_fixture", ServerURL: "http://127.0.0.1:49374", PasswordFile: passwordFile}
	written, err := WriteConfig(path, config)
	if err != nil {
		t.Fatalf("WriteConfig: %v", err)
	}
	if written.UpdatedAt == "" {
		t.Fatal("WriteConfig did not set updatedAt")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("config mode = %o, want 600", info.Mode().Perm())
	}
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.SessionID != config.SessionID || loaded.ServerURL != config.ServerURL || loaded.PasswordFile != passwordFile || !loaded.Enabled {
		t.Fatalf("loaded config = %+v", loaded)
	}
	password, err := ReadPasswordFile(passwordFile)
	if err != nil || password != "secret" {
		t.Fatalf("password = %q, %v", password, err)
	}
	plain := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(plain, []byte("raw-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	password, err = ReadPasswordFile(plain)
	if err != nil || password != "raw-secret" {
		t.Fatalf("plain password = %q, %v", password, err)
	}

	bad := []Config{
		{Version: 2, Enabled: true, SessionID: "ses_x", ServerURL: "http://127.0.0.1:1", PasswordFile: passwordFile},
		{Version: 1, Enabled: true, ServerURL: "http://127.0.0.1:1", PasswordFile: passwordFile},
		{Version: 1, Enabled: true, SessionID: "ses_x", ServerURL: "http://example.com:1", PasswordFile: passwordFile},
		{Version: 1, Enabled: true, SessionID: "ses_x", ServerURL: "ftp://127.0.0.1:1", PasswordFile: passwordFile},
		{Version: 1, Enabled: true, SessionID: "ses_x", ServerURL: "http://127.0.0.1:1"},
	}
	for index, candidate := range bad {
		if err := candidate.Validate(); err == nil {
			t.Fatalf("bad config %d passed validation", index)
		}
	}
	invalidPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(invalidPath, []byte(`{"version":1,"enabled":true,"sessionId":"ses_x","serverUrl":"http://127.0.0.1:1","passwordFile":"/tmp/p","unknown":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(invalidPath); err == nil {
		t.Fatal("unknown config field was accepted")
	}
}

func TestClientDeliversSyntheticJSONPacket(t *testing.T) {
	var gotAuthUser, gotAuthPassword, gotPath string
	var got syntheticMessage
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		gotPath = request.URL.Path
		gotAuthUser, gotAuthPassword, _ = request.BasicAuth()
		raw, _ := io.ReadAll(request.Body)
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"data":{"id":"msg_x"}}`))
	}))
	defer server.Close()
	passwordFile := filepath.Join(t.TempDir(), "service.json")
	if err := os.WriteFile(passwordFile, []byte(`{"password":"secret"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(Config{Version: 1, Enabled: true, SessionID: "ses_fixture", ServerURL: server.URL, PasswordFile: passwordFile})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	event := Event{Version: EventVersion, EventID: "evt_test_1", OccurredAt: "2026-12-29T16:00:00Z", Type: EventHumanAttention, Issue: "owner/project#1", Ticket: 7, Summary: "needs human attention"}
	if err := client.Deliver(context.Background(), event); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if gotPath != "/api/session/ses_fixture/synthetic" {
		t.Fatalf("path = %q", gotPath)
	}
	if gotAuthUser != "opencode" || gotAuthPassword != "secret" {
		t.Fatalf("auth = %q/%q", gotAuthUser, gotAuthPassword)
	}
	if got.ID != "msg_evt_test_1" || !strings.HasPrefix(got.ID, "msg_") {
		t.Fatalf("message id = %q", got.ID)
	}
	var packet Event
	if err := json.Unmarshal([]byte(got.Text), &packet); err != nil {
		t.Fatalf("text is not the JSON packet: %v", err)
	}
	if packet.EventID != event.EventID || packet.Type != event.Type {
		t.Fatalf("packet = %+v", packet)
	}
	if got.Metadata["source"] != "eland" || got.Metadata["eventId"] != event.EventID {
		t.Fatalf("metadata = %+v", got.Metadata)
	}
	if got.Description != "issue.human_attention owner/project#1" {
		t.Fatalf("description = %q", got.Description)
	}
}

func TestClientReportsNon2xxWithoutDeletingValue(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Error(writer, "session unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	passwordFile := filepath.Join(t.TempDir(), "service.json")
	if err := os.WriteFile(passwordFile, []byte(`{"password":"secret"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(Config{Version: 1, Enabled: true, SessionID: "ses_fixture", ServerURL: server.URL, PasswordFile: passwordFile})
	if err != nil {
		t.Fatal(err)
	}
	event := Event{Version: EventVersion, EventID: "evt_test_2", OccurredAt: "2026-12-29T16:00:00Z", Type: EventCompleted}
	err = client.Deliver(context.Background(), event)
	if err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("Deliver = %v, want HTTP 503 refusal", err)
	}
}

func TestProcessPendingDeliversDeletesAndDropsStale(t *testing.T) {
	delivered := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		delivered++
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte(`{"data":{}}`))
	}))
	defer server.Close()
	passwordFile := filepath.Join(t.TempDir(), "service.json")
	if err := os.WriteFile(passwordFile, []byte(`{"password":"secret"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	config := Config{Version: 1, Enabled: true, SessionID: "ses_fixture", ServerURL: server.URL, PasswordFile: passwordFile, UpdatedAt: "2026-12-29T15:30:00Z"}
	client, err := NewClient(config)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "daemon-notification")
	writer := NewWriter(dir)
	valid := Event{Version: EventVersion, EventID: "evt_valid", OccurredAt: "2026-12-29T16:01:00Z", Type: EventBlocked, Ticket: 1}
	if _, err := writer.Write(valid); err != nil {
		t.Fatal(err)
	}
	stale := Event{Version: EventVersion, EventID: "evt_stale", OccurredAt: "2026-12-29T15:20:00Z", Type: EventBlocked, Ticket: 2}
	if _, err := writer.Write(stale); err != nil {
		t.Fatal(err)
	}
	malformed := filepath.Join(dir, "evt_bad.json")
	if err := os.WriteFile(malformed, []byte(`{bad`), 0o600); err != nil {
		t.Fatal(err)
	}
	old := Event{Version: EventVersion, EventID: "evt_old", OccurredAt: "2026-12-29T15:31:00Z", Type: EventBlocked, Ticket: 3}
	if _, err := writer.Write(old); err != nil {
		t.Fatal(err)
	}
	result := ProcessPending(context.Background(), dir, config, client, time.Date(2026, 12, 29, 16, 10, 0, 0, time.UTC), 30*time.Minute)
	if len(result.Errors) != 0 {
		t.Fatalf("errors = %v", result.Errors)
	}
	if result.Delivered != 1 || result.Dropped != 3 {
		t.Fatalf("result = %+v, want 1 delivered and 3 dropped", result)
	}
	if delivered != 1 {
		t.Fatalf("delivered = %d, want 1", delivered)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("remaining entries = %v", entries)
	}
}

func TestProcessPendingKeepsPacketOnDeliveryFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Error(writer, "down", http.StatusBadGateway)
	}))
	defer server.Close()
	passwordFile := filepath.Join(t.TempDir(), "service.json")
	if err := os.WriteFile(passwordFile, []byte(`{"password":"secret"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	config := Config{Version: 1, Enabled: true, SessionID: "ses_fixture", ServerURL: server.URL, PasswordFile: passwordFile, UpdatedAt: "2026-12-29T15:00:00Z"}
	client, err := NewClient(config)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "daemon-notification")
	path, err := NewWriter(dir).Write(Event{Version: EventVersion, EventID: "evt_keep", OccurredAt: "2026-12-29T16:00:00Z", Type: EventResumed})
	if err != nil {
		t.Fatal(err)
	}
	result := ProcessPending(context.Background(), dir, config, client, time.Date(2026, 12, 29, 16, 1, 0, 0, time.UTC), time.Hour)
	if len(result.Errors) != 1 || result.Delivered != 0 || result.Dropped != 0 {
		t.Fatalf("result = %+v", result)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("failed packet was removed: %v", err)
	}
	if !errors.Is(result.Errors[0], context.Canceled) && !strings.Contains(result.Errors[0].Error(), "502") {
		t.Fatalf("error = %v", result.Errors[0])
	}
}
