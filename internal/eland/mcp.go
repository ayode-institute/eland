// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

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
)

const (
	mcpProtocolVersion    = "2025-06-18"
	maxMCPRequestBodySize = 4 << 20
)

type mcpHandler struct {
	controller *Controller
	hartebeest *HartebeestController
}

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type mcpContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpToolResult struct {
	Content           []mcpContent `json:"content"`
	StructuredContent any          `json:"structuredContent,omitempty"`
	IsError           bool         `json:"isError,omitempty"`
}

type mcpToolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// NewMCPHandler returns the index and MCP JSON-RPC endpoints.
func NewMCPHandler(controller *Controller, hartebeest *HartebeestController) http.Handler {
	server := &mcpHandler{controller: controller, hartebeest: hartebeest}
	mux := http.NewServeMux()
	mux.HandleFunc("/", server.index)
	mux.HandleFunc("/mcp", server.mcp)
	return mux
}

// MCPProtocolVersion is the version this server speaks.
func MCPProtocolVersion() string { return mcpProtocolVersion }

func (server *mcpHandler) index(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	writeJSON(responseWriter, http.StatusOK, map[string]any{
		"name":        "eland",
		"version":     Version,
		"mode":        "mcp-http",
		"endpoint":    "/mcp",
		"transport":   "http",
		"sassabyRoot": server.controller.monitor.cfg.Root,
	})
}

func (server *mcpHandler) mcp(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		responseWriter.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	setMCPResponseHeaders(responseWriter)
	if !isAllowedMCPOrigin(request.Header.Get("Origin")) {
		writeRPCResponse(responseWriter, http.StatusForbidden, jsonRPCResponse{
			JSONRPC: "2.0",
			Error:   &jsonRPCError{Code: -32600, Message: "forbidden origin"},
		})
		return
	}
	body, err := io.ReadAll(io.LimitReader(request.Body, maxMCPRequestBodySize+1))
	if err != nil || len(body) > maxMCPRequestBodySize {
		writeRPCResponse(responseWriter, http.StatusBadRequest, jsonRPCResponse{
			JSONRPC: "2.0",
			Error:   &jsonRPCError{Code: -32700, Message: "invalid request body"},
		})
		return
	}
	var rpc jsonRPCRequest
	if err := json.Unmarshal(body, &rpc); err != nil || rpc.JSONRPC != "2.0" || strings.TrimSpace(rpc.Method) == "" {
		writeRPCResponse(responseWriter, http.StatusBadRequest, jsonRPCResponse{
			JSONRPC: "2.0",
			Error:   &jsonRPCError{Code: -32700, Message: "invalid JSON-RPC request"},
		})
		return
	}
	if err := validateMCPProtocolVersion(request, rpc.Method); err != nil {
		writeRPCResponse(responseWriter, http.StatusBadRequest, jsonRPCResponse{
			JSONRPC: "2.0", ID: rpc.ID,
			Error: &jsonRPCError{Code: -32600, Message: err.Error()},
		})
		return
	}
	response, status, hasResponse := server.dispatch(request.Context(), rpc)
	if !hasResponse {
		responseWriter.WriteHeader(status)
		return
	}
	writeRPCResponse(responseWriter, status, response)
}

func (server *mcpHandler) dispatch(ctx context.Context, request jsonRPCRequest) (jsonRPCResponse, int, bool) {
	switch request.Method {
	case "initialize":
		return jsonRPCResponse{
			JSONRPC: "2.0", ID: request.ID,
			Result: map[string]any{
				"protocolVersion": mcpProtocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{
					"name": "eland", "version": Version,
					"sassabyRoot": server.controller.monitor.cfg.Root,
				},
			},
		}, http.StatusOK, true
	case "notifications/initialized":
		return jsonRPCResponse{}, http.StatusAccepted, false
	case "ping":
		return jsonRPCResponse{JSONRPC: "2.0", ID: request.ID, Result: map[string]any{}}, http.StatusOK, true
	case "tools/list":
		return jsonRPCResponse{
			JSONRPC: "2.0", ID: request.ID,
			Result: map[string]any{"tools": mcpTools()},
		}, http.StatusOK, true
	case "tools/call":
		result, err := server.call(ctx, request.Params)
		if err != nil {
			return jsonRPCResponse{
				JSONRPC: "2.0", ID: request.ID,
				Error: &jsonRPCError{Code: -32602, Message: err.Error()},
			}, http.StatusOK, true
		}
		return jsonRPCResponse{JSONRPC: "2.0", ID: request.ID, Result: result}, http.StatusOK, true
	default:
		return jsonRPCResponse{
			JSONRPC: "2.0", ID: request.ID,
			Error: &jsonRPCError{Code: -32601, Message: "method not found"},
		}, http.StatusNotFound, true
	}
}

