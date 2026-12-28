// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package registry

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ayode-institute/eland/internal/view/address"
)

func TestRootIsARequiredLaunchParameter(t *testing.T) {
	if _, err := Open(""); !errors.Is(err, ErrRoot) {
		t.Fatalf("Open(\"\") error = %v, want ErrRoot", err)
	}
	if _, err := Open("relative/path"); !errors.Is(err, ErrRoot) {
		t.Fatalf("Open(relative) error = %v, want ErrRoot (a relative root diverges silently)", err)
	}
	if _, err := Open(filepath.Join(t.TempDir(), "absent")); !errors.Is(err, ErrRoot) {
		t.Fatalf("Open(absent) error = %v, want ErrRoot", err)
	}
}

// TestRefusesARunDirectoryAsLegacy pins the case the name is for: the root the
// caller named IS a retired publication tree, so it is refused as one.
func TestRefusesARunDirectoryAsLegacy(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "registry-v2", "s00000000000000000001"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(root); !errors.Is(err, ErrLegacy) {
		t.Fatalf("Open(run dir) error = %v, want ErrLegacy", err)
	}
}

// TestRunTreesBesideALeafAreAccepted pins the false refusal the launcher's mount
// produced: one tree holds the retired run trees AND the issue leaves, and
// refusing it refuses the only root the fleet has.
func TestRunTreesBesideALeafAreAccepted(t *testing.T) {
	root := t.TempDir()
	retired := filepath.Join(root, "a-host", "20261207", "090608s227672Z-2638625-agent", "registry-v2", "s00000000000000000001")
	if err := os.MkdirAll(retired, 0o755); err != nil {
		t.Fatal(err)
	}
	leaf := filepath.Join(root, "proj", "00", "00", "00", "01", "proj-00000001")
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(leaf, "@liveness"), `{"v":1,"ts":"2026-12-07T00:00:00Z","verdict":"working"}`)

	if _, err := Open(root); err != nil {
		t.Fatalf("a root holding run trees beside an issue leaf must be accepted: %v", err)
	}
}

// TestNestedRunTreeAloneIsNotARegistry pins the accurate diagnosis: a mount that
// holds only run trees is not a registry, and saying so is not the same as
// calling the mount a retired publication tree.
func TestNestedRunTreeAloneIsNotARegistry(t *testing.T) {
	root := t.TempDir()
	retired := filepath.Join(root, "a-host", "20261207", "090608s227672Z-2638625-agent", "registry-v2", "s00000000000000000001")
	if err := os.MkdirAll(retired, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Open(root)
	if !errors.Is(err, ErrRoot) {
		t.Fatalf("Open(mount) error = %v, want ErrRoot", err)
	}
	if errors.Is(err, ErrLegacy) {
		t.Fatal("a mount holding run trees is not itself a retired publication tree")
	}
	if !strings.Contains(err.Error(), "retired publication tree") {
		t.Fatalf("the diagnosis must name what it found: %v", err)
	}
}

func TestRefusesANonRegistry(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "some", "tree"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(root); !errors.Is(err, ErrRoot) {
		t.Fatalf("Open(non-registry) error = %v, want ErrRoot", err)
	}
}

func TestAcceptsARegistryRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "_live"), 0o755); err != nil {
		t.Fatal(err)
	}
	opened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if opened.Path() != root {
		t.Fatalf("Path() = %q, want %q", opened.Path(), root)
	}
}

func TestLeafFollowsOnePointer(t *testing.T) {
	root := t.TempDir()
	umbrella := filepath.Join(root, "proj", "00", "00", "00", "07", "proj-00000007")
	covered := filepath.Join(root, "proj", "00", "00", "00", "01", "proj-00000001")
	for _, dir := range []string{umbrella, covered} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(umbrella, "@liveness"), `{"v":1,"verdict":"working"}`)
	write(t, filepath.Join(covered, "@pointer"), `{"v":1,"issue":"o/p#1","umbrella":"o/p#7","leaf":"proj/00/00/00/07/proj-00000007"}`)

	if err := os.MkdirAll(filepath.Join(root, "_live"), 0o755); err != nil {
		t.Fatal(err)
	}
	opened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	issue, err := address.Parse("o/proj#1")
	if err != nil {
		t.Fatal(err)
	}
	leaf, found, err := opened.Leaf(issue)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("expected the pointer to resolve")
	}
	if leaf.Rel != "proj/00/00/00/07/proj-00000007" {
		t.Fatalf("leaf = %q", leaf.Rel)
	}
	if leaf.Via == nil || leaf.Via.Umbrella != "o/p#7" {
		t.Fatalf("the pointer that redirected the lookup must be reported: %+v", leaf.Via)
	}
}

