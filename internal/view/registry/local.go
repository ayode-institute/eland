// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package registry

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/eland/internal/view/sassaby"
)

// Source names where a reader found the current record.
type Source string

const (
	// SourceLocal is a `state/liveness.json` or `state/supervision.json` file.
	SourceLocal Source = "local"
	// SourceLegacy is an `@liveness` or `@supervision` registry collection, read
	// only when the local file is absent.
	SourceLegacy Source = "legacy"
)

// Current is one leaf's current state, with the provenance of each half.
//
// The two records are independent: a leaf can carry a local liveness snapshot
// and fall back to a legacy supervision row, or the reverse. LivenessSource is
// empty when neither record exists, which is the caller's cue to report the
// instance as unmeasured rather than dead.
type Current struct {
	Liveness    *records.Liveness
	Supervision *records.Supervision
	// Lease is the writer's route-level lease snapshot, absent when no
	// `state/lease.json` was recorded. A missing snapshot is not "no lease
	// held": that is a recorded row with state "none".
	Lease *records.Lease
	// LeaseError is a snapshot that exists but cannot be read. It is reported
	// without changing the liveness verdict: an unreadable optional row must not
	// turn a working instance into a dead one.
	LeaseError string
	// Workflow is the writer's canonical workflow snapshot. It is separate from
	// the liveness verdict and from the lease state.
	Workflow *records.Workflow
	// WorkflowError is a workflow snapshot that exists but cannot be read.
	WorkflowError     string
	LivenessSource    Source
	SupervisionSource Source
	// StateDir is the directory the local files were expected under, whether or
	// not they existed. It is reported so a reader can say where it looked.
	StateDir string
	// Storage is the `@session.storage` object that named the directory, when one
	// did. It is nil when the path was derived from the storage root.
	Storage *records.Storage
}

// StorageRefs returns the newest `@session` row's storage references, or nil when
// no row carries any.
//
// The newest stop row may predate the storage object, so the collection is read
// and searched backwards rather than trusting the last row. The collection is
// small — one row per instance that worked the issue — and this is the only read
// that can recover the paths a ready row recorded.
// observerLiveKey is the observer slot Blesbok gives a transition validator or
// arbiter: <leaf>-observer-<16 hex>. It is not a worker's storage address.
var observerLiveKey = regexp.MustCompile(`-observer-[0-9a-f]{16}$`)

func (l *Leaf) StorageRefs() (*records.Storage, error) {
	rows, err := sassaby.All(filepath.Join(l.Path, "@session"))
	if err != nil {
		if errors.Is(err, sassaby.ErrNoRecord) {
			return nil, nil
		}
		return nil, err
	}
	// An observer (transition validator, arbiter) writes its own @session row
	// with its own storage. The worker's row names the step's run; an observer
	// row is a fallback only when no worker row carries storage.
	var observer *records.Storage
	for index := len(rows) - 1; index >= 0; index-- {
		row, err := records.DecodeSession(rows[index].Bytes)
		if err != nil {
			return nil, err
		}
		if row.Storage == nil {
			continue
		}
		if observerLiveKey.MatchString(row.LiveKey) {
			if observer == nil {
				observer = row.Storage
			}
			continue
		}
		return row.Storage, nil
	}
	return observer, nil
}

// DerivedIssueDir returns the storage issue directory implied by the storage
// root and the leaf's address, and whether that path could be derived.
//
// The storage layout names a leaf by its project and its decimal issue number,
// not by the registry's sharded geometry:
//
//	<storage-root>/<project>/<issue>
//
// The leaf's own path supplies both facts, so a reader needs no second address
// function and cannot disagree with the writer about where a run wrote.
func (l *Leaf) DerivedIssueDir() (string, bool) {
	if l.storageRoot == "" || l.Rel == "" {
		return "", false
	}
	parts := strings.Split(filepath.ToSlash(l.Rel), "/")
	if len(parts) < 2 {
		return "", false
	}
	project := parts[0]
	base := parts[len(parts)-1]
	dash := strings.LastIndexByte(base, '-')
	if dash < 0 {
		return "", false
	}
	number, err := strconv.ParseInt(base[dash+1:], 10, 64)
	if err != nil || number < 1 {
		return "", false
	}
	return filepath.Join(l.storageRoot, project, strconv.FormatInt(number, 10)), true
}

// DerivedStateDir returns the state directory implied by the storage root and
// the leaf's address.
func (l *Leaf) DerivedStateDir() (string, bool) {
	dir, ok := l.DerivedIssueDir()
	if !ok {
		return "", false
	}
	return filepath.Join(dir, "state"), true
}

// currentStateDir resolves the local state directory, preferring the references
// the writer published and falling back to the storage root.
func (l *Leaf) currentStateDir() (string, *records.Storage, error) {
	storage, err := l.StorageRefs()
	if err != nil {
		return "", nil, err
	}
	if storage != nil {
		dir := storage.StateDir
		if dir == "" && storage.IssueDir != "" {
			dir = filepath.Join(storage.IssueDir, "state")
		}
		if dir != "" {
			if !filepath.IsAbs(dir) {
				return "", storage, fmt.Errorf("@session.storage.stateDir %q is relative; storage paths must be absolute", dir)
			}
			return filepath.Clean(dir), storage, nil
		}
	}
	if dir, ok := l.DerivedStateDir(); ok {
		return dir, storage, nil
	}
	return "", storage, nil
}

