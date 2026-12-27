// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package registry

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ayode-institute/eland/internal/view/address"
	"github.com/ayode-institute/eland/internal/view/records"
)

// storageTree builds an empty storage root and a registry root named "registry",
// which is the layout the default storage root is derived from.
func storageTree(t *testing.T) (string, string) {
	t.Helper()
	storage := t.TempDir()
	registry := filepath.Join(storage, "registry")
	if err := os.MkdirAll(filepath.Join(registry, "_live"), 0o755); err != nil {
		t.Fatal(err)
	}
	return storage, registry
}

func writePlain(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func openIssue(t *testing.T, registryRoot string, number int64) *Leaf {
	t.Helper()
	root, err := Open(registryRoot)
	if err != nil {
		t.Fatal(err)
	}
	issue, err := address.Parse("o/proj#" + strconv.FormatInt(number, 10))
	if err != nil {
		t.Fatal(err)
	}
	leaf, found, err := root.Leaf(issue)
	if err != nil || !found {
		t.Fatalf("Leaf: %v found=%v", err, found)
	}
	return leaf
}

func issueDir(storage, number string) string {
	return filepath.Join(storage, "proj", number)
}

// TestStorageRootDefaultsToTheRegistryParent pins the derivation: a registry
// root named "registry" sits inside the storage tree.
func TestStorageRootDefaultsToTheRegistryParent(t *testing.T) {
	storage, registryRoot := storageTree(t)
	root, err := Open(registryRoot)
	if err != nil {
		t.Fatal(err)
	}
	if root.StorageRoot() != storage {
		t.Fatalf("StorageRoot = %q, want %q", root.StorageRoot(), storage)
	}
}

// TestCurrentPrefersTheLocalSnapshot pins the v2 read: liveness.json beside the
// issue is the current record, and the legacy @liveness row is not consulted.
func TestCurrentPrefersTheLocalSnapshot(t *testing.T) {
	storage, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "01", "proj-00000001")
	write(t, filepath.Join(leafDir, "@liveness"),
		`{"v":1,"ts":"2026-12-08T00:00:00Z","state":"thinking","verdict":"stalled","idleMs":1200000}`)
	stateDir := filepath.Join(issueDir(storage, "1"), "state")
	writePlain(t, filepath.Join(stateDir, "liveness.json"),
		`{"v":1,"ts":"2026-12-08T00:00:05Z","state":"thinking","verdict":"working","idleMs":500}`)
	writePlain(t, filepath.Join(stateDir, "supervision.json"),
		`{"v":1,"ts":"2026-12-08T00:00:05Z","agent":"a","step":"s","instance":"i","pid":1,"alive":true}`)

	leaf := openIssue(t, registryRoot, 1)
	current, err := leaf.Current()
	if err != nil {
		t.Fatal(err)
	}
	if current.LivenessSource != SourceLocal || current.SupervisionSource != SourceLocal {
		t.Fatalf("sources = %q/%q, want local/local", current.LivenessSource, current.SupervisionSource)
	}
	if current.Liveness == nil || current.Liveness.Verdict != "working" || current.Liveness.IdleMs != 500 {
		t.Fatalf("liveness = %+v, want the local snapshot", current.Liveness)
	}
	if current.StateDir != stateDir {
		t.Fatalf("StateDir = %q, want %q", current.StateDir, stateDir)
	}
}