func TestPointerChainIsADefect(t *testing.T) {
	root := t.TempDir()
	head := filepath.Join(root, "proj", "00", "00", "00", "09", "proj-00000009")
	mid := filepath.Join(root, "proj", "00", "00", "00", "10", "proj-00000010")
	for _, dir := range []string{head, mid} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(head, "@pointer"), `{"v":1,"leaf":"proj/00/00/00/10/proj-00000010"}`)
	write(t, filepath.Join(mid, "@pointer"), `{"v":1,"leaf":"proj/00/00/00/11/proj-00000011"}`)

	if err := os.MkdirAll(filepath.Join(root, "_live"), 0o755); err != nil {
		t.Fatal(err)
	}
	opened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	issue, err := address.Parse("o/proj#9")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := opened.Leaf(issue); !errors.Is(err, ErrPointerChain) {
		t.Fatalf("error = %v, want ErrPointerChain (one hop only)", err)
	}
}

func TestReferenceEscapeIsRefused(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "_live"), 0o755); err != nil {
		t.Fatal(err)
	}
	opened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"../outside", "/absolute/path", "..", "a/../../b"} {
		if _, err := opened.resolve(ref); !errors.Is(err, ErrEscape) {
			t.Errorf("resolve(%q) error = %v, want ErrEscape", ref, err)
		}
	}
}

func TestDanglingLiveLinkIsReportedNotOmitted(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "_live"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../proj/00/00/00/99/proj-00000099", filepath.Join(root, "_live", "proj-00000099")); err != nil {
		t.Fatal(err)
	}
	opened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	links, err := opened.LiveLinks()
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 {
		t.Fatalf("got %d links, want 1", len(links))
	}
	if links[0].Err == nil {
		t.Fatal("a dangling link must carry its reason")
	}
	if links[0].Target != "../proj/00/00/00/99/proj-00000099" {
		t.Fatalf("target = %q, want the relative target as stored", links[0].Target)
	}
}

// The closed index is optional: a root that has never closed a route has no
// directory, while a closed leaf is a link like any other.
func TestClosedLinksReadsTheOptionalIndex(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "_live"), 0o755); err != nil {
		t.Fatal(err)
	}
	opened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	links, err := opened.ClosedLinks()
	if err != nil || len(links) != 0 {
		t.Fatalf("a root with no closed route = %v, %v; want no entries", links, err)
	}
	leaf := filepath.Join(root, "proj", "00", "00", "00", "01", "proj-00000001")
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "_closed"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../proj/00/00/00/01/proj-00000001", filepath.Join(root, "_closed", "proj-00000001")); err != nil {
		t.Fatal(err)
	}
	links, err = opened.ClosedLinks()
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0].Key != "proj-00000001" || links[0].Leaf == nil || links[0].Err != nil {
		t.Fatalf("closed links = %+v", links)
	}
}