func (server *mcpHandler) call(ctx context.Context, raw json.RawMessage) (mcpToolResult, error) {
	var call mcpToolCallParams
	if len(bytes.TrimSpace(raw)) == 0 {
		return mcpToolResult{}, fmt.Errorf("tools/call needs params")
	}
	if err := json.Unmarshal(raw, &call); err != nil || strings.TrimSpace(call.Name) == "" {
		return mcpToolResult{}, fmt.Errorf("tools/call needs a tool name")
	}
	switch call.Name {
	case "list_state":
		if err := noArguments(call.Arguments); err != nil {
			return mcpToolResult{}, err
		}
		state := server.controller.State()
		state.Hartebeest = server.hartebeest.State()
		return toolResult(
			fmt.Sprintf("%d instance(s), %d Hartebeest run(s) under %s", len(state.Instances), len(state.Hartebeest), state.SassabyRoot),
			state,
		), nil
	case "list_instances":
		if err := noArguments(call.Arguments); err != nil {
			return mcpToolResult{}, err
		}
		instances := server.controller.Instances()
		return toolResult(
			fmt.Sprintf("%d running instance(s)", len(instances)),
			map[string]any{"instances": instances},
		), nil
	case "start_instance":
		var arguments struct {
			Run     string `json:"run"`
			Route   string `json:"route"`
			LogPath string `json:"log_path"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		result, err := server.hartebeest.Start(ctx, HartebeestStart{Run: arguments.Run, Route: arguments.Route, LogPath: arguments.LogPath})
		if err != nil {
			return toolResultError("start_instance failed: " + err.Error()), nil
		}
		return toolResult(
			fmt.Sprintf("Started Hartebeest %s for %s (pid %d)", result.Mode, result.Run+result.Route, result.PID),
			result,
		), nil
	case "stop_instances":
		var arguments struct {
			LiveKeys  []string `json:"live_keys"`
			Instances []string `json:"instances"`
			All       bool     `json:"all"`
			Force     bool     `json:"force"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		results, err := server.controller.Stop(ctx, StopRequest{
			LiveKeys: arguments.LiveKeys, Instances: arguments.Instances,
			All: arguments.All, Force: arguments.Force,
		})
		if err != nil {
			return mcpToolResult{}, err
		}
		failed := 0
		for _, result := range results {
			if result.Outcome != "stopped" && result.Outcome != "forced" {
				failed++
			}
		}
		summary := fmt.Sprintf("%d stop result(s)", len(results))
		if failed > 0 {
			summary += fmt.Sprintf(", %d failed", failed)
		}
		return toolResult(summary, map[string]any{"results": results}), nil
	case "stop_runs":
		var arguments struct {
			Runs  []string `json:"runs"`
			All   bool     `json:"all"`
			Force bool     `json:"force"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		results, err := server.hartebeest.Stop(ctx, HartebeestStopRequest{Runs: arguments.Runs, All: arguments.All, Force: arguments.Force})
		if err != nil {
			return mcpToolResult{}, err
		}
		failed := 0
		for _, result := range results {
			if result.Outcome != "stopped" && result.Outcome != "forced" {
				failed++
			}
		}
		summary := fmt.Sprintf("%d Hartebeest stop result(s)", len(results))
		if failed > 0 {
			summary += fmt.Sprintf(", %d failed", failed)
		}
		return toolResult(summary, map[string]any{"results": results}), nil
	default:
		return mcpToolResult{}, fmt.Errorf("unknown tool %q", call.Name)
	}
}

func mcpTools() []mcpTool {
	return []mcpTool{
		{
			Name:        "list_state",
			Description: "Return Eland's full monitor state: daemon configuration, last scan, and every active or managed instance with its verdict, idle time, last action and wake cooldown.",
			InputSchema: emptySchema(),
		},
		{
			Name:        "list_instances",
			Description: "List the running Klipspringer instances from the Sassaby _live claims plus children Eland started. This is not a process-table scan.",
			InputSchema: emptySchema(),
		},
		{
			Name:        "start_instance",
			Description: "Start one Hartebeest instance: resume an existing run, or execute a new accepted route. Hartebeest starts the Klipspringer steps; Eland does not launch Klipspringer directly.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"run":      map[string]any{"type": "string", "description": "Absolute Hartebeest run directory to resume"},
					"route":    map[string]any{"type": "string", "description": "Absolute accepted route file for a new Hartebeest run"},
					"log_path": map[string]any{"type": "string", "description": "Optional absolute path for Hartebeest's stdout and stderr"},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "stop_instances",
			Description: "Gracefully stop one or more Klipspringer steps by live key or instance id, or all of them. Sends SIGINT to the Klipspringer supervisor from the instance's ready file; force sends SIGKILL after the timeout.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"live_keys": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Sassaby _live claim keys to stop"},
					"instances": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Instance ids from list_instances to stop"},
					"all":       map[string]any{"type": "boolean", "description": "Stop every running instance"},
					"force":     map[string]any{"type": "boolean", "description": "Send SIGKILL if SIGINT does not exit within the stop timeout"},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "stop_runs",
			Description: "Stop one or more Hartebeest runs, or all of them. Sends SIGINT so Hartebeest drains its Klipspringer tree; force sends SIGKILL after the timeout.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"runs":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Hartebeest run directories or accepted route paths"},
					"all":   map[string]any{"type": "boolean", "description": "Stop every managed Hartebeest run"},
					"force": map[string]any{"type": "boolean", "description": "Send SIGKILL if SIGINT does not exit within the stop timeout"},
				},
				"additionalProperties": false,
			},
		},
	}
}

func emptySchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}
}

func toolResult(summary string, structured any) mcpToolResult {
	return mcpToolResult{
		Content:           []mcpContent{{Type: "text", Text: summary}},
		StructuredContent: structured,
	}
}

func toolResultError(message string) mcpToolResult {
	return mcpToolResult{
		Content:           []mcpContent{{Type: "text", Text: message}},
		StructuredContent: map[string]any{"error": message},
		IsError:           true,
	}
}

func noArguments(raw json.RawMessage) error {
	var arguments map[string]any
	if err := decodeStrict(raw, &arguments); err != nil {
		return err
	}
	if len(arguments) != 0 {
		return fmt.Errorf("this tool takes no arguments")
	}
	return nil
}

func decodeStrict(raw json.RawMessage, target any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		trimmed = []byte("{}")
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("trailing data after arguments")
	}
	return nil
}

func setMCPResponseHeaders(responseWriter http.ResponseWriter) {
	responseWriter.Header().Set("MCP-Protocol-Version", mcpProtocolVersion)
}

func validateMCPProtocolVersion(request *http.Request, method string) error {
	version := strings.TrimSpace(request.Header.Get("MCP-Protocol-Version"))
	if version == "" {
		if method == "initialize" {
			return nil
		}
		return fmt.Errorf("missing MCP-Protocol-Version header")
	}
	if version != mcpProtocolVersion {
		return fmt.Errorf("unsupported MCP-Protocol-Version: %s", version)
	}
	return nil
}

func isAllowedMCPOrigin(origin string) bool {
	if strings.TrimSpace(origin) == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	if parsed.Host == "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func writeRPCResponse(responseWriter http.ResponseWriter, status int, response jsonRPCResponse) {
	setMCPResponseHeaders(responseWriter)
	responseWriter.Header().Set("Content-Type", "application/json")
	responseWriter.WriteHeader(status)
	_ = json.NewEncoder(responseWriter).Encode(response)
}

func writeJSON(responseWriter http.ResponseWriter, status int, payload any) {
	responseWriter.Header().Set("Content-Type", "application/json")
	responseWriter.WriteHeader(status)
	_ = json.NewEncoder(responseWriter).Encode(payload)
}