// TestCurrentReadsTheWriterLeaseSnapshot pins the reader half of the lease
// contract: state/lease.json is a local snapshot beside liveness and
// supervision, and its absence is not "no lease held".
func TestCurrentReadsTheWriterLeaseSnapshot(t *testing.T) {
	storage, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "01", "proj-00000001")
	stateDir := filepath.Join(issueDir(storage, "1"), "state")
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-18T05:00:00Z","kind":"ready","issue":"o/proj#1"}`)
	writePlain(t, filepath.Join(stateDir, "lease.json"),
		`{"v":1,"ts":"2026-12-18T05:22:52Z","issue":"o/proj#1","run":"r","state":"lease-pending",`+
			`"pending":{"keys":["build:global"],"attempt":2,"blockers":[{"resource":"build:global","leaseId":"lse_2","producer":"hartebeest","expiresAt":"2026-12-18T05:52:52Z"}]}}`)

	leaf := openIssue(t, registryRoot, 1)
	current, err := leaf.Current()
	if err != nil {
		t.Fatal(err)
	}
	if current.Lease == nil || current.Lease.State != records.LeasePending {
		t.Fatalf("lease = %+v", current.Lease)
	}
	if current.Lease.Pending == nil || len(current.Lease.Pending.Blockers) != 1 {
		t.Fatalf("pending = %+v", current.Lease.Pending)
	}

	// Removing the snapshot makes it absent, not a zero.
	if err := os.Remove(filepath.Join(stateDir, "lease.json")); err != nil {
		t.Fatal(err)
	}
	missing, err := leaf.Current()
	if err != nil {
		t.Fatal(err)
	}
	if missing.Lease != nil {
		t.Fatalf("lease = %+v, want absent when the writer recorded nothing", missing.Lease)
	}

	// A snapshot that exists but cannot be read is a refused lease, not a failed
	// leaf: its liveness record still stands.
	writePlain(t, filepath.Join(stateDir, "lease.json"), `{"v":1,"state":"paused"}`)
	refused, err := leaf.Current()
	if err != nil {
		t.Fatalf("an unreadable lease must not fail the leaf: %v", err)
	}
	if refused.Lease != nil {
		t.Fatalf("lease = %+v, want no decoded row", refused.Lease)
	}
	if !strings.Contains(refused.LeaseError, "not recognized") {
		t.Fatalf("LeaseError = %q, want the refused state", refused.LeaseError)
	}
}

// TestCurrentFallsBackToLegacyWhenTheLocalFileIsAbsent pins the migration case:
// one half local and one half legacy is read as the union, never as a death.
func TestCurrentFallsBackToLegacyWhenTheLocalFileIsAbsent(t *testing.T) {
	_, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "02", "proj-00000002")
	write(t, filepath.Join(leafDir, "@liveness"),
		`{"v":1,"ts":"2026-12-08T00:00:00Z","state":"thinking","verdict":"working","idleMs":10}`)
	write(t, filepath.Join(leafDir, "@supervision"),
		`{"v":1,"ts":"2026-12-08T00:00:00Z","agent":"a","step":"s","instance":"i","pid":1,"alive":true}`)

	leaf := openIssue(t, registryRoot, 2)
	current, err := leaf.Current()
	if err != nil {
		t.Fatal(err)
	}
	if current.LivenessSource != SourceLegacy || current.SupervisionSource != SourceLegacy {
		t.Fatalf("sources = %q/%q, want legacy/legacy", current.LivenessSource, current.SupervisionSource)
	}
	if current.Liveness == nil || current.Supervision == nil {
		t.Fatalf("current = %+v, want both legacy rows", current)
	}
}

// TestCurrentUsesStorageReferencesFirst pins the precedence the contract names:
// the paths the writer recorded win over any derivation from the root.
func TestCurrentUsesStorageReferencesFirst(t *testing.T) {
	storage, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "03", "proj-00000003")
	referenceDir := filepath.Join(t.TempDir(), "elsewhere", "state")
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T00:00:00Z","kind":"ready","issue":"o/proj#3",`+
			`"storage":{"root":"/elsewhere","issueDir":"/elsewhere/proj/3","stateDir":"`+referenceDir+`"}}`)
	writePlain(t, filepath.Join(referenceDir, "liveness.json"),
		`{"v":1,"ts":"2026-12-08T00:00:05Z","state":"idle","verdict":"dead","idleMs":1}`)
	// A snapshot at the derived path must not be read when a reference named
	// another directory.
	writePlain(t, filepath.Join(issueDir(storage, "3"), "state", "liveness.json"),
		`{"v":1,"ts":"2026-12-08T00:00:05Z","state":"idle","verdict":"stalled","idleMs":2}`)

	leaf := openIssue(t, registryRoot, 3)
	current, err := leaf.Current()
	if err != nil {
		t.Fatal(err)
	}
	if current.StateDir != referenceDir {
		t.Fatalf("StateDir = %q, want the referenced %q", current.StateDir, referenceDir)
	}
	if current.Liveness == nil || current.Liveness.Verdict != records.VerdictDead {
		t.Fatalf("liveness = %+v, want the referenced snapshot", current.Liveness)
	}
}

