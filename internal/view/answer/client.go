// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package answer submits a human response to Eland's queue. Oribi reads the
// escalation; Eland validates it, writes the decision and requeues the ticket.
package answer

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/ayode-institute/eland/internal/view/elandmcp"
)

// ProtocolVersion is the MCP version Eland speaks.
const ProtocolVersion = elandmcp.ProtocolVersion

// Request is one human response to a queue ticket.
type Request struct {
	Ticket        uint64
	Decision      string
	Answer        string
	Outcome       string
	AuthorizedBy  string
	Reason        string
	DecidedAt     string
	CorrelationID string
}

// Result is Eland's answer: a readable summary and the structured ticket it
// returned. The caller prints the summary; Structured is for --json.
type Result struct {
	Summary    string
	Structured json.RawMessage
}

// Client calls one Eland MCP endpoint. The endpoint is loopback only: the MCP
// surface has no authentication and can resume work.
type Client struct {
	client   *elandmcp.Client
	endpoint string
}

// New returns a client for one Eland MCP endpoint. A base URL without a path is
// accepted and gets /mcp; any other path is refused.
func New(endpoint string) (*Client, error) {
	client, err := elandmcp.New(endpoint)
	if err != nil {
		return nil, err
	}
	return &Client{client: client, endpoint: client.Endpoint()}, nil
}

// Answer submits one response through answer_queue_entry and returns Eland's
// result. A tool error is returned verbatim so the operator sees the refusal.
func (c *Client) Answer(ctx context.Context, request Request) (Result, error) {
	arguments := map[string]any{
		"ticket": request.Ticket, "decision": request.Decision,
	}
	for field, value := range map[string]string{
		"answer": request.Answer, "outcome": request.Outcome,
		"authorized_by": request.AuthorizedBy, "reason": request.Reason,
		"decided_at": request.DecidedAt, "correlation_id": request.CorrelationID,
	} {
		if strings.TrimSpace(value) != "" {
			arguments[field] = value
		}
	}
	result, err := c.client.Call(ctx, "answer_queue_entry", arguments)
	if err != nil {
		return Result{}, err
	}
	return Result{Summary: result.Summary, Structured: result.Structured}, nil
}