// Current reads the leaf's current liveness and supervision records.
//
// The local snapshots are authoritative when present. The legacy collections are
// read only for the half that is absent, so a leaf migrating from the old
// contract is read without inventing a death for the half that has not moved
// yet. An absent local file is not an error; an unreadable one is.
func (l *Leaf) Current() (Current, error) {
	current := Current{}
	stateDir, storage, err := l.currentStateDir()
	if err != nil {
		return current, err
	}
	current.StateDir = stateDir
	current.Storage = storage

	if stateDir != "" {
		liveness, present, err := readLivenessFile(filepath.Join(stateDir, "liveness.json"))
		if err != nil {
			return current, err
		}
		if present {
			current.Liveness, current.LivenessSource = liveness, SourceLocal
		}
		supervision, present, err := readSupervisionFile(filepath.Join(stateDir, "supervision.json"))
		if err != nil {
			return current, err
		}
		if present {
			current.Supervision, current.SupervisionSource = supervision, SourceLocal
		}
		lease, present, err := readLeaseFile(filepath.Join(stateDir, "lease.json"))
		switch {
		case err != nil:
			// The lease row is route-level evidence, not the liveness measurement.
			// A malformed optional row is reported as a refused lease, not as a dead
			// instance; the writer's liveness row still stands.
			current.LeaseError = err.Error()
		case present:
			current.Lease = lease
		}
		workflow, present, err := readWorkflowFile(filepath.Join(stateDir, "workflow.json"))
		switch {
		case err != nil:
			current.WorkflowError = err.Error()
		case present:
			current.Workflow = workflow
		}
	}

	if current.Liveness == nil {
		liveness, err := l.Liveness()
		if err != nil {
			return current, err
		}
		if liveness != nil {
			current.Liveness, current.LivenessSource = liveness, SourceLegacy
		}
	}
	if current.Supervision == nil {
		supervision, err := l.Supervision()
		if err != nil {
			return current, err
		}
		if supervision != nil {
			current.Supervision, current.SupervisionSource = supervision, SourceLegacy
		}
	}
	return current, nil
}

// readLivenessFile reads one local liveness snapshot.
func readLivenessFile(path string) (*records.Liveness, bool, error) {
	body, present, err := readSnapshot(path)
	if err != nil || !present {
		return nil, present, err
	}
	row, err := records.DecodeLiveness(body)
	if err != nil {
		return nil, true, fmt.Errorf("%s: %w", path, err)
	}
	return &row, true, nil
}

// readSupervisionFile reads one local supervision snapshot.
func readSupervisionFile(path string) (*records.Supervision, bool, error) {
	body, present, err := readSnapshot(path)
	if err != nil || !present {
		return nil, present, err
	}
	row, err := records.DecodeSupervision(body)
	if err != nil {
		return nil, true, fmt.Errorf("%s: %w", path, err)
	}
	return &row, true, nil
}

// readLeaseFile reads the writer's route-level lease snapshot.
func readLeaseFile(path string) (*records.Lease, bool, error) {
	body, present, err := readSnapshot(path)
	if err != nil || !present {
		return nil, present, err
	}
	row, err := records.DecodeLease(body)
	if err != nil {
		return nil, true, fmt.Errorf("%s: %w", path, err)
	}
	return &row, true, nil
}

// readWorkflowFile reads the writer's canonical workflow snapshot.
func readWorkflowFile(path string) (*records.Workflow, bool, error) {
	body, present, err := readSnapshot(path)
	if err != nil || !present {
		return nil, present, err
	}
	row, err := records.DecodeWorkflow(body)
	if err != nil {
		return nil, true, fmt.Errorf("%s: %w", path, err)
	}
	return &row, true, nil
}

// readSnapshot reads a plain JSON snapshot. A missing file is a definite absence,
// not a failure; a file this reader cannot decode is a failure, because falling
// back to a legacy collection would report an older answer as the current one.
func readSnapshot(path string) ([]byte, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	body := bytes.TrimSpace(data)
	if len(body) == 0 {
		return nil, true, fmt.Errorf("%s is empty; a snapshot must carry one row", path)
	}
	return body, true, nil
}

// LocalLogNames lists the local snapshots present under the leaf's state
// directory, named for the log pane. The registry collections are listed apart;
// these are plain files, so they carry a `local/` prefix rather than an `@`.
func (l *Leaf) LocalLogNames() []string {
	stateDir, _, err := l.currentStateDir()
	if err != nil || stateDir == "" {
		return nil
	}
	var names []string
	for _, name := range []string{"liveness.json", "supervision.json"} {
		if info, err := os.Stat(filepath.Join(stateDir, name)); err == nil && !info.IsDir() {
			names = append(names, "local/"+name)
		}
	}
	return names
}

// logLocal renders one local snapshot as a log line, using the same formatter as
// the collection it replaces.
func (l *Leaf) logLocal(collection string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 1
	}
	stateDir, _, err := l.currentStateDir()
	if err != nil {
		return nil, err
	}
	if stateDir == "" {
		return nil, nil
	}
	name := strings.TrimPrefix(collection, "local/")
	var subject string
	switch name {
	case "liveness.json":
		subject = "@liveness"
	case "supervision.json":
		subject = "@supervision"
	default:
		return nil, fmt.Errorf("no local log format for %s", name)
	}
	body, present, err := readSnapshot(filepath.Join(stateDir, name))
	if err != nil || !present {
		return nil, err
	}
	entry, err := describeLogRow(subject, body)
	if err != nil {
		return nil, err
	}
	layout := logLayoutFor([]logRow{entry})
	return []string{entry.render(layout)}, nil
}
