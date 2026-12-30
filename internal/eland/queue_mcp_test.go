// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ayode-institute/nyala"
)

func TestMCPQueueTools(t *testing.T) {
	inspector, _, queue := testQueueInspector(t)
	if _, err := queue.Enqueue(context.Background(), "board", nyala.Job{Kind: "board-transition", Payload: json.RawMessage(`{"x":1}`)}); err != nil {
		t.Fatal(err)
	}
	server := &mcpHandler{queues: inspector}
	result, handled, err := server.callQueueTool("list_queues", json.RawMessage(`{}`))
	if err != nil || !handled || result.IsError {
		t.Fatalf("list_queues handled=%t err=%v result=%+v", handled, err, result)
	}
	list, ok := result.StructuredContent.(QueueList)
	if !ok || !list.Enabled || len(list.Queues) != 1 || list.Queues[0].ID != "queue:board" {
		t.Fatalf("list_queues = %+v", result.StructuredContent)
	}
	result, handled, err = server.callQueueTool("get_queue_messages", json.RawMessage(`{"queue":"queue:board"}`))
	if err != nil || !handled || result.IsError {
		t.Fatalf("get_queue_messages handled=%t err=%v result=%+v", handled, err, result)
	}
	messages, ok := result.StructuredContent.(QueueMessages)
	if !ok || len(messages.Messages) != 1 || messages.Messages[0].Kind != "board-transition" {
		t.Fatalf("get_queue_messages = %+v", result.StructuredContent)
	}
	missing, handled, err := server.callQueueTool("get_queue_messages", json.RawMessage(`{"queue":"queue:nope"}`))
	if err != nil || !handled || !missing.IsError {
		t.Fatalf("missing queue handled=%t err=%v result=%+v", handled, err, missing)
	}
}
