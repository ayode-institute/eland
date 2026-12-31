// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"encoding/json"
	"fmt"
)

// ViewContractVersion identifies the JSON schema source of truth served by
// Eland's view MCP surface. Oribi fetches view_schemas at startup and validates
// every structuredContent response against it.
const ViewContractVersion = "1"

func viewToolDefinitions() []mcpTool {
	return []mcpTool{
		{Name: "view_schemas", Description: "Return the versioned JSON Schema documents for Eland's view read models. Oribi uses these as the source of truth for its structuredContent contract.", InputSchema: emptySchema()},
		{Name: "get_server_limits", Description: "Return Eland's current server-limits configuration and automatic host-slice state for Oribi: presence/enabled, config path, version, host limits, named workload cgroup profiles, concurrency limit groups, hostSlice and hostScopeActive. Read-only; no arguments.", InputSchema: emptySchema()},
		{Name: "get_live_view", Description: "Return the classified fleet live view (document, board rows, current questions).", InputSchema: emptySchema()},
		{Name: "get_models_view", Description: "Return the models currently in use with provider, creator, model, effort, per-token prices and measured usage.", InputSchema: emptySchema()},
		{Name: "get_issue_view", Description: "Return one issue's latest leaf document: decision, sessions, route state, telemetry, interventions, escalation and arbiter record.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"issue": map[string]any{"type": "string", "description": "Canonical owner/repository#number"}}, "required": []string{"issue"}, "additionalProperties": false}},
		{Name: "check_issue", Description: "Return the liveness decision and exit-code classification for one issue.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"issue": map[string]any{"type": "string"}}, "required": []string{"issue"}, "additionalProperties": false}},
		{Name: "get_questions", Description: "Return current escalations, questions and responses derived from the live view and queue.", InputSchema: emptySchema()},
		{Name: "get_question_history", Description: "Return the full question/escalation/decision history derived by Eland from the storage tree.", InputSchema: emptySchema()},
		{Name: "list_agents", Description: "Return the instance index rows.", InputSchema: emptySchema()},
		{Name: "list_runs", Description: "Return the run index rows.", InputSchema: emptySchema()},
		{Name: "list_interventions", Description: "Return intervention rows for one issue.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"issue": map[string]any{"type": "string"}, "limit": map[string]any{"type": "integer"}}, "required": []string{"issue"}, "additionalProperties": false}},
		{Name: "get_issue_record", Description: "Return the selected board row's record view with collections, history logs and rendered record lines.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"key": map[string]any{"type": "string"}, "issue": map[string]any{"type": "string"}}, "required": []string{"key"}, "additionalProperties": false}},
		{Name: "get_log", Description: "Return bounded log lines for one collection or MCP detail node of a selected board row.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"key": map[string]any{"type": "string"}, "issue": map[string]any{"type": "string"}, "collection": map[string]any{"type": "string"}}, "required": []string{"key", "collection"}, "additionalProperties": false}},
		{Name: "get_history_stat", Description: "Return measured metrics for one instance history row.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"key": map[string]any{"type": "string"}, "issue": map[string]any{"type": "string"}, "instance": map[string]any{"type": "string"}}, "required": []string{"key", "instance"}, "additionalProperties": false}},
		{Name: "get_journal_entry", Description: "Return the rendered journal entry for one tool call of a selected history instance.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"key": map[string]any{"type": "string"}, "issue": map[string]any{"type": "string"}, "instance": map[string]any{"type": "string"}, "call_id": map[string]any{"type": "string"}}, "required": []string{"key", "instance", "call_id"}, "additionalProperties": false}},
		{Name: "get_issue_analysis", Description: "Return the progress analysis lines for a selected board row.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"key": map[string]any{"type": "string"}, "issue": map[string]any{"type": "string"}}, "required": []string{"key"}, "additionalProperties": false}},
		{Name: "get_issue_graph", Description: "Return the owning-agent graph lines for a selected board row.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"key": map[string]any{"type": "string"}, "issue": map[string]any{"type": "string"}, "width": map[string]any{"type": "integer"}}, "required": []string{"key"}, "additionalProperties": false}},
		{Name: "get_mcp_servers", Description: "Return the MCP declarations for one step of a selected issue.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"key": map[string]any{"type": "string"}, "issue": map[string]any{"type": "string"}, "step": map[string]any{"type": "string"}}, "required": []string{"key", "step"}, "additionalProperties": false}},
		{Name: "get_answer_context", Description: "Return the suspended queue entry and its escalation record for answering a human decision.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"ticket": map[string]any{"type": "integer"}, "issue": map[string]any{"type": "string"}}, "additionalProperties": false}},
		{Name: "remove_terminal_link", Description: "Remove one terminal acknowledgement link (_succeeded or _closed) for a leaf key, clearing a stale _attention or _waiting link for the same terminal leaf when the named terminal link is absent. This is the only registry mutation exposed to Oribi.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"bucket": map[string]any{"type": "string", "enum": []string{"succeeded", "closed", "_succeeded", "_closed"}}, "key": map[string]any{"type": "string"}}, "required": []string{"bucket", "key"}, "additionalProperties": false}},
	}
}

func objectSchema(required []string, properties map[string]any) map[string]any {
	return map[string]any{
		"$schema": "https://json-schema.org/draft/2020-12/schema",
		"type":    "object", "required": required, "properties": properties,
		"additionalProperties": true,
	}
}

func arraySchema(items map[string]any) map[string]any {
	return map[string]any{
		"$schema": "https://json-schema.org/draft/2020-12/schema",
		"type":    "array", "items": items,
	}
}

func nullableArraySchema(items map[string]any) map[string]any {
	schema := arraySchema(items)
	schema["type"] = []string{"array", "null"}
	return schema
}

func viewSchemas() map[string]any {
	varSchema := map[string]any{"type": "object"}
	return map[string]any{
		"version": ViewContractVersion,
		"schemas": map[string]any{
			"view_schemas":      objectSchema([]string{"version", "schemas"}, map[string]any{"version": map[string]any{"type": "string"}, "schemas": map[string]any{"type": "object"}}),
			"get_server_limits": serverLimitsSchema(),
			"get_live_view": objectSchema([]string{"document", "rows", "questions"}, map[string]any{
				"document": objectSchema([]string{"root", "readAt", "links", "succeeded", "closed", "suspended", "attention", "waiting", "instances"}, map[string]any{
					"root": map[string]any{"type": "string"}, "readAt": map[string]any{"type": "string"}, "links": map[string]any{"type": "number"},
					"succeeded": map[string]any{"type": "number"}, "closed": map[string]any{"type": "number"}, "suspended": map[string]any{"type": "number"},
					"attention": map[string]any{"type": "number"}, "waiting": map[string]any{"type": "number"}, "instances": map[string]any{"type": "array"},
				}),
				"rows":      arraySchema(objectSchema([]string{"Key", "Verdict"}, map[string]any{"Key": map[string]any{"type": "string"}, "Verdict": map[string]any{"type": "string"}, "Title": map[string]any{"type": "string"}, "Description": map[string]any{"type": "string"}, "RouteProgress": nullableArraySchema(map[string]any{"type": "string"}), "RouteProgressCounts": nullableArraySchema(map[string]any{"type": "number"}), "RouteProgressAgents": nullableArraySchema(map[string]any{"type": "string"})})),
				"questions": arraySchema(map[string]any{"type": "object"}),
			}),
			"get_models_view": arraySchema(objectSchema([]string{"provider", "model", "inputTokens", "outputTokens", "cachedTokens", "reasoningTokens", "toolCalls", "instances", "usageKnown"}, map[string]any{
				"provider": map[string]any{"type": "string"}, "creator": map[string]any{"type": "string"}, "model": map[string]any{"type": "string"},
				"modelId": map[string]any{"type": "string"}, "effort": map[string]any{"type": "string"},
				"inputCostPerToken": map[string]any{"type": "number"}, "cachedCostPerToken": map[string]any{"type": "number"}, "outputCostPerToken": map[string]any{"type": "number"}, "reasoningCostPerToken": map[string]any{"type": "number"},
				"inputTokens": map[string]any{"type": "number"}, "outputTokens": map[string]any{"type": "number"}, "cachedTokens": map[string]any{"type": "number"},
				"reasoningTokens": map[string]any{"type": "number"}, "toolCalls": map[string]any{"type": "number"},
				"costUSD": map[string]any{"type": "number"}, "costEstimated": map[string]any{"type": "boolean"},
				"instances": map[string]any{"type": "number"}, "usageKnown": map[string]any{"type": "boolean"},
				"selectionReason": map[string]any{"type": "string"},
				"issues": arraySchema(objectSchema([]string{"issue"}, map[string]any{
					"issue": map[string]any{"type": "string"}, "agent": map[string]any{"type": "string"},
					"step": map[string]any{"type": "string"}, "verdict": map[string]any{"type": "string"},
				})),
				"alternatives": arraySchema(objectSchema([]string{"provider", "model", "selected"}, map[string]any{
					"provider": map[string]any{"type": "string"}, "creator": map[string]any{"type": "string"},
					"model": map[string]any{"type": "string"}, "modelId": map[string]any{"type": "string"},
					"effort":            map[string]any{"type": "string"},
					"inputCostPerToken": map[string]any{"type": "number"}, "cachedCostPerToken": map[string]any{"type": "number"},
					"outputCostPerToken": map[string]any{"type": "number"},
					"selected":           map[string]any{"type": "boolean"}, "reason": map[string]any{"type": "string"},
				})),
			})),
			"get_issue_view": objectSchema([]string{"root", "readAt", "issue", "leaf", "found"}, map[string]any{
				"root": map[string]any{"type": "string"}, "readAt": map[string]any{"type": "string"}, "issue": map[string]any{"type": "string"},
				"leaf": map[string]any{"type": "string"}, "found": map[string]any{"type": "boolean"},
			}),
			"check_issue":          objectSchema([]string{"found"}, map[string]any{"found": map[string]any{"type": "boolean"}, "verdict": map[string]any{"type": "string"}, "refusal": map[string]any{"type": "string"}, "summary": map[string]any{"type": "string"}}),
			"get_questions":        arraySchema(map[string]any{"type": "object"}),
			"get_question_history": arraySchema(map[string]any{"type": "object"}),
			"list_agents":          objectSchema([]string{"root", "readAt", "index", "rows"}, map[string]any{"root": map[string]any{"type": "string"}, "readAt": map[string]any{"type": "string"}, "index": map[string]any{"type": "string"}, "rows": map[string]any{"type": "array"}}),
			"list_runs":            objectSchema([]string{"root", "readAt", "index", "rows"}, map[string]any{"root": map[string]any{"type": "string"}, "readAt": map[string]any{"type": "string"}, "index": map[string]any{"type": "string"}, "rows": map[string]any{"type": "array"}}),
			"list_interventions":   objectSchema([]string{"root", "readAt", "issue", "leaf", "count", "recorded", "rows"}, map[string]any{"root": map[string]any{"type": "string"}, "readAt": map[string]any{"type": "string"}, "issue": map[string]any{"type": "string"}, "leaf": map[string]any{"type": "string"}, "count": map[string]any{"type": "number"}, "recorded": map[string]any{"type": "boolean"}, "rows": map[string]any{"type": "array"}}),
			"get_issue_record":     objectSchema([]string{"Whole", "Collections", "HistoryLogs", "History"}, map[string]any{"Whole": map[string]any{"type": "array"}, "Collections": map[string]any{"type": "array"}, "HistoryLogs": map[string]any{"type": "array"}, "History": map[string]any{"type": "array"}, "RoleDescriptions": map[string]any{"type": "object"}, "Suspension": map[string]any{"type": "string"}, "Workflow": map[string]any{"type": "array"}}),
			"get_log":              objectSchema([]string{"lines"}, map[string]any{"lines": map[string]any{"type": "array"}}),
			"get_history_stat":     objectSchema([]string{"Start", "End", "Running", "Wall", "InputTokens", "CachedTokens", "OutputTokens", "ReasoningTokens", "ToolCalls"}, map[string]any{"Start": map[string]any{"type": "string"}, "End": map[string]any{"type": "string"}, "Running": map[string]any{"type": "boolean"}, "Wall": map[string]any{"type": "number"}, "InputTokens": map[string]any{"type": "number"}, "CachedTokens": map[string]any{"type": "number"}, "OutputTokens": map[string]any{"type": "number"}, "ReasoningTokens": map[string]any{"type": "number"}, "ToolCalls": map[string]any{"type": "number"}}),
			"get_journal_entry":    objectSchema([]string{"lines"}, map[string]any{"lines": map[string]any{"type": "array"}}),
			"get_issue_analysis":   arraySchema(objectSchema([]string{"Text", "Adverse"}, map[string]any{"Text": map[string]any{"type": "string"}, "Adverse": map[string]any{"type": "boolean"}})),
			"get_issue_graph":      arraySchema(objectSchema([]string{"Text", "Adverse"}, map[string]any{"Text": map[string]any{"type": "string"}, "Adverse": map[string]any{"type": "boolean"}})),
			"get_mcp_servers":      objectSchema([]string{"servers"}, map[string]any{"servers": map[string]any{"type": "array"}}),
			"get_answer_context":   objectSchema([]string{"entry", "escalation"}, map[string]any{"entry": map[string]any{"type": "object"}, "escalation": varSchema, "reference": map[string]any{"type": "string"}}),
			"remove_terminal_link": objectSchema([]string{"removed", "bucket", "key"}, map[string]any{"removed": map[string]any{"type": "boolean"}, "bucket": map[string]any{"type": "string"}, "key": map[string]any{"type": "string"}}),
			"get_scheduled_jobs": objectSchema([]string{"enabled", "jobs", "executions", "offset", "limit", "total", "hasMore"}, map[string]any{
				"enabled": map[string]any{"type": "boolean"}, "configPath": map[string]any{"type": "string"}, "eventLogPath": map[string]any{"type": "string"},
				"readAt": map[string]any{"type": "string"}, "job": map[string]any{"type": "string"},
				"jobs": map[string]any{"type": "array"}, "executions": map[string]any{"type": "array"},
				"offset": map[string]any{"type": "number"}, "limit": map[string]any{"type": "number"}, "total": map[string]any{"type": "number"}, "hasMore": map[string]any{"type": "boolean"},
			}),
			"list_queues": objectSchema([]string{"enabled", "readAt", "queues"}, map[string]any{
				"enabled": map[string]any{"type": "boolean"}, "storeRoot": map[string]any{"type": "string"}, "readAt": map[string]any{"type": "string"},
				"error": map[string]any{"type": "string"}, "queues": map[string]any{"type": "array"},
			}),
			"get_queue_messages": objectSchema([]string{"queue", "readAt", "messages"}, map[string]any{
				"queue": map[string]any{"type": "object"}, "readAt": map[string]any{"type": "string"}, "messages": map[string]any{"type": "array"},
			}),
			"get_scheduled_job_logs": objectSchema([]string{"jobId", "jobIndex", "executionId", "running", "stdout", "stderr"}, map[string]any{
				"jobId": map[string]any{"type": "string"}, "jobIndex": map[string]any{"type": "number"}, "executionId": map[string]any{"type": "string"},
				"startedAt": map[string]any{"type": "string"}, "completedAt": map[string]any{"type": "string"}, "running": map[string]any{"type": "boolean"},
				"exitCode": map[string]any{"type": "number"}, "error": map[string]any{"type": "string"},
				"logPath": map[string]any{"type": "string"}, "stdoutPath": map[string]any{"type": "string"}, "stderrPath": map[string]any{"type": "string"},
				"stdout": map[string]any{"type": "string"}, "stderr": map[string]any{"type": "string"}, "combined": map[string]any{"type": "string"},
			}),
		},
	}
}

func (server *mcpHandler) callViewTool(name string, raw json.RawMessage) (mcpToolResult, bool, error) {
	if name == "get_server_limits" {
		if err := noArguments(raw); err != nil {
			return mcpToolResult{}, true, err
		}
		payload := newServerLimitsPayloadWithUsage(server.limits, server.limitsPath, server.cgroupUsage)
		return toolResult(fmt.Sprintf("server limits present=%t enabled=%t", payload.Present, payload.Enabled), payload), true, nil
	}
	if server.view == nil {
		return mcpToolResult{}, false, nil
	}
	switch name {
	case "view_schemas":
		if err := noArguments(raw); err != nil {
			return mcpToolResult{}, true, err
		}
		return toolResult("eland view schemas "+ViewContractVersion, viewSchemas()), true, nil
	case "get_live_view":
		if err := noArguments(raw); err != nil {
			return mcpToolResult{}, true, err
		}
		payload, err := server.view.LivePayload()
		if err != nil {
			return toolResultError("get_live_view failed: " + err.Error()), true, nil
		}
		return toolResult(fmt.Sprintf("fleet rows=%d questions=%d", len(payload.Rows), len(payload.Questions)), payload), true, nil
	case "get_models_view":
		if err := noArguments(raw); err != nil {
			return mcpToolResult{}, true, err
		}
		rows, err := server.view.Models()
		if err != nil {
			return toolResultError("get_models_view failed: " + err.Error()), true, nil
		}
		return toolResult(fmt.Sprintf("models=%d", len(rows)), rows), true, nil
	case "get_issue_view":
		var args struct {
			Issue string `json:"issue"`
		}
		if err := decodeStrict(raw, &args); err != nil {
			return mcpToolResult{}, true, err
		}
		doc, err := server.view.Show(args.Issue)
		if err != nil {
			return toolResultError("get_issue_view failed: " + err.Error()), true, nil
		}
		return toolResult(fmt.Sprintf("issue %s found=%t", doc.Issue, doc.Found), doc), true, nil
	case "check_issue":
		var args struct {
			Issue string `json:"issue"`
		}
		if err := decodeStrict(raw, &args); err != nil {
			return mcpToolResult{}, true, err
		}
		result, err := server.view.Check(args.Issue)
		if err != nil {
			return toolResultError("check_issue failed: " + err.Error()), true, nil
		}
		return toolResult(result.Summary, result), true, nil
	case "get_questions":
		if err := noArguments(raw); err != nil {
			return mcpToolResult{}, true, err
		}
		rows, err := server.view.Questions()
		if err != nil {
			return toolResultError("get_questions failed: " + err.Error()), true, nil
		}
		return toolResult(fmt.Sprintf("questions=%d", len(rows)), rows), true, nil
	case "get_question_history":
		if err := noArguments(raw); err != nil {
			return mcpToolResult{}, true, err
		}
		rows, err := server.view.QuestionHistory()
		if err != nil {
			return toolResultError("get_question_history failed: " + err.Error()), true, nil
		}
		return toolResult(fmt.Sprintf("question history=%d", len(rows)), rows), true, nil
	case "list_agents":
		if err := noArguments(raw); err != nil {
			return mcpToolResult{}, true, err
		}
		doc, err := server.view.Agents()
		if err != nil {
			return toolResultError("list_agents failed: " + err.Error()), true, nil
		}
		return toolResult(fmt.Sprintf("agents rows=%d", len(doc.Rows)), doc), true, nil
	case "list_runs":
		if err := noArguments(raw); err != nil {
			return mcpToolResult{}, true, err
		}
		doc, err := server.view.Runs()
		if err != nil {
			return toolResultError("list_runs failed: " + err.Error()), true, nil
		}
		return toolResult(fmt.Sprintf("runs rows=%d", len(doc.Rows)), doc), true, nil
	case "list_interventions":
		var args struct {
			Issue string `json:"issue"`
			Limit int    `json:"limit"`
		}
		if err := decodeStrict(raw, &args); err != nil {
			return mcpToolResult{}, true, err
		}
		doc, err := server.view.Interventions(args.Issue, args.Limit)
		if err != nil {
			return toolResultError("list_interventions failed: " + err.Error()), true, nil
		}
		return toolResult(fmt.Sprintf("interventions count=%d", doc.Count), doc), true, nil
	case "get_issue_record":
		var args struct {
			Key, Issue string `json:"-"`
		}
		var rawArgs struct {
			Key   string `json:"key"`
			Issue string `json:"issue"`
		}
		if err := decodeStrict(raw, &rawArgs); err != nil {
			return mcpToolResult{}, true, err
		}
		args.Key, args.Issue = rawArgs.Key, rawArgs.Issue
		record, err := server.view.Record(args.Key, args.Issue)
		if err != nil {
			return toolResultError("get_issue_record failed: " + err.Error()), true, nil
		}
		return toolResult(fmt.Sprintf("record lines=%d collections=%d", len(record.Whole), len(record.Collections)), record), true, nil
	case "get_log":
		var args struct {
			Key, Issue, Collection string `json:"-"`
		}
		var rawArgs struct {
			Key        string `json:"key"`
			Issue      string `json:"issue"`
			Collection string `json:"collection"`
		}
		if err := decodeStrict(raw, &rawArgs); err != nil {
			return mcpToolResult{}, true, err
		}
		args.Key, args.Issue, args.Collection = rawArgs.Key, rawArgs.Issue, rawArgs.Collection
		lines, err := server.view.LogLines(args.Key, args.Issue, args.Collection)
		if err != nil {
			return toolResultError("get_log failed: " + err.Error()), true, nil
		}
		return toolResult(fmt.Sprintf("log lines=%d", len(lines)), map[string]any{"lines": lines}), true, nil
	case "get_history_stat":
		var rawArgs struct {
			Key      string `json:"key"`
			Issue    string `json:"issue"`
			Instance string `json:"instance"`
		}
		if err := decodeStrict(raw, &rawArgs); err != nil {
			return mcpToolResult{}, true, err
		}
		stat, err := server.view.HistoryStat(rawArgs.Key, rawArgs.Issue, rawArgs.Instance)
		if err != nil {
			return toolResultError("get_history_stat failed: " + err.Error()), true, nil
		}
		return toolResult("history stat", stat), true, nil
	case "get_journal_entry":
		var rawArgs struct {
			Key      string `json:"key"`
			Issue    string `json:"issue"`
			Instance string `json:"instance"`
			CallID   string `json:"call_id"`
		}
		if err := decodeStrict(raw, &rawArgs); err != nil {
			return mcpToolResult{}, true, err
		}
		lines, err := server.view.JournalEntry(rawArgs.Key, rawArgs.Issue, rawArgs.Instance, rawArgs.CallID)
		if err != nil {
			return toolResultError("get_journal_entry failed: " + err.Error()), true, nil
		}
		return toolResult(fmt.Sprintf("journal lines=%d", len(lines)), map[string]any{"lines": lines}), true, nil
	case "get_issue_analysis":
		var rawArgs struct {
			Key   string `json:"key"`
			Issue string `json:"issue"`
		}
		if err := decodeStrict(raw, &rawArgs); err != nil {
			return mcpToolResult{}, true, err
		}
		lines, err := server.view.Analysis(rawArgs.Key, rawArgs.Issue)
		if err != nil {
			return toolResultError("get_issue_analysis failed: " + err.Error()), true, nil
		}
		return toolResult(fmt.Sprintf("analysis lines=%d", len(lines)), lines), true, nil
	case "get_issue_graph":
		var rawArgs struct {
			Key   string `json:"key"`
			Issue string `json:"issue"`
			Width int    `json:"width"`
		}
		if err := decodeStrict(raw, &rawArgs); err != nil {
			return mcpToolResult{}, true, err
		}
		lines, err := server.view.Graph(rawArgs.Key, rawArgs.Issue, rawArgs.Width)
		if err != nil {
			return toolResultError("get_issue_graph failed: " + err.Error()), true, nil
		}
		return toolResult(fmt.Sprintf("graph lines=%d", len(lines)), lines), true, nil
	case "get_mcp_servers":
		var rawArgs struct {
			Key   string `json:"key"`
			Issue string `json:"issue"`
			Step  string `json:"step"`
		}
		if err := decodeStrict(raw, &rawArgs); err != nil {
			return mcpToolResult{}, true, err
		}
		servers, err := server.view.MCPServers(rawArgs.Key, rawArgs.Issue, rawArgs.Step)
		if err != nil {
			return toolResultError("get_mcp_servers failed: " + err.Error()), true, nil
		}
		return toolResult(fmt.Sprintf("mcp servers=%d", len(servers)), map[string]any{"servers": servers}), true, nil
	case "get_answer_context":
		var rawArgs struct {
			Ticket uint64 `json:"ticket"`
			Issue  string `json:"issue"`
		}
		if err := decodeStrict(raw, &rawArgs); err != nil {
			return mcpToolResult{}, true, err
		}
		context, err := server.view.AnswerContext(rawArgs.Ticket, rawArgs.Issue)
		if err != nil {
			return toolResultError("get_answer_context failed: " + err.Error()), true, nil
		}
		return toolResult(fmt.Sprintf("ticket %d answer context", context.Entry.Ticket), context), true, nil
	case "remove_terminal_link":
		var rawArgs struct {
			Bucket string `json:"bucket"`
			Key    string `json:"key"`
		}
		if err := decodeStrict(raw, &rawArgs); err != nil {
			return mcpToolResult{}, true, err
		}
		if err := server.view.RemoveTerminalLink(rawArgs.Bucket, rawArgs.Key); err != nil {
			return toolResultError("remove_terminal_link failed: " + err.Error()), true, nil
		}
		return toolResult("removed terminal link", map[string]any{"removed": true, "bucket": rawArgs.Bucket, "key": rawArgs.Key}), true, nil
	}
	return mcpToolResult{}, false, nil
}
