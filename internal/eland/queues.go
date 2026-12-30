// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ayode-institute/nyala"
)

// QueueSummary is one queue visible to a reader: Eland's launch queue, one
// Nyala work partition, or one Nyala dead-letter queue.
type QueueSummary struct {
	ID               string `json:"id"`
	Kind             string `json:"kind"`
	Name             string `json:"name"`
	Partition        string `json:"partition,omitempty"`
	Depth            int    `json:"depth"`
	Inflight         int    `json:"inflight"`
	LeasesExpiring   int    `json:"leasesExpiring,omitempty"`
	DeadLetter       int    `json:"deadLetter,omitempty"`
	AvailableAt      string `json:"availableAt,omitempty"`
	OldestEnqueuedAt string `json:"oldestEnqueuedAt,omitempty"`
	Error            string `json:"error,omitempty"`
}

// QueueList is the list_queues result.
type QueueList struct {
	Enabled   bool           `json:"enabled"`
	StoreRoot string         `json:"storeRoot,omitempty"`
	ReadAt    string         `json:"readAt"`
	Error     string         `json:"error,omitempty"`
	Queues    []QueueSummary `json:"queues"`
}

// QueueLease is the claim metadata attached to one in-flight message.
type QueueLease struct {
	ID         string `json:"id,omitempty"`
	Seq        uint64 `json:"seq,omitempty"`
	Owner      string `json:"owner,omitempty"`
	LeaseUntil string `json:"leaseUntil,omitempty"`
}

// QueueMessage is one message in a queue with its display metadata and the
// complete stored JSON document.
type QueueMessage struct {
	Index       int             `json:"index"`
	Seq         uint64          `json:"seq,omitempty"`
	ID          string          `json:"id,omitempty"`
	Kind        string          `json:"kind,omitempty"`
	State       string          `json:"state,omitempty"`
	Attempts    int             `json:"attempts,omitempty"`
	MaxAttempts int             `json:"maxAttempts,omitempty"`
	EnqueuedAt  string          `json:"enqueuedAt,omitempty"`
	Lease       *QueueLease     `json:"lease,omitempty"`
	Reason      string          `json:"reason,omitempty"`
	At          string          `json:"at,omitempty"`
	Error       string          `json:"error,omitempty"`
	Message     json.RawMessage `json:"message"`
}

// QueueMessages is the get_queue_messages result.
type QueueMessages struct {
	Queue    QueueSummary   `json:"queue"`
	ReadAt   string         `json:"readAt"`
	Messages []QueueMessage `json:"messages"`
}

// QueueInspector reads Eland's launch queue and the Nyala queue store without
// mutating either.
type QueueInspector struct {
	storeRoot     string
	controlSocket string
	launchQueue   *LaunchQueue
	now           func() time.Time
	openStore     func(root, socket string) (nyala.Store, error)
}

// NewQueueInspector builds the read-only queue reader for one Eland instance.
func NewQueueInspector(config RegistryConfig, launchQueue *LaunchQueue, now func() time.Time) *QueueInspector {
	if now == nil {
		now = time.Now
	}
	storeRoot, _ := queueStoreRoot(config)
	if storeRoot == "" && strings.TrimSpace(config.RegistryDirectory) != "" {
		storeRoot = filepath.Join(config.RegistryDirectory, "_queue")
	}
	return &QueueInspector{
		storeRoot:     storeRoot,
		controlSocket: RegistryControlSocket(config),
		launchQueue:   launchQueue,
		now:           now,
		openStore:     openNyalaStore,
	}
}

func openNyalaStore(root, socket string) (nyala.Store, error) {
	if strings.TrimSpace(socket) != "" {
		return nyala.OpenSassaby(root, nyala.WithControlSocket(socket))
	}
	return nyala.OpenSassaby(root)
}

func queueTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func (q *QueueInspector) readAt() string {
	return q.now().UTC().Format(time.RFC3339Nano)
}