// TestStorageRefsSearchesBehindAStopRow pins the read that makes a finished
// leaf's paths recoverable: the newest row is the stop row, which carries no
// storage, so the ready rows behind it are searched.
func TestStorageRefsSearchesBehindAStopRow(t *testing.T) {
	_, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "04", "proj-00000004")
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T00:00:00Z","kind":"ready","issue":"o/proj#4",`+
			`"storage":{"root":"/eland","issueDir":"/eland/proj/4","stateDir":"/eland/proj/4/state"}}`+"\n"+
			`{"v":1,"ts":"2026-12-08T00:10:00Z","kind":"stop","reason":"shutdown"}`)

	leaf := openIssue(t, registryRoot, 4)
	storage, err := leaf.StorageRefs()
	if err != nil {
		t.Fatal(err)
	}
	if storage == nil || storage.StateDir != "/eland/proj/4/state" {
		t.Fatalf("StorageRefs = %+v, want the ready row's references", storage)
	}
}

// TestLocalLogNamesListsOnlyPresentSnapshots pins the log strip's local entries.
func TestLocalLogNamesListsOnlyPresentSnapshots(t *testing.T) {
	storage, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "05", "proj-00000005")
	if err := os.MkdirAll(leafDir, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T00:00:00Z","kind":"ready","issue":"o/proj#5"}`)
	leaf := openIssue(t, registryRoot, 5)
	if names := leaf.LocalLogNames(); len(names) != 0 {
		t.Fatalf("LocalLogNames = %v, want none before a snapshot is written", names)
	}
	stateDir := filepath.Join(issueDir(storage, "5"), "state")
	writePlain(t, filepath.Join(stateDir, "liveness.json"),
		`{"v":1,"ts":"2026-12-08T00:00:05Z","state":"thinking","verdict":"working","idleMs":500,"progressSeq":9}`)
	names := leaf.LocalLogNames()
	if len(names) != 1 || names[0] != "local/liveness.json" {
		t.Fatalf("LocalLogNames = %v", names)
	}
	lines, err := leaf.Log("local/liveness.json", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "liveness thinking verdict=working idleMs=500 progress=9") {
		t.Fatalf("local log = %v", lines)
	}
}

// TestADanglingLocalStateFileIsAnError pins that a present but unreadable
// snapshot is reported, never silently replaced by an older legacy row.
func TestADanglingLocalStateFileIsAnError(t *testing.T) {
	storage, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "06", "proj-00000006")
	write(t, filepath.Join(leafDir, "@liveness"),
		`{"v":1,"ts":"2026-12-08T00:00:00Z","state":"thinking","verdict":"working","idleMs":10}`)
	writePlain(t, filepath.Join(issueDir(storage, "6"), "state", "liveness.json"), `{not json`)

	leaf := openIssue(t, registryRoot, 6)
	if _, err := leaf.Current(); err == nil {
		t.Fatal("an unreadable local snapshot must be reported, not skipped")
	}
}

// The archivist's report is per history instance, not a strip-wide local log:
// it is no longer listed beside the leaf's snapshots.
func TestArchivistReportIsNotALocalStripLog(t *testing.T) {
	storage, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "07", "proj-00000007")
	if err := os.MkdirAll(leafDir, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-08T00:00:00Z","kind":"ready","issue":"o/proj#7"}`)
	leaf := openIssue(t, registryRoot, 7)
	stateDir := filepath.Join(issueDir(storage, "7"), "state")
	writePlain(t, filepath.Join(stateDir, "archivist.md"),
		"===== 2026-12-08T20:34:27Z route=run-1 step=abandoned-1 sha256=abc =====\n"+
			"# Archive record: issue #4117\n"+
			"F2 remains blocked on operator/delivery substrate.")
	for _, name := range leaf.LocalLogNames() {
		if name == "local/archivist.md" {
			t.Fatalf("LocalLogNames = %v, the archive must not be a strip entry", leaf.LocalLogNames())
		}
	}
}

