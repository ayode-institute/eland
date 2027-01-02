// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	jobspkg "github.com/ayode-institute/eland/internal/jobs"
	"github.com/ayode-institute/eland/internal/notify"
	viewpkg "github.com/ayode-institute/eland/internal/view"
)

const (
	mcpProtocolVersion    = "2025-06-18"
	maxMCPRequestBodySize = 4 << 20
)

// dependencyProducerArguments is the nested authoring template accepted by
// queue-enqueue tools for auto-enqueueing a missing dependency producer.
type dependencyProducerArguments struct {
	Title           string `json:"title"`
	Description     string `json:"description"`
	PromptFile      string `json:"prompt_file"`
	Cwd             string `json:"cwd"`
	Config          string `json:"config"`
	Machine         string `json:"machine"`
	StateRoot       string `json:"state_root"`
	ContextFile     string `json:"context_file"`
	SurfaceManifest string `json:"surface_manifest"`
	ProviderID      string `json:"provider_id"`
	Report          string `json:"report"`
	MaxDuration     string `json:"max_duration"`
}

func (a *dependencyProducerArguments) authorRequest(issue string) *AuthorRequest {
	if a == nil {
		return nil
	}
	return &AuthorRequest{
		Issue: issue, Title: a.Title, Description: a.Description,
		PromptFile: a.PromptFile, Cwd: a.Cwd, Config: a.Config, Machine: a.Machine,
		StateRoot: a.StateRoot, ContextFile: a.ContextFile, SurfaceManifest: a.SurfaceManifest,
		ProviderID: a.ProviderID, Report: a.Report, MaxDuration: a.MaxDuration,
	}
}

