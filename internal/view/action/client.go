// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package action submits one operator decision action to Eland's queue. Eland
// owns authority validation, the decision record, route-authoring prompts and
// every queue transition; Oribi only forwards the operator's choice.
package action

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/ayode-institute/eland/internal/view/elandmcp"
)

// Request is one operator action on a bare decision suspension.
type Request struct {
	Ticket       uint64
	Action       string
	AuthorizedBy string
	Reason       string
	DecidedAt    string
	Outcome      string
	Instructions string
}

// Result is Eland's readable summary and structured ticket result.
type Result struct {
	Summary    string
	Structured json.RawMessage
}

// Client calls Eland's loopback MCP endpoint.
type Client struct {
	client *elandmcp.Client
}

// New returns a client for one Eland MCP endpoint.
func New(endpoint string) (*Client, error) {
	client, err := elandmcp.New(endpoint)
	if err != nil {
		return nil, err
	}
	return &Client{client: client}, nil
}

// Decide submits one decision action through decide_queue_entry.
func (c *Client) Decide(ctx context.Context, request Request) (Result, error) {
	arguments := map[string]any{
		"ticket": request.Ticket, "action": request.Action,
		"authorized_by": request.AuthorizedBy, "reason": request.Reason,
	}
	for field, value := range map[string]string{
		"decided_at": request.DecidedAt, "outcome": request.Outcome, "instructions": request.Instructions,
	} {
		if strings.TrimSpace(value) != "" {
			arguments[field] = value
		}
	}
	result, err := c.client.Call(ctx, "decide_queue_entry", arguments)
	if err != nil {
		return Result{}, err
	}
	return Result{Summary: result.Summary, Structured: result.Structured}, nil
}