// Removing a succeeded entry unlinks exactly that index entry. The leaf and the
// other indexes stay in place: acknowledging a completion is not deleting work.
func TestRemoveSucceededUnlinksOnlyTheIndexEntry(t *testing.T) {
	_, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "01", "proj-00000001")
	if err := os.MkdirAll(leafDir, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(leafDir, "@state"),
		`{"v":1,"seq":1,"ts":"2026-12-08T00:00:00Z","issue":"o/proj#1","run":"r","host":"h","step":"delivered","agent":"router","instance":"i","from":"implemented","to":"delivered","outcome":"completed","terminal":true}`)
	if err := os.MkdirAll(filepath.Join(registryRoot, "_live"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(registryRoot, "_succeeded"), 0o755); err != nil {
		t.Fatal(err)
	}
	livePath := filepath.Join(registryRoot, "_live", "proj-00000001")
	succeededPath := filepath.Join(registryRoot, "_succeeded", "proj-00000001")
	if err := os.Symlink("../proj/00/00/00/01/proj-00000001", livePath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../proj/00/00/00/01/proj-00000001", succeededPath); err != nil {
		t.Fatal(err)
	}

	root, err := Open(registryRoot)
	if err != nil {
		t.Fatal(err)
	}
	if err := root.RemoveSucceeded("proj-00000001"); err != nil {
		t.Fatalf("RemoveSucceeded: %v", err)
	}
	if _, err := os.Lstat(succeededPath); !os.IsNotExist(err) {
		t.Fatalf("the succeeded link survived: %v", err)
	}
	if _, err := os.Stat(leafDir); err != nil {
		t.Fatalf("the leaf was removed: %v", err)
	}
	if _, err := os.Lstat(livePath); err != nil {
		t.Fatalf("the live link was removed: %v", err)
	}
}

// Removing a closed entry unlinks exactly the _closed index link. The leaf and
// other indexes stay in place.
func TestRemoveClosedUnlinksOnlyTheIndexEntry(t *testing.T) {
	_, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "01", "proj-00000001")
	if err := os.MkdirAll(leafDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(registryRoot, "_live"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(registryRoot, "_closed"), 0o755); err != nil {
		t.Fatal(err)
	}
	livePath := filepath.Join(registryRoot, "_live", "proj-00000001")
	closedPath := filepath.Join(registryRoot, "_closed", "proj-00000001")
	if err := os.Symlink("../proj/00/00/00/01/proj-00000001", livePath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../proj/00/00/00/01/proj-00000001", closedPath); err != nil {
		t.Fatal(err)
	}

	root, err := Open(registryRoot)
	if err != nil {
		t.Fatal(err)
	}
	if err := root.RemoveClosed("proj-00000001"); err != nil {
		t.Fatalf("RemoveClosed: %v", err)
	}
	if _, err := os.Lstat(closedPath); !os.IsNotExist(err) {
		t.Fatalf("the closed link survived: %v", err)
	}
	if _, err := os.Stat(leafDir); err != nil {
		t.Fatalf("the leaf was removed: %v", err)
	}
	if _, err := os.Lstat(livePath); err != nil {
		t.Fatalf("the live link was removed: %v", err)
	}
}