type mcpHandler struct {
	controller  *Controller
	hartebeest  *HartebeestController
	launchQueue *LaunchQueue
	assistant   *AssistantService
	view        *viewpkg.Service
	jobs        *jobspkg.Scheduler
	queues      *QueueInspector
	limits      *ServerLimits
	limitsPath  string
	cgroupUsage *cgroupUsageSampler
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
func NewMCPHandler(controller *Controller, hartebeest *HartebeestController, launchQueue *LaunchQueue) http.Handler {
	return NewMCPHandlerWithAssistant(controller, hartebeest, launchQueue, nil)
}

// NewMCPHandlerWithAssistant returns the MCP handler with the optional
// Eland-owned assistant session service attached.
func NewMCPHandlerWithAssistant(controller *Controller, hartebeest *HartebeestController, launchQueue *LaunchQueue, assistant *AssistantService) http.Handler {
	return NewMCPHandlerWithJobs(controller, hartebeest, launchQueue, assistant, nil)
}

// NewMCPHandlerWithJobs returns the MCP handler with the optional assistant
// service and operator-scheduled-jobs scheduler attached.
func NewMCPHandlerWithJobs(controller *Controller, hartebeest *HartebeestController, launchQueue *LaunchQueue, assistant *AssistantService, jobs *jobspkg.Scheduler) http.Handler {
	return NewMCPHandlerWithQueues(controller, hartebeest, launchQueue, assistant, jobs, nil)
}

// NewMCPHandlerWithQueues returns the MCP handler with the optional assistant,
// scheduled-jobs and read-only queue inspector attached.
func NewMCPHandlerWithQueues(controller *Controller, hartebeest *HartebeestController, launchQueue *LaunchQueue, assistant *AssistantService, jobs *jobspkg.Scheduler, queues *QueueInspector) http.Handler {
	return NewMCPHandlerWithQueuesAndLimits(controller, hartebeest, launchQueue, assistant, jobs, queues, nil, "")
}

// NewMCPHandlerWithQueuesAndLimits returns the MCP handler with the loaded
// server-limits configuration and its source path attached for the read-only
// get_server_limits view tool.
func NewMCPHandlerWithQueuesAndLimits(controller *Controller, hartebeest *HartebeestController, launchQueue *LaunchQueue, assistant *AssistantService, jobs *jobspkg.Scheduler, queues *QueueInspector, limits *ServerLimits, limitsPath string) http.Handler {
	server := &mcpHandler{
		controller: controller, hartebeest: hartebeest, launchQueue: launchQueue,
		assistant: assistant, jobs: jobs, queues: queues, limits: limits,
		limitsPath: limitsPath, cgroupUsage: newCgroupUsageSampler(defaultCgroupRoot),
	}
	if controller != nil && controller.monitor != nil {
		server.view = viewpkg.NewService(controller.monitor.cfg.Root, controller.monitor.cfg.StorageRoot)
	}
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
		"storageRoot": server.controller.monitor.cfg.StorageRoot,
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
					"storageRoot": server.controller.monitor.cfg.StorageRoot,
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
		state := server.controller.State(ctx)
		state.Hartebeest = server.hartebeest.State()
		if server.launchQueue != nil {
			queue := server.launchQueue.Status()
			state.LaunchQueue = &queue
		}
		return toolResult(renderState(state), state), nil
	case "list_queue":
		if err := noArguments(call.Arguments); err != nil {
			return mcpToolResult{}, err
		}
		if server.launchQueue == nil {
			return toolResultError("launch queue is disabled"), nil
		}
		status := server.launchQueue.Status()
		return toolResult(renderLaunchQueue(status), status), nil
	case "enqueue_run", "enqueue_route":
		var arguments struct {
			Run                string                       `json:"run"`
			Route              string                       `json:"route"`
			Issue              string                       `json:"issue"`
			Priority           int                          `json:"priority"`
			RequiredResources  []string                     `json:"requiredResources"`
			LogPath            string                       `json:"log_path"`
			Operation          string                       `json:"operation"`
			DependsOn          string                       `json:"dependsOn"`
			WakeWhen           string                       `json:"wakeWhen"`
			DependencyProducer *dependencyProducerArguments `json:"dependency_producer"`
			DecisionFile       string                       `json:"decision_file"`
			NewAttempt         bool                         `json:"newAttempt"`
			Reopen             bool                         `json:"reopen"`
			ProviderID         string                       `json:"provider_id"`
			Report             string                       `json:"report"`
			MaxDuration        string                       `json:"max_duration"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		if server.launchQueue == nil {
			return toolResultError("launch queue is disabled"), nil
		}
		request := LaunchRequest{
			Issue: arguments.Issue, Priority: arguments.Priority,
			RequiredResources: arguments.RequiredResources,
			LogPath:           arguments.LogPath, Operation: arguments.Operation,
			DependsOn: arguments.DependsOn, WakeWhen: arguments.WakeWhen,
			DependencyProducer: arguments.DependencyProducer.authorRequest(arguments.DependsOn),
			DecisionFile:       arguments.DecisionFile,
			NewAttempt:         arguments.NewAttempt, Reopen: arguments.Reopen,
			ProviderID: arguments.ProviderID, Report: arguments.Report,
			MaxDuration: arguments.MaxDuration,
		}
		if call.Name == "enqueue_run" {
			request.Kind, request.Path = LaunchKindRun, arguments.Run
		} else {
			request.Kind, request.Path = LaunchKindRoute, arguments.Route
		}
		entry, created, err := server.launchQueue.Enqueue(request)
		if err != nil {
			return toolResultError("enqueue failed: " + err.Error()), nil
		}
		summary := renderLaunchEntry(entry)
		if !created {
			summary = "already queued; " + summary
		}
		return toolResult(summary, entry), nil
	case "enqueue_issue":
		var arguments struct {
			Issue              string                       `json:"issue"`
			Title              string                       `json:"title"`
			Description        string                       `json:"description"`
			PromptFile         string                       `json:"prompt_file"`
			Cwd                string                       `json:"cwd"`
			Config             string                       `json:"config"`
			Machine            string                       `json:"machine"`
			StateRoot          string                       `json:"state_root"`
			ContextFile        string                       `json:"context_file"`
			SurfaceManifest    string                       `json:"surface_manifest"`
			ProviderID         string                       `json:"provider_id"`
			Report             string                       `json:"report"`
			MaxDuration        string                       `json:"max_duration"`
			Priority           int                          `json:"priority"`
			LogPath            string                       `json:"log_path"`
			Operation          string                       `json:"operation"`
			DependsOn          string                       `json:"dependsOn"`
			WakeWhen           string                       `json:"wakeWhen"`
			DependencyProducer *dependencyProducerArguments `json:"dependency_producer"`
			NewAttempt         bool                         `json:"newAttempt"`
			Reopen             bool                         `json:"reopen"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		if server.launchQueue == nil {
			return toolResultError("launch queue is disabled"), nil
		}
		if _, _, ok := splitIssueRef(arguments.Issue); !ok {
			return toolResultError("issue must be a canonical owner/repository#number"), nil
		}
		if !filepath.IsAbs(arguments.PromptFile) || filepath.Clean(arguments.PromptFile) != arguments.PromptFile {
			return toolResultError("prompt_file must be a clean absolute path"), nil
		}
		prompt, err := os.ReadFile(arguments.PromptFile)
		if err != nil {
			return toolResultError("read prompt file: " + err.Error()), nil
		}
		if len(prompt) > 2<<20 {
			return toolResultError("prompt file exceeds 2 MiB"), nil
		}
		sum := sha256.Sum256(prompt)
		operation := strings.TrimSpace(arguments.Operation)
		if operation == "" {
			operation = "prompt:" + hex.EncodeToString(sum[:])
		}
		author := &AuthorRequest{
			Issue: arguments.Issue, Title: arguments.Title, Description: arguments.Description,
			PromptFile: arguments.PromptFile, Cwd: arguments.Cwd,
			Config: arguments.Config, Machine: arguments.Machine, StateRoot: arguments.StateRoot,
			ContextFile: arguments.ContextFile, SurfaceManifest: arguments.SurfaceManifest,
			ProviderID: arguments.ProviderID, Report: arguments.Report, MaxDuration: arguments.MaxDuration,
		}
		entry, created, err := server.launchQueue.Enqueue(LaunchRequest{
			Kind: LaunchKindAuthor, Path: arguments.Cwd, Issue: arguments.Issue,
			Title: arguments.Title, Description: arguments.Description,
			Author: author, ProviderID: arguments.ProviderID, Report: arguments.Report,
			MaxDuration: arguments.MaxDuration, Priority: arguments.Priority,
			LogPath: arguments.LogPath, Operation: operation,
			DependsOn: arguments.DependsOn, WakeWhen: arguments.WakeWhen,
			DependencyProducer: arguments.DependencyProducer.authorRequest(arguments.DependsOn),
			NewAttempt:         arguments.NewAttempt, Reopen: arguments.Reopen,
		})
		if err != nil {
			return toolResultError("enqueue failed: " + err.Error()), nil
		}
		summary := renderLaunchEntry(entry)
		if !created {
			summary = "already queued; " + summary
		}
		return toolResult(summary, entry), nil
	case "answer_queue_entry":
		var arguments struct {
			Ticket        uint64 `json:"ticket"`
			Decision      string `json:"decision"`
			Answer        string `json:"answer"`
			Outcome       string `json:"outcome"`
			AuthorizedBy  string `json:"authorized_by"`
			Reason        string `json:"reason"`
			DecidedAt     string `json:"decided_at"`
			CorrelationID string `json:"correlation_id"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		if server.launchQueue == nil {
			return toolResultError("launch queue is disabled"), nil
		}
		entry, err := server.launchQueue.AnswerQueueEntry(arguments.Ticket, AnswerRequest{
			Decision: arguments.Decision, Answer: arguments.Answer,
			Outcome: arguments.Outcome, AuthorizedBy: arguments.AuthorizedBy,
			Reason: arguments.Reason, DecidedAt: arguments.DecidedAt,
			CorrelationID: arguments.CorrelationID,
		})
		if err != nil {
			return toolResultError("answer failed: " + err.Error()), nil
		}
		return toolResult(renderLaunchEntry(entry), entry), nil
	case "decide_queue_entry":
		var arguments struct {
			Ticket       uint64 `json:"ticket"`
			Action       string `json:"action"`
			AuthorizedBy string `json:"authorized_by"`
			Reason       string `json:"reason"`
			DecidedAt    string `json:"decided_at"`
			Outcome      string `json:"outcome"`
			Instructions string `json:"instructions"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		if server.launchQueue == nil {
			return toolResultError("launch queue is disabled"), nil
		}
		entry, err := server.launchQueue.DecideQueueEntry(arguments.Ticket, DecideRequest{
			Action: arguments.Action, AuthorizedBy: arguments.AuthorizedBy,
			Reason: arguments.Reason, DecidedAt: arguments.DecidedAt,
			Outcome: arguments.Outcome, Instructions: arguments.Instructions,
		})
		if err != nil {
			return toolResultError("decide failed: " + err.Error()), nil
		}
		return toolResult(renderLaunchEntry(entry), entry), nil
	case "migrate_queue_entry":
		var arguments struct {
			Ticket       uint64 `json:"ticket"`
			AuthorizedBy string `json:"authorized_by"`
			Reason       string `json:"reason"`
			DecidedAt    string `json:"decided_at"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		if server.launchQueue == nil {
			return toolResultError("launch queue is disabled"), nil
		}
		entry, err := server.launchQueue.MigrateRuntime(arguments.Ticket, MigrateRequest{
			AuthorizedBy: arguments.AuthorizedBy, Reason: arguments.Reason, DecidedAt: arguments.DecidedAt,
		})
		if err != nil {
			return toolResultError("migration failed: " + err.Error()), nil
		}
		return toolResult(renderLaunchEntry(entry), entry), nil
	case "cancel_queue_entry":
		var arguments struct {
			Ticket uint64 `json:"ticket"`
			Actor  string `json:"actor"`
			Reason string `json:"reason"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		if server.launchQueue == nil {
			return toolResultError("launch queue is disabled"), nil
		}
		entry, err := server.launchQueue.Cancel(arguments.Ticket, arguments.Actor, arguments.Reason)
		if err != nil {
			return toolResultError("cancel failed: " + err.Error()), nil
		}
		return toolResult(renderLaunchEntry(entry), entry), nil
	case "depend_queue_entry":
		var arguments struct {
			Ticket             uint64                       `json:"ticket"`
			DependsOn          string                       `json:"dependsOn"`
			WakeWhen           string                       `json:"wakeWhen"`
			DependencyProducer *dependencyProducerArguments `json:"dependency_producer"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		if server.launchQueue == nil {
			return toolResultError("launch queue is disabled"), nil
		}
		var template *AuthorRequest
		if arguments.DependencyProducer != nil {
			template = arguments.DependencyProducer.authorRequest(arguments.DependsOn)
		}
		entry, err := server.launchQueue.AttachDependencyWithProducer(arguments.Ticket, arguments.DependsOn, arguments.WakeWhen, template)
		if err != nil {
			return toolResultError("dependency attachment failed: " + err.Error()), nil
		}
		server.launchQueue.ReconcileDependencyProducers()
		if refreshed, ok := server.launchQueue.entryByTicket(arguments.Ticket); ok {
			entry = refreshed
		}
		return toolResult(renderLaunchEntry(entry), entry), nil
	case "assistant_start":
		var arguments struct {
			Ticket        uint64 `json:"ticket"`
			CorrelationID string `json:"correlation_id"`
			Issue         string `json:"issue"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		if server.assistant == nil {
			return toolResultError("assistant is disabled"), nil
		}
		status, err := server.assistant.Start(arguments.Ticket, arguments.CorrelationID, arguments.Issue)
		if err != nil {
			return toolResultError("assistant_start failed: " + err.Error()), nil
		}
		return toolResult(renderAssistantStatus(status), status), nil
	case "assistant_send":
		var arguments struct {
			SessionID string `json:"session_id"`
			Text      string `json:"text"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		if server.assistant == nil {
			return toolResultError("assistant is disabled"), nil
		}
		status, err := server.assistant.Send(arguments.SessionID, arguments.Text)
		if err != nil {
			return toolResultError("assistant_send failed: " + err.Error()), nil
		}
		return toolResult(renderAssistantStatus(status), status), nil
	case "assistant_stop":
		var arguments struct {
			SessionID string `json:"session_id"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		if server.assistant == nil {
			return toolResultError("assistant is disabled"), nil
		}
		status, err := server.assistant.Stop(arguments.SessionID)
		if err != nil {
			return toolResultError("assistant_stop failed: " + err.Error()), nil
		}
		return toolResult(renderAssistantStatus(status), status), nil
	case "assistant_status":
		var arguments struct {
			SessionID string `json:"session_id"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		if server.assistant == nil {
			return toolResultError("assistant is disabled"), nil
		}
		status, err := server.assistant.Status(arguments.SessionID)
		if err != nil {
			return toolResultError("assistant_status failed: " + err.Error()), nil
		}
		return toolResult(renderAssistantStatus(status), status), nil
	case "assistant_select":
		var arguments struct {
			SessionID string `json:"session_id"`
			Label     string `json:"label"`
			Answer    string `json:"answer"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		if server.assistant == nil {
			return toolResultError("assistant is disabled"), nil
		}
		if err := server.assistant.Select(arguments.SessionID, arguments.Label, arguments.Answer); err != nil {
			return toolResultError("assistant_select failed: " + err.Error()), nil
		}
		return toolResult("selected assistant option", map[string]any{"sessionId": arguments.SessionID}), nil
	case "list_instances":
		if err := noArguments(call.Arguments); err != nil {
			return mcpToolResult{}, err
		}
		state := server.controller.State(ctx)
		return toolResult(
			renderInstances(state.Instances),
			map[string]any{"instances": state.Instances},
		), nil
	case "start_instance":
		var arguments struct {
			Run                string                       `json:"run"`
			Route              string                       `json:"route"`
			LogPath            string                       `json:"log_path"`
			Queue              bool                         `json:"queue"`
			Issue              string                       `json:"issue"`
			Priority           int                          `json:"priority"`
			RequiredResources  []string                     `json:"requiredResources"`
			Operation          string                       `json:"operation"`
			DependsOn          string                       `json:"dependsOn"`
			WakeWhen           string                       `json:"wakeWhen"`
			DependencyProducer *dependencyProducerArguments `json:"dependency_producer"`
			DecisionFile       string                       `json:"decision_file"`
			NewAttempt         bool                         `json:"newAttempt"`
			Reopen             bool                         `json:"reopen"`
			ProviderID         string                       `json:"provider_id"`
			Report             string                       `json:"report"`
			MaxDuration        string                       `json:"max_duration"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		if arguments.Queue {
			if server.launchQueue == nil {
				return toolResultError("launch queue is disabled"), nil
			}
			request := LaunchRequest{
				Run: arguments.Run, Route: arguments.Route, Issue: arguments.Issue,
				Priority: arguments.Priority, RequiredResources: arguments.RequiredResources,
				LogPath: arguments.LogPath, Operation: arguments.Operation,
				DependsOn: arguments.DependsOn, WakeWhen: arguments.WakeWhen,
				DependencyProducer: arguments.DependencyProducer.authorRequest(arguments.DependsOn),
				DecisionFile:       arguments.DecisionFile,
				NewAttempt:         arguments.NewAttempt, Reopen: arguments.Reopen,
				ProviderID: arguments.ProviderID, Report: arguments.Report,
				MaxDuration: arguments.MaxDuration,
			}
			entry, created, err := server.launchQueue.Enqueue(request)
			if err != nil {
				return toolResultError("enqueue failed: " + err.Error()), nil
			}
			summary := renderLaunchEntry(entry)
			if !created {
				summary = "existing ticket; " + summary
			}
			return toolResult(summary, entry), nil
		}
		result, err := server.hartebeest.Start(ctx, HartebeestStart{
			Run: arguments.Run, Route: arguments.Route, LogPath: arguments.LogPath,
			ProviderID: arguments.ProviderID, Report: arguments.Report,
			MaxDuration: arguments.MaxDuration, DecisionFile: arguments.DecisionFile,
		})
		if err != nil {
			return toolResultError("start_instance failed: " + err.Error()), nil
		}
		return toolResult(renderStart(result), result), nil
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
		return toolResult(renderKlipspringerStops(results), map[string]any{"results": results}), nil
	case "pause_instances", "resume_instances":
		var arguments struct {
			LiveKeys  []string `json:"live_keys"`
			Instances []string `json:"instances"`
			All       bool     `json:"all"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		results, err := server.controller.SetPaused(ctx, PauseRequest{
			LiveKeys: arguments.LiveKeys, Instances: arguments.Instances, All: arguments.All,
		}, call.Name == "pause_instances")
		if err != nil {
			return mcpToolResult{}, err
		}
		return toolResult(renderPauseResults(results), map[string]any{"results": results}), nil
	case "cleanup_orphans":
		var arguments struct {
			Apply bool  `json:"apply"`
			Force bool  `json:"force"`
			PIDs  []int `json:"pids"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		results, cleanupErr := server.controller.CleanupOrphans(ctx, OrphanCleanupRequest{
			Apply: arguments.Apply, Force: arguments.Force, PIDs: arguments.PIDs,
		})
		if cleanupErr != nil {
			return toolResultError("cleanup_orphans failed: " + cleanupErr.Error()), nil
		}
		return toolResult(renderOrphanCleanup(results), map[string]any{"results": results}), nil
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
		return toolResult(renderHartebeestStops(results), map[string]any{"results": results}), nil
	case "designate_opencode_session":
		var arguments struct {
			SessionID      string `json:"session_id"`
			ServerURL      string `json:"server_url"`
			PasswordFile   string `json:"password_file"`
			Enabled        *bool  `json:"enabled"`
			UpdatedBy      string `json:"updated_by"`
			ForceBootstrap bool   `json:"force_bootstrap"`
		}
		if err := decodeStrict(call.Arguments, &arguments); err != nil {
			return mcpToolResult{}, err
		}
		role, err := notify.LoadDispatcherRole("")
		if err != nil {
			return toolResultError("designate_opencode_session failed: dispatcher role: " + err.Error()), nil
		}
		path, err := notify.DefaultConfigPath()
		if err != nil {
			return mcpToolResult{}, err
		}
		previous, previousErr := notify.LoadConfig(path)
		previousLoaded := previousErr == nil
		config := notify.Config{
			Version: 1, Enabled: true,
			SessionID: strings.TrimSpace(arguments.SessionID), ServerURL: strings.TrimSpace(arguments.ServerURL),
			PasswordFile: strings.TrimSpace(arguments.PasswordFile), UpdatedBy: strings.TrimSpace(arguments.UpdatedBy),
		}
		if arguments.Enabled != nil {
			config.Enabled = *arguments.Enabled
		}
		changed := !previousLoaded || previous.SessionID != config.SessionID || previous.Enabled != config.Enabled
		if !changed && previous.UpdatedAt != "" {
			config.UpdatedAt = previous.UpdatedAt
		}
		config, err = notify.PrepareConfig(config)
		if err != nil {
			return toolResultError("designate_opencode_session failed: " + err.Error()), nil
		}
		bootstrap := config.Enabled && (changed || arguments.ForceBootstrap)
		if bootstrap {
			if server.launchQueue == nil {
				return toolResultError("designate_opencode_session failed: launch queue is disabled; dispatcher bootstrap cannot be published"), nil
			}
			if strings.TrimSpace(server.launchQueue.NotificationDir()) == "" {
				return toolResultError("designate_opencode_session failed: notification directory is disabled; dispatcher bootstrap cannot be published"), nil
			}
		}
		// Clear the old session's pending packets before the new designation is
		// visible to the relay, so it can never deliver them to the new session.
		if changed && server.launchQueue != nil && server.launchQueue.NotificationDir() != "" {
			if err := server.launchQueue.ClearPendingNotifications(); err != nil {
				return toolResultError("designate_opencode_session failed: clear pending notifications: " + err.Error()), nil
			}
		}
		written, err := notify.WriteConfig(path, config)
		if err != nil {
			return toolResultError("designate_opencode_session failed: " + err.Error()), nil
		}
		bootstrapEventID := ""
		if bootstrap {
			occurred := time.Now().UTC()
			if designated, parseErr := time.Parse(time.RFC3339Nano, written.UpdatedAt); parseErr == nil && occurred.Before(designated) {
				occurred = designated
			}
			event := notify.Event{
				Version: notify.EventVersion, OccurredAt: occurred.Format(time.RFC3339Nano), Type: notify.EventSessionDesignated,
				Summary:        fmt.Sprintf("You are the designated Eland dispatcher (%s). Read %s before handling issue notifications.", role.Role, role.InstructionsPath),
				RequiresAction: true,
				Details: map[string]any{
					"sessionId":        written.SessionID,
					"role":             role.Role,
					"specialAgent":     role.SpecialAgent,
					"instructionsPath": role.InstructionsPath,
					"roleConfigPath":   role.ConfigPath,
					"configPath":       path,
				},
				Refs: map[string]string{
					"instructions": role.InstructionsPath,
					"roleConfig":   role.ConfigPath,
					"designation":  path,
				},
			}
			packetPath, publishErr := server.launchQueue.PublishNotification(event)
			if publishErr != nil {
				return toolResultError(fmt.Sprintf("designate_opencode_session failed: config written at %s but dispatcher bootstrap could not be published: %v; retry with force_bootstrap=true", path, publishErr)), nil
			}
			bootstrapEventID = strings.TrimSuffix(filepath.Base(packetPath), ".json")
		}
		return toolResult("designated OpenCode session", map[string]any{
			"configPath": path, "enabled": written.Enabled, "sessionId": written.SessionID,
			"serverUrl": written.ServerURL, "passwordFile": written.PasswordFile, "updatedAt": written.UpdatedAt,
			"role": role.Role, "specialAgent": role.SpecialAgent, "instructionsPath": role.InstructionsPath,
			"bootstrap": bootstrap, "bootstrapEventId": bootstrapEventID,
		}), nil
	default:
		if result, handled, err := server.callQueueTool(call.Name, call.Arguments); handled {
			return result, err
		}
		if result, handled, err := server.callJobTool(call.Name, call.Arguments); handled {
			return result, err
		}
		if result, handled, err := server.callViewTool(call.Name, call.Arguments); handled {
			return result, err
		}
		return mcpToolResult{}, fmt.Errorf("unknown tool %q", call.Name)
	}
}

func mcpTools() []mcpTool {
	tools := []mcpTool{
		{
			Name:        "list_state",
			Description: "Return Eland's full monitor state: daemon configuration, last scan, every active or managed instance with its verdict (including paused), route position, fresh component status from Hartebeest/Klipspringer/Blesbok, idle time, last action and wake cooldown, and every managed/adopted Hartebeest run with its resolved runtimeVersions (hartebeest, blesbok, klipspringer).",
			InputSchema: emptySchema(),
		},
		{
			Name:        "list_instances",
			Description: "List the running Klipspringer instances from the Sassaby _live claims plus children Eland started, collecting fresh status through Hartebeest for each live instance. This is not a process-table scan.",
			InputSchema: emptySchema(),
		},
		{
			Name:        "start_instance",
			Description: "Start one Hartebeest instance: resume an existing run (optionally with an authorised decision file), or execute a new accepted route. Hartebeest starts the Klipspringer steps; Eland does not launch Klipspringer directly.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"run":                 map[string]any{"type": "string", "description": "Absolute Hartebeest run directory to resume"},
					"route":               map[string]any{"type": "string", "description": "Absolute accepted route file for a new Hartebeest run"},
					"log_path":            map[string]any{"type": "string", "description": "Optional absolute path for Hartebeest's stdout and stderr"},
					"queue":               map[string]any{"type": "boolean", "description": "Queue instead of starting immediately"},
					"issue":               map[string]any{"type": "string", "description": "Optional canonical issue reference for the queued entry"},
					"priority":            map[string]any{"type": "integer", "description": "Higher starts first among eligible entries"},
					"requiredResources":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional resource keys for the queued entry"},
					"operation":           map[string]any{"type": "string", "description": "Optional idempotency suffix"},
					"provider_id":         map[string]any{"type": "string", "enum": []string{"blesbok", "modelrouter"}, "description": "Optional provider selection passed to Hartebeest"},
					"report":              map[string]any{"type": "string", "description": "Optional absolute model-validation report path"},
					"max_duration":        map[string]any{"type": "string", "description": "Optional total session cap, for example 2h"},
					"dependsOn":           map[string]any{"type": "string", "description": "Optional canonical issue, route, run or ticket:<n> this entry waits for; the entry is admitted as a dependency suspension"},
					"wakeWhen":            map[string]any{"type": "string", "enum": dependencyWakeValues(), "description": "Terminal condition the dependency must reach; terminal (any outcome) or one terminal outcome"},
					"dependency_producer": map[string]any{"type": "object", "description": "Optional authoring template (same fields as enqueue_issue authoring inputs) used to auto-enqueue a missing producer ticket for a canonical-issue dependency"},
					"decision_file":       map[string]any{"type": "string", "description": "Optional absolute authorised decision record for a resume; passed to hartebeest resume --decision-file"},
					"newAttempt":          map[string]any{"type": "boolean", "description": "Explicitly start a new attempt for an issue that already has an unfinished ticket or whose leaf records a terminal status; the previous ticket is superseded"},
					"reopen":              map[string]any{"type": "boolean", "description": "Explicitly re-open an issue whose leaf records a terminal status"},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "list_queue",
			Description: "List the recoverable launch queue. Every ticket carries a status (queued, running, suspended or terminal), the machine state and stateKind (work, holding or terminal), a nested suspension (reason, since, question, finding, decisionRef, optional lease/dependency) or terminal (outcome, delivered, authorizedBy, reason, decidedAt), and runtimeVersions (the resolved hartebeest/blesbok/klipspringer versions of its current or last attempt). A dependency suspension carries dependsOn, wakeWhen, and when reconciliation finds no queue ticket or recorded workflow snapshot for the target, missingProducer=true with missingProducerReason; a persisted dependencyProducer template appears on the ticket. runtimeMigration records an in-place migration with its authorised actor, reason, instant and previous versions. A queued ticket deferred by server-limits concurrency or host memory pressure carries deferredReason and stays queued for a later claim. Automatic recovery rows carry autoResumeAttempts and autoResumeAnchor; actions auto-resume and auto-resume-exhausted record the daemon watchdog's bounded recovery of transient infrastructure stops. A suspended ticket is active and resumable; only status=terminal ends a ticket, never a state name.",
			InputSchema: emptySchema(),
		},
		{
			Name:        "enqueue_run",
			Description: "Put one Hartebeest run directory in the pending-launch queue as queued, or as a dependency suspension when dependsOn is named. A duplicate unfinished request for the same issue returns the existing ticket; newAttempt supersedes it, and a decision_file resumes a suspended ticket in place and is passed to hartebeest resume.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"run":                 map[string]any{"type": "string", "description": "Absolute Hartebeest run directory"},
					"issue":               map[string]any{"type": "string", "description": "Optional canonical issue reference"},
					"priority":            map[string]any{"type": "integer", "description": "Higher starts first among eligible entries"},
					"requiredResources":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional resource keys; derived from the route when omitted"},
					"log_path":            map[string]any{"type": "string", "description": "Optional absolute Hartebeest log path"},
					"operation":           map[string]any{"type": "string", "description": "Optional idempotency suffix"},
					"provider_id":         map[string]any{"type": "string", "enum": []string{"blesbok", "modelrouter"}, "description": "Optional provider selection passed to Hartebeest"},
					"report":              map[string]any{"type": "string", "description": "Optional absolute model-validation report path"},
					"max_duration":        map[string]any{"type": "string", "description": "Optional total session cap, for example 2h"},
					"dependsOn":           map[string]any{"type": "string", "description": "Optional canonical issue, route, run or ticket:<n> this entry waits for; the entry is admitted as a dependency suspension"},
					"wakeWhen":            map[string]any{"type": "string", "enum": dependencyWakeValues(), "description": "Terminal condition the dependency must reach; terminal (any outcome) or one terminal outcome"},
					"dependency_producer": map[string]any{"type": "object", "description": "Optional authoring template (same fields as enqueue_issue authoring inputs) used to auto-enqueue a missing producer ticket for a canonical-issue dependency"},
					"decision_file":       map[string]any{"type": "string", "description": "Optional absolute authorised decision record; resumes the suspended run through hartebeest resume --decision-file"},
					"newAttempt":          map[string]any{"type": "boolean", "description": "Explicitly start a new attempt for an issue that already has an unfinished ticket or whose leaf records a terminal status; the previous ticket is superseded"},
					"reopen":              map[string]any{"type": "boolean", "description": "Explicitly re-open an issue whose leaf records a terminal status"},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "enqueue_route",
			Description: "Put one accepted route file in the pending-launch queue as queued, or as a dependency suspension when dependsOn is named. A duplicate unfinished request for the same issue returns the existing ticket; newAttempt supersedes it, and decision_file resumes a suspended route through hartebeest run --route --decision-file.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"route":               map[string]any{"type": "string", "description": "Absolute accepted route file"},
					"issue":               map[string]any{"type": "string", "description": "Optional canonical issue reference"},
					"priority":            map[string]any{"type": "integer", "description": "Higher starts first among eligible entries"},
					"requiredResources":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional resource keys; derived from the route when omitted"},
					"log_path":            map[string]any{"type": "string", "description": "Optional absolute Hartebeest log path"},
					"operation":           map[string]any{"type": "string", "description": "Optional idempotency suffix"},
					"provider_id":         map[string]any{"type": "string", "enum": []string{"blesbok", "modelrouter"}, "description": "Optional provider selection passed to Hartebeest"},
					"report":              map[string]any{"type": "string", "description": "Optional absolute model-validation report path"},
					"max_duration":        map[string]any{"type": "string", "description": "Optional total session cap, for example 2h"},
					"dependsOn":           map[string]any{"type": "string", "description": "Optional canonical issue, route, run or ticket:<n> this entry waits for; the entry is admitted as a dependency suspension"},
					"wakeWhen":            map[string]any{"type": "string", "enum": dependencyWakeValues(), "description": "Terminal condition the dependency must reach; terminal (any outcome) or one terminal outcome"},
					"dependency_producer": map[string]any{"type": "object", "description": "Optional authoring template (same fields as enqueue_issue authoring inputs) used to auto-enqueue a missing producer ticket for a canonical-issue dependency"},
					"decision_file":       map[string]any{"type": "string", "description": "Optional absolute authorised decision record; resumes the suspended route through hartebeest run --route --decision-file"},
					"newAttempt":          map[string]any{"type": "boolean", "description": "Explicitly start a new attempt for an issue that already has an unfinished ticket or whose leaf records a terminal status; the previous ticket is superseded"},
					"reopen":              map[string]any{"type": "boolean", "description": "Explicitly re-open an issue whose leaf records a terminal status"},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "enqueue_issue",
			Description: "Admit one issue for route authoring. Eland launches hartebeest plan, and on an accepted route it creates the route ticket for the same issue in one transition. On a refusal the ticket is suspended with reason=decision and no route ticket is created.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"issue":               map[string]any{"type": "string", "description": "Canonical owner/repository#number"},
					"title":               map[string]any{"type": "string", "description": "Optional issue title recorded on the authoring ticket"},
					"description":         map[string]any{"type": "string", "description": "Optional issue description recorded on the authoring ticket"},
					"prompt_file":         map[string]any{"type": "string", "description": "Absolute path to the operator prompt; read at launch and hashed into the ticket key"},
					"cwd":                 map[string]any{"type": "string", "description": "Absolute working directory the route planner runs against"},
					"config":              map[string]any{"type": "string", "description": "Hartebeest configuration path, absolute or relative to cwd"},
					"machine":             map[string]any{"type": "string", "description": "State-machine path, absolute or relative to cwd"},
					"state_root":          map[string]any{"type": "string", "description": "Absolute durable state root outside the checkout"},
					"context_file":        map[string]any{"type": "string", "description": "Optional absolute request-context file"},
					"surface_manifest":    map[string]any{"type": "string", "description": "Optional absolute surface manifest"},
					"provider_id":         map[string]any{"type": "string", "enum": []string{"blesbok", "modelrouter"}, "description": "Optional provider selection passed to Hartebeest"},
					"report":              map[string]any{"type": "string", "description": "Optional absolute model-validation report path"},
					"max_duration":        map[string]any{"type": "string", "description": "Optional total session cap, for example 2h"},
					"priority":            map[string]any{"type": "integer", "description": "Higher starts first among eligible entries"},
					"log_path":            map[string]any{"type": "string", "description": "Optional absolute plan log path; defaults under the storage root"},
					"operation":           map[string]any{"type": "string", "description": "Optional idempotency suffix; defaults to the prompt digest"},
					"dependsOn":           map[string]any{"type": "string", "description": "Optional issue, route, run or ticket:<n> to wait for"},
					"wakeWhen":            map[string]any{"type": "string", "enum": dependencyWakeValues(), "description": "Terminal condition the dependency must reach"},
					"dependency_producer": map[string]any{"type": "object", "description": "Optional authoring template (same fields as enqueue_issue authoring inputs) used to auto-enqueue a missing producer ticket for a canonical-issue dependency"},
					"newAttempt":          map[string]any{"type": "boolean", "description": "Explicitly supersede the issue's unfinished ticket"},
					"reopen":              map[string]any{"type": "boolean", "description": "Explicitly re-open an issue whose leaf records a terminal status"},
				},
				"required":             []string{"issue", "prompt_file", "cwd", "config", "machine", "state_root"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "answer_queue_entry",
			Description: "Answer a suspended ticket from a human escalation. Only a suspended ticket with no live process can be answered. The tool reads the versioned escalation at suspension.decisionRef, takes the question and correlationId from it, writes the decision Hartebeest accepts, and requeues the ticket with that decision file. A correlationId that differs from the escalation is refused. Use answer for a question, revise for a revision, repair for a failure repair, and disposition for an authorized non-delivery outcome.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"ticket":         map[string]any{"type": "integer", "description": "Suspended queue ticket to answer"},
					"decision":       map[string]any{"type": "string", "enum": []string{"answer", "revise", "repair", "disposition"}, "description": "What the human decided"},
					"answer":         map[string]any{"type": "string", "description": "The answer for answer or revise"},
					"outcome":        map[string]any{"type": "string", "enum": nonDeliveryOutcomes(), "description": "Non-delivery terminal outcome for disposition"},
					"authorized_by":  map[string]any{"type": "string", "description": "Authorized actor for disposition: human:<identity> or policy:<name>"},
					"reason":         map[string]any{"type": "string", "description": "Reason for repair or disposition"},
					"decided_at":     map[string]any{"type": "string", "description": "RFC3339 decision instant; defaults to now"},
					"correlation_id": map[string]any{"type": "string", "description": "Optional correlation confirmation; a value that differs from the escalation is refused"},
				},
				"required":             []string{"ticket", "decision"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "depend_queue_entry",
			Description: "Attach a dependency wait to an existing unfinished queue ticket. A queued or suspended ticket becomes dependency-suspended while keeping its ticket identity and state; a ticket with a live Hartebeest process must be stopped first. The ticket requeues automatically when the dependency reaches its wake condition (terminal by default, or one terminal outcome). The scheduler audits each dependency-suspended ticket: a canonical issue with no queue ticket or recorded workflow snapshot is marked dependency.missingProducer unless an optional dependency_producer authoring template can auto-enqueue the missing producer ticket. Reconciliation runs immediately after attachment and on every scan.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"ticket":              map[string]any{"type": "integer", "description": "Existing unfinished queue ticket to park"},
					"dependsOn":           map[string]any{"type": "string", "description": "Canonical issue, route, run or ticket:<n> to wait for"},
					"wakeWhen":            map[string]any{"type": "string", "enum": dependencyWakeValues(), "description": "Terminal condition the dependency must reach"},
					"dependency_producer": map[string]any{"type": "object", "description": "Optional authoring template (same fields as enqueue_issue authoring inputs) persisted on the waiting ticket; reconciliation auto-enqueues a missing producer ticket for a canonical-issue dependency from it"},
				},
				"required":             []string{"ticket", "dependsOn"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "migrate_queue_entry",
			Description: "Relaunch an existing unfinished route/run ticket in place on the current Hartebeest/Blesbok/Klipspringer binaries. Only a suspended failure/idle-timeout/max-duration ticket or a ticket whose recorded Hartebeest process is already gone can migrate; a live process is refused and never killed. The ticket identity, run directory, journal, machine digest, decisions and evidence are preserved, and the scheduler resumes the existing journal. Requires authorized_by (human:<identity> or policy:<name>), reason and optional decided_at.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"ticket":        map[string]any{"type": "integer", "description": "Unfinished route/run ticket to migrate in place"},
					"authorized_by": map[string]any{"type": "string", "description": "Authorized actor: human:<identity> or policy:<name>"},
					"reason":        map[string]any{"type": "string", "description": "Authorised reason for migrating the runtime"},
					"decided_at":    map[string]any{"type": "string", "description": "Optional RFC3339 decision instant; defaults to now"},
				},
				"required":             []string{"ticket", "authorized_by", "reason"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "cancel_queue_entry",
			Description: "Make one queue entry terminal with outcome=cancelled and an authorized decision. A running process must be stopped first; cancellation never kills Hartebeest. The terminal carries authorizedBy, reason and decidedAt; a ticket cancelled before a route exists records state=closed, stateKind=terminal.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"ticket": map[string]any{"type": "integer", "description": "Queue ticket to cancel"},
					"actor":  map[string]any{"type": "string", "description": "Authorized actor: human:<identity> or policy:<name>"},
					"reason": map[string]any{"type": "string", "description": "The authorized reason for cancelling the entry"},
				},
				"required":             []string{"ticket", "actor", "reason"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "assistant_start",
			Description: "Start or reopen an Eland-owned assistant session for an open answerable ticket. Eland resolves the question from its own queue and escalation records, derives the requesting step's launch context, applies its configured assistant role/model/access and starts a Klipspringer observer session. Oribi supplies only the ticket identity; arbitrary paths, launch envelopes and model configuration are refused.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"ticket":         map[string]any{"type": "integer", "description": "Open answerable queue ticket"},
					"correlation_id": map[string]any{"type": "string", "description": "Optional escalation correlation confirmation"},
					"issue":          map[string]any{"type": "string", "description": "Optional canonical issue confirmation"},
				},
				"required":             []string{"ticket"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "assistant_send",
			Description: "Send one operator message to an Eland-owned assistant session. Eland enforces its configured turn limit and timeout.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_id": map[string]any{"type": "string", "description": "Assistant session id returned by assistant_start"},
					"text":       map[string]any{"type": "string", "description": "Operator message"},
				},
				"required":             []string{"session_id", "text"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "assistant_stop",
			Description: "Stop one Eland-owned assistant session and its Klipspringer observer process.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_id": map[string]any{"type": "string", "description": "Assistant session id"},
				},
				"required":             []string{"session_id"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "assistant_status",
			Description: "Return one assistant session snapshot: state, pending text, error, conversation messages and proposed options.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_id": map[string]any{"type": "string", "description": "Assistant session id"},
				},
				"required":             []string{"session_id"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "assistant_select",
			Description: "Record the option the operator chose from an assistant session before submitting its answer through answer_queue_entry.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_id": map[string]any{"type": "string", "description": "Assistant session id"},
					"label":      map[string]any{"type": "string", "description": "Selected option label"},
					"answer":     map[string]any{"type": "string", "description": "Selected option answer text"},
				},
				"required":             []string{"session_id", "label", "answer"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "decide_queue_entry",
			Description: "Act on a bare decision suspension (no escalation record). action=accept writes an authorised authorize decision waiving route-cycle-budget for the current suspension and resumes the ticket; action=abandon writes an authorised disposition decision with a non-delivery outcome and resumes it; action=cut writes a new route-authoring prompt from the current planning record, supersedes the ticket and enqueues route authoring. Every action requires authorized_by (human:<identity> or policy:<name>), reason and optional decided_at.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"ticket":        map[string]any{"type": "integer", "description": "Suspended bare decision ticket"},
					"action":        map[string]any{"type": "string", "enum": []string{"accept", "cut", "abandon"}, "description": "Operator action"},
					"authorized_by": map[string]any{"type": "string", "description": "Authorized actor: human:<identity> or policy:<name>"},
					"reason":        map[string]any{"type": "string", "description": "Authorised reason for the action"},
					"decided_at":    map[string]any{"type": "string", "description": "RFC3339 decision instant; defaults to now"},
					"outcome":       map[string]any{"type": "string", "enum": nonDeliveryOutcomes(), "description": "Non-delivery terminal outcome for abandon"},
					"instructions":  map[string]any{"type": "string", "description": "New route instructions for cut"},
				},
				"required":             []string{"ticket", "action", "authorized_by", "reason"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "cleanup_orphans",
			Description: "Inspect (apply=false) or stop (apply=true) legacy orphaned Klipspringer run trees whose Hartebeest parent is gone (reparented to PID 1). An orphan must have a matching Klipspringer run --run-config path; when a ready file exists its recorded supervisor identity must match, otherwise the identity captured from /proc is re-verified before every signal. Never signals a recycled PID or live replacement process. apply=true sends SIGTERM to the verified supervisor root so its owned guardian/tree tears down; force=true escalates to SIGKILL only for still-verified identities after the stop timeout.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"apply": map[string]any{"type": "boolean", "description": "When true, stop verified orphans; when absent/false, list them read-only"},
					"force": map[string]any{"type": "boolean", "description": "Escalate to SIGKILL for still-verified identities after the stop timeout"},
					"pids":  map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "Optional verified orphan root PIDs to act on; omitted means all discovered orphans"},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "stop_instances",
			Description: "Gracefully stop one or more steps by live key or instance id, or all of them. Asks Hartebeest to stop the step; Hartebeest verifies the process is that step's Klipspringer and sends SIGINT, with force sending SIGKILL after the timeout. Reports whether the route's lease was released in Kudu; a stale lease is named in the result.",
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
			Name:        "pause_instances",
			Description: "Pause one or more live steps at their next response/tool boundary by live key or instance id, or all of them. Asks Hartebeest to pause the step through Klipspringer, which records the pause on the Blesbok liveness observer; processes are not frozen.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"live_keys": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Sassaby _live claim keys to pause"},
					"instances": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Instance ids from list_instances to pause"},
					"all":       map[string]any{"type": "boolean", "description": "Pause every running instance"},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "resume_instances",
			Description: "Resume one or more paused live steps by live key or instance id, or all of them. Asks Hartebeest to release the Klipspringer pause gate and resume the Blesbok liveness observer.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"live_keys": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Sassaby _live claim keys to resume"},
					"instances": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Instance ids from list_instances to resume"},
					"all":       map[string]any{"type": "boolean", "description": "Resume every paused instance"},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "stop_runs",
			Description: "Stop one or more Hartebeest runs, or all of them. Sends SIGINT so Hartebeest releases its lease through its normal stop path; force sends SIGKILL after the timeout. Reports whether the lease was released, stale, bypassed or unverified.",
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
		{
			Name:        "designate_opencode_session",
			Description: "Write or update ~/.config/eland/opencode/config.json to designate the OpenCode session that receives Eland notification packets. Validates the operator dispatcher role in ~/.config/eland/agent-dispatcher, clears pending packets and emits a dispatcher.session_designated bootstrap when the designated session changes, and records the session id, OpenCode server URL, password file reference, enabled flag and updated timestamp; no inherited OPENCODE environment is used.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_id":      map[string]any{"type": "string", "description": "OpenCode session id (ses_...)"},
					"server_url":      map[string]any{"type": "string", "description": "Loopback OpenCode server URL, for example http://127.0.0.1:49374"},
					"password_file":   map[string]any{"type": "string", "description": "Optional absolute path to the OpenCode service password file; defaults to ~/.config/opencode/service.json"},
					"enabled":         map[string]any{"type": "boolean", "description": "Enable notifications for this session (default true)"},
					"updated_by":      map[string]any{"type": "string", "description": "Optional human or operator identity recorded with the designation"},
					"force_bootstrap": map[string]any{"type": "boolean", "description": "Publish another dispatcher.session_designated bootstrap even when the session is already designated"},
				},
				"required":             []string{"session_id", "server_url"},
				"additionalProperties": false,
			},
		},
	}
	tools = append(tools, viewToolDefinitions()...)
	tools = append(tools, jobToolDefinitions()...)
	return append(tools, queueToolDefinitions()...)
}

func emptySchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}
}

// dependencyWakeValues enumerates the accepted dependency wake conditions: any
// terminal, or one terminal outcome.
func dependencyWakeValues() []string {
	return []string{
		WakeWhenTerminal, OutcomeDelivered, OutcomeSuperseded, OutcomeWithdrawn,
		OutcomeDuplicate, OutcomeNotReproducible, OutcomeRejected, OutcomeCancelled,
	}
}

// nonDeliveryOutcomes enumerates the terminal outcomes a disposition may
// record. Delivered is not a disposition: it is the goal achieved.
func nonDeliveryOutcomes() []string {
	return []string{
		OutcomeSuperseded, OutcomeWithdrawn, OutcomeDuplicate,
		OutcomeNotReproducible, OutcomeRejected, OutcomeCancelled,
	}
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
