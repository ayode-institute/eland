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
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client delivers notification packets to one OpenCode session using its
// synthetic-message endpoint.
type Client struct {
	baseURL   *url.URL
	sessionID string
	password  string
	http      *http.Client
}

func NewClient(config Config) (*Client, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	if !config.Enabled {
		return nil, fmt.Errorf("opencode session notifications are disabled")
	}
	password, err := ReadPasswordFile(config.PasswordFile)
	if err != nil {
		return nil, err
	}
	baseURL, err := url.Parse(strings.TrimSpace(config.ServerURL))
	if err != nil {
		return nil, fmt.Errorf("parse serverUrl: %w", err)
	}
	return &Client{
		baseURL: baseURL, sessionID: config.SessionID, password: password,
		http: &http.Client{Timeout: 15 * time.Second},
	}, nil
}

type syntheticMessage struct {
	ID          string         `json:"id"`
	Text        string         `json:"text"`
	Description string         `json:"description,omitempty"`
	Metadata    map[string]any `json:"metadata,omitempty"`
}

func (client *Client) Deliver(ctx context.Context, event Event) error {
	if client == nil {
		return fmt.Errorf("notification client is nil")
	}
	if err := event.Validate(); err != nil {
		return err
	}
	packet, err := json.Marshal(event)
	if err != nil {
		return err
	}
	description := event.Type
	if strings.TrimSpace(event.Issue) != "" {
		description += " " + event.Issue
	}
	payload := syntheticMessage{
		ID: SyntheticMessageID(event.EventID), Text: string(packet), Description: description,
		Metadata: map[string]any{
			"source": "eland", "eventId": event.EventID, "type": event.Type,
			"issue": event.Issue, "ticket": event.Ticket,
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	target := *client.baseURL
	target.Path = strings.TrimRight(target.Path, "/") + "/api/session/" + url.PathEscape(client.sessionID) + "/synthetic"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.SetBasicAuth("opencode", client.password)
	response, err := client.http.Do(request)
	if err != nil {
		return fmt.Errorf("deliver notification: %w", err)
	}
	defer response.Body.Close()
	responseBody, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		detail := strings.TrimSpace(string(responseBody))
		if len(detail) > 400 {
			detail = detail[:400]
		}
		return fmt.Errorf("OpenCode notification failed: HTTP %d %s", response.StatusCode, detail)
	}
	return nil
}

func SyntheticMessageID(eventID string) string {
	var builder strings.Builder
	builder.WriteString("msg_")
	for _, r := range eventID {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			builder.WriteRune(r)
		default:
			builder.WriteRune('_')
		}
	}
	return builder.String()
}
