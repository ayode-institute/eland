// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package elandmcp is Oribi's loopback client for Eland's MCP endpoint. Oribi
// reads the registry directly and sends only operator actions through Eland.
package elandmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ProtocolVersion is the MCP version Eland speaks.
const ProtocolVersion = "2025-06-18"

// Result is Eland's readable summary and structured tool result.
type Result struct {
	Summary    string
	Structured json.RawMessage
}

// Client calls one Eland MCP endpoint. The endpoint is loopback only: the MCP
// surface has no authentication and can resume work or start an assistant.
type Client struct {
	endpoint string
	http     *http.Client
}

// New returns a client for one Eland MCP endpoint. A base URL without a path is
// accepted and gets /mcp; any other path is refused.
func New(endpoint string) (*Client, error) {
	normalized, err := normalizeEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	return &Client{endpoint: normalized, http: &http.Client{Timeout: 30 * time.Second}}, nil
}

// Endpoint returns the normalized loopback endpoint.
func (c *Client) Endpoint() string { return c.endpoint }

// normalizeEndpoint requires a loopback HTTP endpoint and resolves its path.
func normalizeEndpoint(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		value = "http://127.0.0.1:18090/mcp"
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return "", fmt.Errorf("eland URL %q: %w", value, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("eland URL %q must use http or https", value)
	}
	if parsed.User != nil {
		return "", fmt.Errorf("eland URL %q must not carry credentials", value)
	}
	host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if host == "" {
		return "", fmt.Errorf("eland URL %q has no host", value)
	}
	if host != "localhost" {
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			return "", fmt.Errorf("eland URL %q must be loopback; the MCP surface is local", value)
		}
	}
	switch parsed.Path {
	case "", "/":
		parsed.Path = "/mcp"
	case "/mcp":
	default:
		return "", fmt.Errorf("eland URL %q must name /mcp", value)
	}
	parsed.RawQuery, parsed.Fragment = "", ""
	return parsed.String(), nil
}

// Call invokes one MCP tool and returns its readable summary and structured
// content. A tool error is returned verbatim so the operator sees the refusal.
func (c *Client) Call(ctx context.Context, name string, arguments map[string]any) (Result, error) {
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": arguments},
	})
	if err != nil {
		return Result{}, err
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return Result{}, err
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("MCP-Protocol-Version", ProtocolVersion)
	response, err := c.http.Do(httpRequest)
	if err != nil {
		return Result{}, fmt.Errorf("call eland: %w", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return Result{}, fmt.Errorf("read eland response: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		return Result{}, fmt.Errorf("eland returned HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(body)))
	}
	var rpc struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &rpc); err != nil {
		return Result{}, fmt.Errorf("decode eland response: %w", err)
	}
	if rpc.Error != nil {
		return Result{}, fmt.Errorf("eland error %d: %s", rpc.Error.Code, rpc.Error.Message)
	}
	var tool struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StructuredContent json.RawMessage `json:"structuredContent"`
		IsError           bool            `json:"isError"`
	}
	if err := json.Unmarshal(rpc.Result, &tool); err != nil {
		return Result{}, fmt.Errorf("decode eland tool result: %w", err)
	}
	text := make([]string, 0, len(tool.Content))
	for _, item := range tool.Content {
		if item.Type == "text" && strings.TrimSpace(item.Text) != "" {
			text = append(text, item.Text)
		}
	}
	summary := strings.Join(text, "\n")
	if tool.IsError {
		if summary == "" {
			summary = "eland refused the call"
		}
		return Result{}, fmt.Errorf("%s", summary)
	}
	return Result{Summary: summary, Structured: tool.StructuredContent}, nil
}
