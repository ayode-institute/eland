// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"encoding/json"
	"fmt"

	jobspkg "github.com/ayode-institute/eland/internal/jobs"
)

func jobToolDefinitions() []mcpTool {
	return []mcpTool{
		{
			Name:        "get_scheduled_jobs",
			Description: "Query Eland's operator-scheduled jobs. Each job carries its id, configured name, schedule, executable, arguments, log path template, most recent run, next scheduled run in daemon local-time schedule semantics, and most recent recorded exit code. Executions are listed newest first and paged with limit and offset; an optional job selector narrows the result to one job by id, 1-based index or executable path.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"job":    map[string]any{"type": "string", "description": "Optional scheduled job selector: job id, 1-based index, or executable path"},
					"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "description": "Executions per page, newest first (default 20)"},
					"offset": map[string]any{"type": "integer", "minimum": 0, "description": "Executions to skip from the newest (default 0)"},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "get_scheduled_job_logs",
			Description: "Return the stdout and stderr logs for one execution of one operator-scheduled job. New executions carry separate stdout and stderr streams alongside the configured combined log; older executions without sidecar files return their combined log in combined.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"job":       map[string]any{"type": "string", "description": "Scheduled job selector: job id, 1-based index, or executable path"},
					"execution": map[string]any{"type": "string", "description": "Execution id from get_scheduled_jobs"},
				},
				"required":             []string{"job", "execution"},
				"additionalProperties": false,
			},
		},
	}
}

func (server *mcpHandler) callJobTool(name string, raw json.RawMessage) (mcpToolResult, bool, error) {
	switch name {
	case "get_scheduled_jobs":
		var args struct {
			Job    string `json:"job"`
			Limit  int    `json:"limit"`
			Offset int    `json:"offset"`
		}
		if err := decodeStrict(raw, &args); err != nil {
			return mcpToolResult{}, true, err
		}
		view, err := server.jobs.ScheduledJobs(jobspkg.QueryOptions{Job: args.Job, Limit: args.Limit, Offset: args.Offset})
		if err != nil {
			return toolResultError("get_scheduled_jobs failed: " + err.Error()), true, nil
		}
		return toolResult(fmt.Sprintf("scheduled jobs=%d executions=%d total=%d", len(view.Jobs), len(view.Executions), view.Total), view), true, nil
	case "get_scheduled_job_logs":
		var args struct {
			Job       string `json:"job"`
			Execution string `json:"execution"`
		}
		if err := decodeStrict(raw, &args); err != nil {
			return mcpToolResult{}, true, err
		}
		if server.jobs == nil {
			return toolResultError("get_scheduled_job_logs failed: scheduled jobs are not enabled"), true, nil
		}
		logs, err := server.jobs.ExecutionLogs(args.Job, args.Execution)
		if err != nil {
			return toolResultError("get_scheduled_job_logs failed: " + err.Error()), true, nil
		}
		return toolResult(fmt.Sprintf("job %s execution %s stdout=%d stderr=%d", logs.JobID, logs.ExecutionID, len(logs.Stdout), len(logs.Stderr)), logs), true, nil
	}
	return mcpToolResult{}, false, nil
}
