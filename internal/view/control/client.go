// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package control sends pause/resume requests to Eland's loopback MCP endpoint.
// Eland owns target resolution and the Klipspringer/Blesbok control transition;
// Oribi only forwards the operator's request for the selected instance.
package control

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ayode-institute/eland/internal/view/elandmcp"
)

// Request identifies one instance to pause or resume. LiveKey is the Sassaby
// _live claim key; Instance is Eland's instance id fallback when no live key is
// present.
type Request struct {
	LiveKey  string
	Instance string
}

// Result is Eland's readable summary and structured outcome list.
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

// Pause requests pause_instances for one target.
func (c *Client) Pause(ctx context.Context, request Request) (Result, error) {
	return c.call(ctx, "pause_instances", request)
}

// Resume requests resume_instances for one target.
func (c *Client) Resume(ctx context.Context, request Request) (Result, error) {
	return c.call(ctx, "resume_instances", request)
}

func (c *Client) call(ctx context.Context, tool string, request Request) (Result, error) {
	arguments := map[string]any{}
	switch {
	case strings.TrimSpace(request.LiveKey) != "":
		arguments["live_keys"] = []string{request.LiveKey}
	case strings.TrimSpace(request.Instance) != "":
		arguments["instances"] = []string{request.Instance}
	default:
		return Result{}, fmt.Errorf("%s needs a live key or an instance id", tool)
	}
	result, err := c.client.Call(ctx, tool, arguments)
	if err != nil {
		return Result{}, err
	}
	return Result{Summary: result.Summary, Structured: result.Structured}, nil
}