func write(t *testing.T, path, line string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := line + "\n" + `{"_metadata":{"fileVersion":"` + zeros() + `"}}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func zeros() string {
	const hex = "0000000000000000000000000000000000000000000000000000000000000000"
	return hex
}

// TestLastProviderFinishUsesSelectors pins that a mounted collection is scanned
// from the end rather than read whole. The whole file here is unreadable, so a
// reader that fell back to it would fail: finding the finish row proves the
// selector path was taken.
func TestLastProviderFinishUsesSelectors(t *testing.T) {
	leaf := &Leaf{Path: t.TempDir(), Rel: "proj/00/00/00/01/proj-00000001"}
	// The whole-file read would refuse this: no metadata trailer.
	if err := os.WriteFile(filepath.Join(leaf.Path, "@provider"), []byte("{\"v\":1}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(leaf.Path, "@provider._count"), "3")
	write(t, filepath.Join(leaf.Path, "@provider[2]"),
		`{"v":1,"kind":"finish","reqId":"gen","chars":{"reasoning":0,"content":0,"toolArgs":0},"terminal":{"kind":"stop","source":"upstream"}}`)

	finish, err := leaf.LastProviderFinish()
	if err != nil {
		t.Fatalf("LastProviderFinish: %v", err)
	}
	if finish == nil {
		t.Fatal("expected the finish row from the selector scan")
	}
	if finish.ReqID != "gen" {
		t.Fatalf("reqId = %q", finish.ReqID)
	}
}

// TestLastProviderFinishBudgetIsBounded pins that the scan stops at its budget
// and falls back, rather than walking an unbounded log.
func TestLastProviderFinishBudgetIsBounded(t *testing.T) {
	leaf := &Leaf{Path: t.TempDir(), Rel: "proj/00/00/00/01/proj-00000001"}
	write(t, filepath.Join(leaf.Path, "@provider._count"), "1000")
	// Only a far-past row exists; the budget cannot reach it, and the whole file
	// is unreadable, so the reader reports that rather than inventing an answer.
	if err := os.WriteFile(filepath.Join(leaf.Path, "@provider"), []byte("not json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := leaf.LastProviderFinish(); err == nil {
		t.Fatal("an out-of-budget scan must fall back to the whole file, and report why it could not read it")
	}
}

// TestLastProviderFinishIsCachedUntilTheCountChanges pins the cache: the walk runs
// once per record count, and a changed count forces a fresh answer.
func TestLastProviderFinishIsCachedUntilTheCountChanges(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "_live"), 0o755); err != nil {
		t.Fatal(err)
	}
	leafDir := filepath.Join(root, "proj", "00", "00", "00", "01", "proj-00000001")
	if err := os.MkdirAll(leafDir, 0o755); err != nil {
		t.Fatal(err)
	}
	finish := func(reqID string) string {
		return `{"v":1,"kind":"finish","reqId":"` + reqID + `",` +
			`"chars":{"reasoning":0,"content":0,"toolArgs":0},` +
			`"terminal":{"kind":"stop","source":"upstream"}}`
	}
	write(t, filepath.Join(leafDir, "@provider._count"), "3")
	write(t, filepath.Join(leafDir, "@provider[2]"), finish("first"))

	opened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	issue, err := address.Parse("o/proj#1")
	if err != nil {
		t.Fatal(err)
	}
	leaf, found, err := opened.Leaf(issue)
	if err != nil || !found {
		t.Fatalf("Leaf: %v found=%v", err, found)
	}

	got, err := leaf.LastProviderFinish()
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.ReqID != "first" {
		t.Fatalf("first read = %+v", got)
	}

	// Rewrite the row in place, leaving the count alone: the cached answer stands,
	// which is what proves the row was not read again.
	write(t, filepath.Join(leafDir, "@provider[2]"), finish("rewritten"))
	again, err := leaf.LastProviderFinish()
	if err != nil {
		t.Fatal(err)
	}
	if again == nil || again.ReqID != "first" {
		t.Fatalf("a cache hit must not re-read the collection: got %+v", again)
	}

	// An append moves the count, and the next read answers from the new row.
	write(t, filepath.Join(leafDir, "@provider._count"), "4")
	write(t, filepath.Join(leafDir, "@provider[3]"), finish("second"))
	fresh, err := leaf.LastProviderFinish()
	if err != nil {
		t.Fatal(err)
	}
	if fresh == nil || fresh.ReqID != "second" {
		t.Fatalf("a changed count must invalidate the cache: got %+v", fresh)
	}
}

// TestReadySessionWalksBackToTheNewestStorageRow pins the reference a reader
// follows to a run directory: the newest row with a storage block, not the last
// row, which may be a stop or an intervention that carries no paths.
func TestReadySessionWalksBackToTheNewestStorageRow(t *testing.T) {
	dir := t.TempDir()
	leaf := &Leaf{Path: dir, Rel: "proj/00/00/00/01/proj-00000001"}
	body := strings.Join([]string{
		`{"v":1,"ts":"2026-12-08T00:00:01Z","kind":"ready","instance":"old","agent":"a","step":"s","storage":{"runDir":"/run/old"}}`,
		`{"v":1,"ts":"2026-12-08T00:00:02Z","kind":"ready","instance":"new","agent":"a","step":"s","storage":{"runDir":"/run/new","logDir":"/run/new"}}`,
		`{"v":1,"ts":"2026-12-08T00:00:03Z","kind":"stop","instance":"new","reason":"shutdown"}`,
		`{"_metadata":{"fileVersion":"` + zeros() + `"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "@session"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	session, err := leaf.ReadySession()
	if err != nil {
		t.Fatal(err)
	}
	if session == nil || session.Instance != "new" || session.Storage == nil || session.Storage.RunDir != "/run/new" {
		t.Fatalf("ReadySession = %+v", session)
	}
}

// TestLogReadsOneChosenCollection pins the log reader: the collection is named by
// the caller, ordered oldest first, bounded, and empty when the collection has no
// rows.
func TestLogReadsOneChosenCollection(t *testing.T) {
	dir := t.TempDir()
	leaf := &Leaf{Path: dir, Rel: "proj/00/00/00/01/proj-00000001"}
	write(t, filepath.Join(dir, "@session"),
		`{"v":1,"ts":"2026-12-08T00:00:01Z","kind":"ready","instance":"inst-1","agent":"a","step":"s"}`)
	write(t, filepath.Join(dir, "@liveness"),
		`{"v":1,"ts":"2026-12-08T00:00:02Z","state":"thinking","verdict":"working","idleMs":10,"progressSeq":7}`)
	write(t, filepath.Join(dir, "@supervision"),
		`{"v":1,"ts":"2026-12-08T00:00:03Z","alive":true,"pid":1,"rssBytes":311328768,"cpuTicks":39104}`)
	write(t, filepath.Join(dir, "@summary"),
		`{"v":1,"ts":"2026-12-08T00:00:04Z","turns":2,"modelCalls":5,"tokens":"[REDACTED:ce9be983]"}`)
	write(t, filepath.Join(dir, "@interventions"),
		`{"v":1,"ts":"2026-12-08T00:00:05Z","action":"start-failed","source":"mcp","outcome":"failed","reason":"exited before readiness\nowned"}`)
	write(t, filepath.Join(dir, "@pointer"),
		`{"v":1,"issue":"proj#1","umbrella":"proj#7","leaf":"proj/00/00/00/07/proj-00000007"}`)
	write(t, filepath.Join(dir, "@state"),
		`{"v":1,"ts":"2026-12-08T00:00:06Z","issue":"proj#1","run":"r","host":"h","step":"s",`+
			`"agent":"a","instance":"i","seq":7,"from":"feature-reviewed","to":"fixing",`+
			`"outcome":"completed","decision":"request_changes","reason":"feature-review.verdict=request_changes","terminal":false}`)

	sessions, err := leaf.Log("@session", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || !strings.Contains(sessions[0], "session ready") {
		t.Fatalf("session log = %v", sessions)
	}

	liveness, err := leaf.Log("@liveness", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(liveness) != 1 || !strings.Contains(liveness[0], "liveness") {
		t.Fatalf("liveness log = %v", liveness)
	}

	// The process sample states CPU as time, not as the tick count the row
	// carries: a tick is a clock unit the reader would have to know to use it.
	supervision, err := leaf.Log("@supervision", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(supervision) != 1 || !strings.Contains(supervision[0], "cpu=391.040s") {
		t.Fatalf("supervision log = %v", supervision)
	}
	// Memory is stated in the unit the details pane uses, not in the raw byte
	// count the row carries.
	if !strings.Contains(supervision[0], "rss=296.9MiB") || strings.Contains(supervision[0], "311328768B") {
		t.Fatalf("supervision log = %v, want rss in MiB", supervision)
	}

	// A member the store withheld does not make the row unreadable: the summary is
	// still shown, without inventing the counts it cannot see.
	summary, err := leaf.Log("@summary", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(summary) != 1 || strings.Contains(summary[0], "unreadable") {
		t.Fatalf("summary log = %v, want the row read despite a redacted member", summary)
	}

	// The supervisor's intervention rows carry an action where the contract's
	// rows carry a kind; the log states whichever the row has, on one line.
	interventions, err := leaf.Log("@interventions", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(interventions) != 1 || !strings.Contains(interventions[0], "intervention start-failed mcp failed") {
		t.Fatalf("interventions log = %v", interventions)
	}
	if !strings.Contains(interventions[0], "reason=exited before readiness owned") {
		t.Fatalf("interventions log = %v, want the reason on one line", interventions)
	}

	// A pointer is an address, written once and carrying no timestamp.
	pointer, err := leaf.Log("@pointer", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pointer) != 1 || !strings.Contains(pointer[0], "pointer umbrella=proj#7 leaf=proj/00/00/00/07/proj-00000007") {
		t.Fatalf("pointer log = %v", pointer)
	}

	// A route transition states the move, not the liveness vocabulary: from → to,
	// with the sequence and the decision the visit produced.
	state, err := leaf.Log("@state", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(state) != 1 || !strings.Contains(state[0], "state feature-reviewed→fixing completed run=r seq=7") {
		t.Fatalf("state log = %v", state)
	}
	if !strings.Contains(state[0], "decision=request_changes") {
		t.Fatalf("state log = %v, want the decision", state)
	}

	// A collection the leaf does not have is an empty log, not an error.
	missing, err := leaf.Log("@missing", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 0 {
		t.Fatalf("missing collection = %v", missing)
	}
}

// TestLogKeepsTheNewestRows pins the bound.
func TestLogKeepsTheNewestRows(t *testing.T) {
	dir := t.TempDir()
	leaf := &Leaf{Path: dir, Rel: "proj/00/00/00/01/proj-00000001"}
	path := filepath.Join(dir, "@liveness")
	rows := []string{
		`{"v":1,"ts":"2026-12-08T00:00:01Z","state":"thinking","verdict":"working","idleMs":1,"progressSeq":1}`,
		`{"v":1,"ts":"2026-12-08T00:00:02Z","state":"thinking","verdict":"working","idleMs":2,"progressSeq":2}`,
		`{"v":1,"ts":"2026-12-08T00:00:03Z","state":"thinking","verdict":"working","idleMs":3,"progressSeq":3}`,
	}
	body := strings.Join(rows, "\n") + "\n"
	sum := sha256.Sum256([]byte(body))
	trailer := `{"_metadata":{"fileVersion":"` + hex.EncodeToString(sum[:]) + `"}}` + "\n"
	if err := os.WriteFile(path, []byte(body+trailer), 0o644); err != nil {
		t.Fatal(err)
	}

	lines, err := leaf.Log("@liveness", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 || !strings.Contains(lines[1], "progress=3") {
		t.Fatalf("bounded log = %v, want the two newest in order", lines)
	}
}

// TestLogAlignsKeysAndValues pins the column layout: a name begins at the same
// column on every row of a shape, and its value ends at the same column, so a run
// of samples reads down a column rather than across ragged lines.
func TestLogAlignsKeysAndValues(t *testing.T) {
	dir := t.TempDir()
	leaf := &Leaf{Path: dir, Rel: "proj/00/00/00/01/proj-00000001"}
	write(t, filepath.Join(dir, "@liveness"),
		`{"v":1,"ts":"2026-12-08T00:00:01Z","state":"thinking","verdict":"working","idleMs":83,"progressSeq":286}`+"\n"+
			`{"v":1,"ts":"2026-12-08T00:00:02Z","state":"thinking","verdict":"working","idleMs":1790,"progressSeq":9}`)

	lines, err := leaf.Log("@liveness", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 {
		t.Fatalf("lines = %v", lines)
	}
	t.Logf("%q\n%q", lines[0], lines[1])

	for _, key := range []string{"verdict=", "idleMs=", "progress="} {
		first, second := strings.Index(lines[0], key), strings.Index(lines[1], key)
		if first != second {
			t.Fatalf("%s starts at %d and %d, want one column", key, first, second)
		}
	}
	// 1790 sets the column; 83 is right-aligned inside it.
	if !strings.Contains(lines[0], "idleMs=  83") {
		t.Fatalf("line = %q, want the short value right-aligned", lines[0])
	}
	if !strings.Contains(lines[1], "idleMs=1790") {
		t.Fatalf("line = %q", lines[1])
	}
}

// Attempt rows carry whole RFC3339 timestamps longer than ordinary count fields;
// those columns must still line up, so every later key starts at the same cell
// on every row even when timestamps differ in fractional digits.
func TestAttemptLogAlignsTimestampColumns(t *testing.T) {
	dir := t.TempDir()
	leaf := &Leaf{Path: dir, Rel: "proj/00/00/00/01/proj-00000001"}
	write(t, filepath.Join(dir, "@attempts"),
		`{"version":2,"issue":"o/p#1","ticket":552,"kind":"route","status":"running","state":"plan-reviewing","stateKind":"work","requestedAt":"2026-12-26T16:30:52.44815685Z","ts":"2026-12-26T16:43:12.532955599Z"}`+"\n"+
			`{"version":2,"issue":"o/p#1","ticket":550,"kind":"author","status":"queued","requestedAt":"2026-12-26T16:25:10.248738668Z","ts":"2026-12-26T16:25:10.267155882Z"}`)

	lines, err := leaf.Log("@attempts", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 {
		t.Fatalf("lines = %v", lines)
	}
	for _, key := range []string{"ticket=", "requested=", "updated="} {
		first, second := strings.Index(lines[0], key), strings.Index(lines[1], key)
		if first < 0 || second < 0 || first != second {
			t.Fatalf("%s starts at %d and %d:\n%s\n%s", key, first, second, lines[0], lines[1])
		}
	}
	// Timestamp values start immediately after their key on every row, even when
	// fractional seconds have fewer digits; no leading padding is inserted.
	for _, key := range []string{"requested=", "updated="} {
		var starts []int
		for _, line := range lines {
			at := strings.Index(line, key)
			if at < 0 {
				t.Fatalf("%q missing from %q", key, line)
			}
			start := at + len(key)
			if start >= len(line) || line[start] < '0' || line[start] > '9' {
				t.Fatalf("%s value does not start immediately after key in %q", key, line)
			}
			starts = append(starts, start)
		}
		if starts[0] != starts[1] {
			t.Fatalf("%s value starts differ: %v\n%s\n%s", key, starts, lines[0], lines[1])
		}
	}
	for _, line := range lines {
		for _, field := range []string{"requested", "updated"} {
			key := field + "="
			at := strings.Index(line, key)
			if at < 0 {
				t.Fatalf("%s missing from %q", key, line)
			}
			rest := line[at+len(key):]
			if len(rest) < 30 || !strings.HasSuffix(rest[:30], "Z") || rest[19] != '.' {
				t.Fatalf("%s timestamp is not fixed-width nine-digit: %q", field, rest)
			}
		}
	}
}

// TestLogDoesNotPadFreeText pins the value-column cap: a long reason must not set
// a column hundreds of columns wide, which would push every shorter value off the
// pane.
func TestLogDoesNotPadFreeText(t *testing.T) {
	dir := t.TempDir()
	leaf := &Leaf{Path: dir, Rel: "proj/00/00/00/01/proj-00000001"}
	long := strings.Repeat("x", 200)
	write(t, filepath.Join(dir, "@interventions"),
		`{"v":1,"ts":"2026-12-08T00:00:01Z","action":"start-failed","source":"mcp","outcome":"failed","reason":"`+long+`"}`+"\n"+
			`{"v":1,"ts":"2026-12-08T00:00:02Z","action":"unobservable","source":"@liveness","outcome":"observed","reason":"no live instance"}`)

	lines, err := leaf.Log("@interventions", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 {
		t.Fatalf("lines = %v", lines)
	}
	if !strings.Contains(lines[0], "reason="+long) {
		t.Fatalf("line = %q, want the long reason unpadded", lines[0])
	}
	// The short reason is right-aligned within the cap, not within the long value.
	at := strings.Index(lines[1], "reason=")
	if at < 0 {
		t.Fatalf("line = %q, want a reason field", lines[1])
	}
	rest := lines[1][at+len("reason="):]
	if !strings.HasSuffix(rest, "no live instance") {
		t.Fatalf("line = %q, want the short reason", lines[1])
	}
	if pad := len(rest) - len(strings.TrimLeft(rest, " ")); pad > maxValueColumn {
		t.Fatalf("the value is padded by %d columns, want at most %d", pad, maxValueColumn)
	}
	if len(lines[1]) > 120 || len(lines[1]) >= len(lines[0]) {
		t.Fatalf("line is %d columns (long row %d), want it bounded", len(lines[1]), len(lines[0]))
	}
}

// A JSON log is one table: a key that appears in any row starts at the same cell
// in every row, and a row without that key leaves the column blank.
func TestStateLogAlignsKeysAcrossRows(t *testing.T) {
	dir := t.TempDir()
	leaf := &Leaf{Path: dir, Rel: "proj/00/00/00/01/proj-00000001"}
	write(t, filepath.Join(dir, "@state"),
		`{"v":1,"ts":"2026-12-08T00:00:01Z","run":"r","seq":1,"from":"planned","to":"plan-reviewed","outcome":"completed","decision":"approve","reason":"unconditional"}`+"\n"+
			`{"v":1,"ts":"2026-12-08T00:00:02Z","run":"r","seq":2,"from":"plan-reviewed","to":"implemented","outcome":"completed","reason":"unconditional"}`)
	lines, err := leaf.Log("@state", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 {
		t.Fatalf("lines = %v", lines)
	}
	for _, key := range []string{"run=", "seq=", "reason="} {
		first, second := strings.Index(lines[0], key), strings.Index(lines[1], key)
		if first < 0 || second < 0 || first != second {
			t.Fatalf("%s columns = %d/%d:\n%s\n%s", key, first, second, lines[0], lines[1])
		}
	}
	// The row without a decision leaves that column blank rather than shifting
	// the reason into it.
	if strings.Contains(lines[1], "decision=") {
		t.Fatalf("a row without a decision invented the key: %s", lines[1])
	}
}

func TestAttemptTimestampsPadShortFractions(t *testing.T) {
	dir := t.TempDir()
	leaf := &Leaf{Path: dir, Rel: "proj/00/00/00/01/proj-00000001"}
	write(t, filepath.Join(dir, "@attempts"),
		`{"version":2,"issue":"o/p#1","ticket":78,"kind":"route","status":"running","state":"triaging","stateKind":"work","requestedAt":"2026-12-28T14:04:16.28435101Z","ts":"2026-12-28T15:25:26.30044751Z"}`+"\n"+
			`{"version":2,"issue":"o/p#1","ticket":77,"kind":"route","status":"running","state":"planning","stateKind":"work","requestedAt":"2026-12-28T13:59:25.16988135Z","ts":"2026-12-28T13:59:36.296936333Z"}`)
	lines, err := leaf.Log("@attempts", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 {
		t.Fatalf("lines = %v", lines)
	}
	if !strings.Contains(lines[0], "requested=2026-12-28T14:04:16.284351010Z") ||
		!strings.Contains(lines[0], "updated=2026-12-28T15:25:26.300447510Z") {
		t.Fatalf("short fractions were not padded: %q", lines[0])
	}
	if !strings.Contains(lines[1], "requested=2026-12-28T13:59:25.169881350Z") ||
		!strings.Contains(lines[1], "updated=2026-12-28T13:59:36.296936333Z") {
		t.Fatalf("nine-digit fractions were not preserved: %q", lines[1])
	}
	for _, line := range lines {
		if strings.Contains(line, "requested= 2026") || strings.Contains(line, "updated= 2026") {
			t.Fatalf("timestamp was leading-padded: %q", line)
		}
	}
}