// Queues returns every queue in use by this Eland instance.
func (q *QueueInspector) Queues(ctx context.Context) (QueueList, error) {
	if q == nil {
		return QueueList{Enabled: false, ReadAt: time.Now().UTC().Format(time.RFC3339Nano), Queues: []QueueSummary{}}, nil
	}
	view := QueueList{Enabled: true, StoreRoot: q.storeRoot, ReadAt: q.readAt(), Queues: []QueueSummary{}}
	if q.launchQueue != nil {
		view.Queues = append(view.Queues, q.launchSummary())
	}
	if strings.TrimSpace(q.storeRoot) == "" || q.openStore == nil {
		return view, nil
	}
	store, err := q.openStore(q.storeRoot, q.controlSocket)
	if err != nil {
		view.Error = err.Error()
		return view, nil
	}
	queue := nyala.New(store)
	partitions, partitionErr := queue.Partitions(ctx)
	if partitionErr != nil {
		view.Error = partitionErr.Error()
	}
	deadPartitions, _ := store.List("deadletter")
	merged := map[string]bool{}
	for _, partition := range partitions {
		merged[partition] = true
	}
	for _, name := range deadPartitions {
		merged[strings.ReplaceAll(name, "%2F", "/")] = true
	}
	names := make([]string, 0, len(merged))
	for name := range merged {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, partition := range names {
		status, statusErr := queue.Status(ctx, partition)
		summary := QueueSummary{
			ID:        "queue:" + partition,
			Kind:      "work",
			Name:      partition,
			Partition: partition,
		}
		if statusErr != nil {
			summary.Error = statusErr.Error()
		} else {
			summary.Depth = status.Depth
			summary.Inflight = status.Inflight
			summary.LeasesExpiring = status.LeasesExpiring
			summary.DeadLetter = status.DeadLetter
			summary.AvailableAt = queueTime(status.AvailableAt)
			summary.OldestEnqueuedAt = queueTime(status.OldestEnqueuedAt)
		}
		view.Queues = append(view.Queues, summary)
		if summary.DeadLetter > 0 {
			view.Queues = append(view.Queues, QueueSummary{
				ID:         "deadletter:" + partition,
				Kind:       "deadletter",
				Name:       partition + " (dead-letter)",
				Partition:  partition,
				Depth:      summary.DeadLetter,
				DeadLetter: summary.DeadLetter,
			})
		}
	}
	return view, nil
}

func (q *QueueInspector) launchSummary() QueueSummary {
	status := q.launchQueue.Status()
	summary := QueueSummary{ID: "launch", Kind: "launch", Name: "launch", Depth: len(status.Entries)}
	if status.LastError != "" {
		summary.Error = status.LastError
	}
	var oldest string
	for _, entry := range status.Entries {
		if entry.Status == LaunchStatusRunning {
			summary.Inflight++
		}
		if entry.Status != LaunchStatusTerminal && oldest == "" {
			oldest = entry.RequestedAt
		}
	}
	summary.OldestEnqueuedAt = oldest
	return summary
}

// QueueMessages returns every message in one queue in its queue order.
func (q *QueueInspector) QueueMessages(ctx context.Context, queueID string) (QueueMessages, error) {
	if q == nil {
		return QueueMessages{}, errors.New("queues are not enabled")
	}
	queueID = strings.TrimSpace(queueID)
	if queueID == "" {
		return QueueMessages{}, errors.New("queue is required")
	}
	switch {
	case queueID == "launch":
		if q.launchQueue == nil {
			return QueueMessages{}, errors.New("the launch queue is not enabled")
		}
		return q.launchMessages(), nil
	case strings.HasPrefix(queueID, "queue:"):
		return q.nyalaMessages(ctx, "work", strings.TrimPrefix(queueID, "queue:"))
	case strings.HasPrefix(queueID, "deadletter:"):
		return q.nyalaMessages(ctx, "deadletter", strings.TrimPrefix(queueID, "deadletter:"))
	default:
		return QueueMessages{}, fmt.Errorf("unknown queue %q", queueID)
	}
}

func (q *QueueInspector) launchMessages() QueueMessages {
	status := q.launchQueue.Status()
	view := QueueMessages{Queue: q.launchSummary(), ReadAt: q.readAt(), Messages: []QueueMessage{}}
	for index, entry := range status.Entries {
		raw, err := json.Marshal(entry)
		if err != nil {
			raw = json.RawMessage("null")
		}
		message := QueueMessage{
			Index: index, Seq: entry.Ticket, ID: fmt.Sprintf("ticket:%d", entry.Ticket),
			Kind: entry.Kind, State: entry.Status, Attempts: entry.Attempts,
			EnqueuedAt: entry.RequestedAt, At: entry.UpdatedAt, Error: entry.LastError,
			Message: raw,
		}
		if entry.Suspension != nil {
			message.Reason = string(entry.Suspension.Reason)
		}
		view.Messages = append(view.Messages, message)
	}
	return view
}

type nyalaState struct {
	HeadSeq     uint64        `json:"headSeq"`
	NextSeq     uint64        `json:"nextSeq"`
	AvailableAt time.Time     `json:"availableAt,omitempty"`
	Inflight    []nyala.Lease `json:"inflight,omitempty"`
}

func escapeQueuePartition(partition string) string {
	return strings.ReplaceAll(partition, "/", "%2F")
}

func (q *QueueInspector) nyalaMessages(ctx context.Context, kind, partition string) (QueueMessages, error) {
	partition = strings.TrimSpace(partition)
	if partition == "" {
		return QueueMessages{}, errors.New("queue partition is required")
	}
	if strings.TrimSpace(q.storeRoot) == "" || q.openStore == nil {
		return QueueMessages{}, errors.New("the Nyala queue store is not configured")
	}
	store, err := q.openStore(q.storeRoot, q.controlSocket)
	if err != nil {
		return QueueMessages{}, err
	}
	queue := nyala.New(store)
	known := false
	switch kind {
	case "work":
		partitions, listErr := queue.Partitions(ctx)
		if listErr != nil {
			return QueueMessages{}, listErr
		}
		for _, candidate := range partitions {
			if candidate == partition {
				known = true
				break
			}
		}
	case "deadletter":
		deadPartitions, listErr := store.List("deadletter")
		if listErr != nil {
			return QueueMessages{}, listErr
		}
		for _, candidate := range deadPartitions {
			if strings.ReplaceAll(candidate, "%2F", "/") == partition {
				known = true
				break
			}
		}
	}
	if !known {
		return QueueMessages{}, fmt.Errorf("queue %q not found", kind+":"+partition)
	}
	summary, err := q.nyalaSummary(ctx, queue, kind, partition)
	if err != nil {
		return QueueMessages{}, err
	}
	view := QueueMessages{Queue: summary, ReadAt: q.readAt(), Messages: []QueueMessage{}}
	switch kind {
	case "work":
		jobs, err := queue.Peek(ctx, partition)
		if err != nil {
			return QueueMessages{}, err
		}
		leases := map[uint64]nyala.Lease{}
		if data, _, stateErr := store.Read("queue/" + escapeQueuePartition(partition) + "/@state"); stateErr == nil && len(data) > 0 {
			var state nyalaState
			if json.Unmarshal(data, &state) == nil {
				for _, lease := range state.Inflight {
					leases[lease.Seq] = lease
				}
			}
		}
		for index, job := range jobs {
			message := QueueMessage{
				Index: index, Seq: job.Seq, ID: job.ID, Kind: job.Kind,
				State: "queued", Attempts: job.Attempts, MaxAttempts: job.MaxAttempts,
				EnqueuedAt: queueTime(job.EnqueuedAt), Error: job.LastError,
			}
			if lease, ok := leases[job.Seq]; ok {
				message.State = "inflight"
				message.Lease = &QueueLease{ID: lease.ID, Seq: lease.Seq, Owner: lease.Owner, LeaseUntil: queueTime(lease.LeaseUntil)}
			}
			raw := json.RawMessage(nil)
			if data, _, readErr := store.Read(fmt.Sprintf("queue/%s/@%016d", escapeQueuePartition(partition), job.Seq)); readErr == nil && len(data) > 0 {
				raw = append(json.RawMessage(nil), data...)
			}
			if len(raw) == 0 {
				if encoded, encodeErr := json.Marshal(job); encodeErr == nil {
					raw = encoded
				} else {
					raw = json.RawMessage("null")
				}
			}
			message.Message = raw
			view.Messages = append(view.Messages, message)
		}
	case "deadletter":
		items, err := queue.DeadLetters(ctx, partition)
		if err != nil {
			return QueueMessages{}, err
		}
		for index, item := range items {
			raw, encodeErr := json.Marshal(item)
			if encodeErr != nil {
				raw = json.RawMessage("null")
			}
			view.Messages = append(view.Messages, QueueMessage{
				Index: index, Seq: item.Seq, ID: item.ID, Kind: item.Kind,
				State: "dead-letter", Attempts: item.Attempts, Reason: item.Reason,
				At: queueTime(item.At), Error: item.LastError, Message: raw,
			})
		}
	}
	return view, nil
}

func (q *QueueInspector) nyalaSummary(ctx context.Context, queue *nyala.Queue, kind, partition string) (QueueSummary, error) {
	status, err := queue.Status(ctx, partition)
	if err != nil {
		return QueueSummary{}, err
	}
	summary := QueueSummary{Partition: partition}
	if kind == "deadletter" {
		summary.ID = "deadletter:" + partition
		summary.Kind = "deadletter"
		summary.Name = partition + " (dead-letter)"
		summary.Depth = status.DeadLetter
		summary.DeadLetter = status.DeadLetter
		return summary, nil
	}
	summary.ID = "queue:" + partition
	summary.Kind = "work"
	summary.Name = partition
	summary.Depth = status.Depth
	summary.Inflight = status.Inflight
	summary.LeasesExpiring = status.LeasesExpiring
	summary.DeadLetter = status.DeadLetter
	summary.AvailableAt = queueTime(status.AvailableAt)
	summary.OldestEnqueuedAt = queueTime(status.OldestEnqueuedAt)
	return summary, nil
}
