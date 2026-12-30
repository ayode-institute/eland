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
	"time"

	"github.com/ayode-institute/nyala"
)

func testQueueInspector(t *testing.T) (*QueueInspector, *nyala.Memory, *nyala.Queue) {
	t.Helper()
	store := nyala.NewMemory()
	queue := nyala.New(store)
	now := time.Date(2026, 12, 30, 3, 0, 0, 0, time.UTC)
	inspector := &QueueInspector{
		storeRoot: "/queue",
		now:       func() time.Time { return now },
		openStore: func(string, string) (nyala.Store, error) { return store, nil },
	}
	return inspector, store, queue
}

func TestQueuesListWorkAndDeadLetterAndMessagesInHeadOrder(t *testing.T) {
	inspector, _, queue := testQueueInspector(t)
	ctx := context.Background()
	first, err := queue.Enqueue(ctx, "board", nyala.Job{Kind: "board-transition", Payload: json.RawMessage(`{"issue":"o/p#1"}`)})
	if err != nil {
		t.Fatal(err)
	}
	second, err := queue.Enqueue(ctx, "board", nyala.Job{Kind: "board-transition", Payload: json.RawMessage(`{"issue":"o/p#2"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := queue.Claim(ctx, "board", "worker:1"); err != nil {
		t.Fatal(err)
	}
	dead, err := queue.Enqueue(ctx, "dlq-test", nyala.Job{Kind: "board-transition", MaxAttempts: 1, Payload: json.RawMessage(`{"issue":"o/p#3"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := queue.Claim(ctx, "dlq-test", "worker:1"); err != nil {
		t.Fatal(err)
	}
	if err := queue.Retry(ctx, "dlq-test", dead, "worker:1", "handler failed", false); err != nil {
		t.Fatal(err)
	}
	list, err := inspector.Queues(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !list.Enabled || len(list.Queues) != 3 {
		t.Fatalf("queues = %+v, want work + empty dlq partition + dead-letter", list.Queues)
	}
	work := list.Queues[0]
	if work.ID != "queue:board" || work.Kind != "work" || work.Name != "board" || work.Depth != 2 || work.Inflight != 1 {
		t.Fatalf("work summary = %+v", work)
	}
	dlq := list.Queues[2]
	if dlq.ID != "deadletter:dlq-test" || dlq.Kind != "deadletter" || dlq.Depth != 1 || dlq.DeadLetter != 1 {
		t.Fatalf("deadletter summary = %+v", dlq)
	}

	messages, err := inspector.QueueMessages(ctx, "queue:board")
	if err != nil {
		t.Fatal(err)
	}
	if len(messages.Messages) != 2 || messages.Messages[0].Seq != first.Seq || messages.Messages[1].Seq != second.Seq {
		t.Fatalf("board messages = %+v", messages.Messages)
	}
	if messages.Messages[0].State != "inflight" || messages.Messages[0].Lease == nil ||
		messages.Messages[0].Lease.Owner != "worker:1" || messages.Messages[1].State != "queued" {
		t.Fatalf("board message states = %+v", messages.Messages)
	}
	var raw map[string]any
	if err := json.Unmarshal(messages.Messages[0].Message, &raw); err != nil || raw["kind"] != "board-transition" || raw["payload"] == nil {
		t.Fatalf("raw message = %s err=%v", messages.Messages[0].Message, err)
	}

	deadMessages, err := inspector.QueueMessages(ctx, "deadletter:dlq-test")
	if err != nil {
		t.Fatal(err)
	}
	if len(deadMessages.Messages) != 1 || deadMessages.Messages[0].State != "dead-letter" ||
		deadMessages.Messages[0].Reason != "handler failed" || deadMessages.Messages[0].Seq != dead.Seq {
		t.Fatalf("deadletter messages = %+v", deadMessages.Messages)
	}
}

func TestQueuesLaunchRowAndMessages(t *testing.T) {
	launch := &LaunchQueue{
		entries: map[uint64]LaunchEntry{
			2: {Ticket: 2, Kind: "route", Status: LaunchStatusRunning, RequestedAt: "2026-12-30T01:00:00Z", UpdatedAt: "2026-12-30T01:01:00Z", Attempts: 1},
			1: {Ticket: 1, Kind: "run", Status: LaunchStatusQueued, RequestedAt: "2026-12-30T00:59:00Z", Attempts: 0},
		},
		nextTicket: 3,
	}
	inspector := &QueueInspector{now: time.Now, launchQueue: launch}
	list, err := inspector.Queues(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Queues) != 1 || list.Queues[0].ID != "launch" || list.Queues[0].Depth != 2 || list.Queues[0].Inflight != 1 {
		t.Fatalf("launch queues = %+v", list.Queues)
	}
	messages, err := inspector.QueueMessages(context.Background(), "launch")
	if err != nil {
		t.Fatal(err)
	}
	if len(messages.Messages) != 2 || messages.Messages[0].Seq != 1 || messages.Messages[1].Seq != 2 {
		t.Fatalf("launch messages = %+v", messages.Messages)
	}
	if messages.Messages[1].State != LaunchStatusRunning {
		t.Fatalf("launch running message = %+v", messages.Messages[1])
	}
}
