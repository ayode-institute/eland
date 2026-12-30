// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"encoding/json"
	"fmt"
)

func queueToolDefinitions() []mcpTool {
	return []mcpTool{
		{
			Name:        "list_queues",
			Description: "List every Nyala queue in use by this Eland instance: Nyala work queues and their dead-letter queues. Each queue carries its stable id, kind, name, partition, depth, inflight count, expiring leases, dead-letter count, availability and oldest enqueue time. Reads are read-only and report store errors explicitly. The Eland launch queue is served separately by list_queue.",
			InputSchema: emptySchema(),
		},
		{
			Name:        "get_queue_messages",
			Description: "Return every message in one Nyala queue in queue order (head first for work queues, stored order for dead-letter queues), with display metadata and the complete stored JSON document for each message.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"queue": map[string]any{"type": "string", "description": "Nyala queue id from list_queues (queue:<partition> or deadletter:<partition>)"},
				},
				"required":             []string{"queue"},
				"additionalProperties": false,
			},
		},
	}
}

func (server *mcpHandler) callQueueTool(name string, raw json.RawMessage) (mcpToolResult, bool, error) {
	switch name {
	case "list_queues":
		if err := noArguments(raw); err != nil {
			return mcpToolResult{}, true, err
		}
		view, err := server.queues.Queues(context.Background())
		if err != nil {
			return toolResultError("list_queues failed: " + err.Error()), true, nil
		}
		if view.Queues == nil {
			view.Queues = []QueueSummary{}
		}
		summary := fmt.Sprintf("queues=%d", len(view.Queues))
		if view.Error != "" {
			summary += " error=" + view.Error
		}
		return toolResult(summary, view), true, nil
	case "get_queue_messages":
		var args struct {
			Queue string `json:"queue"`
		}
		if err := decodeStrict(raw, &args); err != nil {
			return mcpToolResult{}, true, err
		}
		view, err := server.queues.QueueMessages(context.Background(), args.Queue)
		if err != nil {
			return toolResultError("get_queue_messages failed: " + err.Error()), true, nil
		}
		if view.Messages == nil {
			view.Messages = []QueueMessage{}
		}
		return toolResult(fmt.Sprintf("queue %s messages=%d", view.Queue.ID, len(view.Messages)), view), true, nil
	}
	return mcpToolResult{}, false, nil
}