// A key is a link name, not a path. A traversal attempt is refused and changes
// nothing; a non-symlink in the index is refused rather than deleted.
func TestRemoveSucceededRefusesAPathAndANonLink(t *testing.T) {
	_, registryRoot := storageTree(t)
	if err := os.MkdirAll(filepath.Join(registryRoot, "_succeeded"), 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := Open(registryRoot)
	if err != nil {
		t.Fatal(err)
	}
	if err := root.RemoveSucceeded("../proj/00/00/00/01/proj-00000001"); err == nil {
		t.Fatal("a path traversal was accepted")
	}
	file := filepath.Join(registryRoot, "_succeeded", "plain")
	if err := os.WriteFile(file, []byte("not a link\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := root.RemoveSucceeded("plain"); err == nil {
		t.Fatal("a regular file was removed")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("the regular file was altered: %v", err)
	}
}

// The pending-launch collection is an append-only log: the newest row for a
// ticket is its state, and the result is ordered by ticket.
func TestPendingLeasesTakesTheNewestRowPerTicket(t *testing.T) {
	_, registryRoot := storageTree(t)
	index := filepath.Join(registryRoot, "_index", "@pendingLeases")
	if err := os.MkdirAll(filepath.Dir(index), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"version":2,"ticket":2,"issue":"o/p#2","status":"queued","requiredResources":["build:global"],"action":"enqueue"}` + "\n" +
		`{"version":2,"ticket":1,"issue":"o/p#1","status":"queued","requiredResources":["build:global"],"action":"enqueue"}` + "\n" +
		`{"version":2,"ticket":1,"issue":"o/p#1","status":"suspended","state":"pull-request","stateKind":"work","suspension":{"reason":"lease","since":"2026-12-18T18:00:00Z","lease":{"pending":["build:global"]}},"requiredResources":["build:global"],"blockers":["build:global"],"action":"lease-pending"}` + "\n" +
		`{"_metadata":{"fileVersion":"` + zeros() + `"}}` + "\n"
	if err := os.WriteFile(index, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := Open(registryRoot)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := root.PendingLeases()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Ticket != 1 || rows[1].Ticket != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[0].Status != records.StatusSuspended || rows[0].Suspension == nil ||
		rows[0].Suspension.Lease == nil || len(rows[0].Blockers) != 1 {
		t.Fatalf("ticket 1 = %+v, want the newest row", rows[0])
	}
}

// The canonical workflow snapshot is read beside liveness and supervision, and
// an unreadable one is reported without changing the liveness verdict.
func TestCurrentReadsWorkflowSnapshot(t *testing.T) {
	_, registryRoot := storageTree(t)
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "27", "proj-00000027")
	stateDir := t.TempDir()
	write(t, filepath.Join(leafDir, "@session"),
		`{"v":1,"ts":"2026-12-18T20:00:00Z","kind":"ready","issue":"o/proj#27",`+
			`"storage":{"root":"/elsewhere","issueDir":"/elsewhere/proj/27","stateDir":"`+stateDir+`"}}`)
	writePlain(t, filepath.Join(stateDir, "liveness.json"),
		`{"v":1,"ts":"2026-12-18T20:00:05Z","state":"thinking","verdict":"working","idleMs":10}`)
	writePlain(t, filepath.Join(stateDir, "workflow.json"),
		`{"v":2,"ts":"2026-12-18T20:00:05Z","run":"r","state":"pull-request","stateKind":"work","status":"suspended","suspension":{"reason":"lease","since":"2026-12-18T20:00:00Z","lease":{"pending":["build:global"],"heldBy":"hartebeest:#9","expiresAt":"2026-12-18T20:45:00Z","retryCount":2}}}`)
	leaf := openIssue(t, registryRoot, 27)
	current, err := leaf.Current()
	if err != nil {
		t.Fatal(err)
	}
	if current.Workflow == nil || current.Workflow.Status != records.StatusSuspended ||
		current.Workflow.Suspension == nil || current.Workflow.Suspension.Lease == nil ||
		len(current.Workflow.Suspension.Lease.Pending) != 1 ||
		current.Workflow.Suspension.Lease.RetryCount != 2 {
		t.Fatalf("workflow = %+v", current.Workflow)
	}
	if current.Liveness == nil || current.Liveness.Verdict != records.VerdictWorking {
		t.Fatalf("liveness = %+v, want the separate working verdict", current.Liveness)
	}

	writePlain(t, filepath.Join(stateDir, "workflow.json"), `{"v":1,"state":"gate-failed"}`)
	current, err = leaf.Current()
	if err != nil {
		t.Fatal(err)
	}
	if current.Workflow != nil || current.WorkflowError == "" {
		t.Fatalf("workflow = %+v error=%q, want a refused snapshot", current.Workflow, current.WorkflowError)
	}
}
