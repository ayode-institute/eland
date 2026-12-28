// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package registry opens one registry root and reads leaves from it.
//
// The root is supplied at launch and is never discovered, defaulted or
// inferred. A reader that picks its own root answers questions about a tree
// nobody asked about, which is worse than refusing. The storage root, which
// holds the per-issue local state, is derived only from the one layout the fleet
// uses (`<storage-root>/registry`) or named explicitly with --storage-root.
//
// The package refuses a legacy publication tree by name. The contract forbids
// building on it — it is keyed by host, date and instance, so an issue cannot be
// found from a path at all — and a reader that silently accepted one would
// become the second opinion the redesign exists to remove.
package registry

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ayode-institute/eland/internal/view/address"
	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/eland/internal/view/sassaby"
	"github.com/ayode-institute/eland/internal/view/textwidth"
)

var (
	// ErrRoot reports a root this package cannot use.
	ErrRoot = errors.New("unusable registry root")
	// ErrLegacy reports a legacy publication tree, which is refused by name.
	ErrLegacy = errors.New("legacy publication tree")
	// ErrPointerChain reports a pointer to a pointer, which is a defect rather
	// than a chain to follow.
	ErrPointerChain = errors.New("pointer to a pointer")
	// ErrEscape reports a leaf reference that leaves the root.
	ErrEscape = errors.New("leaf reference leaves the registry root")
)

// Reserved names sit in the store's `_` namespace and can never collide with a
// project directory.
// The link indexes are writer-maintained and mutually exclusive. The names are
// part of the registry contract, so they are exported for the reader's
// classification and its tests.
const (
	IndexDirectory     = "_index"
	LiveDirectory      = "_live"
	WaitingDirectory   = "_waiting"
	AttentionDirectory = "_attention"
	SucceededDirectory = "_succeeded"
	ClosedDirectory    = "_closed"

	indexDirectory     = IndexDirectory
	liveDirectory      = LiveDirectory
	waitingDirectory   = WaitingDirectory
	attentionDirectory = AttentionDirectory
	succeededDirectory = SucceededDirectory
	closedDirectory    = ClosedDirectory
)

// legacyMarkers are directory names only the retired publication format uses.
var legacyMarkers = map[string]bool{
	"registry-v2":   true,
	"registry":      true,
	"projection-v1": true,
}

// Root is an opened registry root.
type Root struct {
	path        string
	storageRoot string
	finish      *finishCache
}

// Open validates path and returns the root.
//
// The path must be absolute: a relative root is interpreted against the caller's
// working directory, which is exactly the silent divergence a monitor must not
// have.
func Open(path string) (*Root, error) {
	if path == "" {
		return nil, fmt.Errorf("%w: no root was supplied; the root is a launch parameter, not a default", ErrRoot)
	}
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("%w: %q is relative; the root must be absolute", ErrRoot, path)
	}
	cleaned := filepath.Clean(path)
	info, err := os.Stat(cleaned)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrRoot, cleaned, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: %s is not a directory", ErrRoot, cleaned)
	}
	if err := checkRoot(cleaned); err != nil {
		return nil, err
	}
	return &Root{path: cleaned, storageRoot: defaultStorageRoot(cleaned), finish: &finishCache{}}, nil
}

// defaultStorageRoot returns the storage root that contains a registry root when
// the layout makes it derivable, and "" otherwise.
//
// The fleet mounts the registry at `<storage-root>/registry`, so the parent of a
// root directory named `registry` is the storage root. There is no search beyond
// that one shape: a reader that guessed at a deeper tree would answer about a
// directory nobody named.
func defaultStorageRoot(registryPath string) string {
	if filepath.Base(registryPath) != "registry" {
		return ""
	}
	parent := filepath.Dir(registryPath)
	if info, err := os.Stat(parent); err == nil && info.IsDir() {
		return parent
	}
	return ""
}

// SetStorageRoot names the storage root explicitly, replacing any default.
//
// The value must be absolute and name an existing directory. An empty value is
// accepted and leaves the derived default in place.
func (r *Root) SetStorageRoot(path string) error {
	if path == "" {
		return nil
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%w: --storage-root %q is relative; the storage root must be absolute", ErrRoot, path)
	}
	cleaned := filepath.Clean(path)
	info, err := os.Stat(cleaned)
	if err != nil {
		return fmt.Errorf("%w: --storage-root %s: %w", ErrRoot, cleaned, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: --storage-root %s is not a directory", ErrRoot, cleaned)
	}
	r.storageRoot = cleaned
	return nil
}

// StorageRoot returns the storage root the root will read local state through,
// or "" when none is derivable or configured.
func (r *Root) StorageRoot() string { return r.storageRoot }

// checkRoot decides whether path is a registry root.
//
// The retired publication tree is refused **by name only when the root itself
// carries it**, because that means the caller pointed at a run directory rather
// than a registry. A root that carries a retired tree *beside* a registry surface
// is accepted: the launcher's Sassaby mount holds run trees and issue leaves in
// the same tree, and refusing it would refuse the only root the fleet has. When
// neither a registry surface nor a retired root is present, the root is simply
// not a registry, and that is what the error says.
func checkRoot(path string) error {
	if hasLegacyMarker(path) {
		return legacyError(path)
	}
	if hasRegistrySurface(path) {
		return nil
	}
	hint := "the root is supplied at launch"
	if found, ok := searchLegacy(path, 0, legacySearchDepth); ok {
		hint = fmt.Sprintf("%s holds a retired publication tree at %s and no registry surface; if that is the launcher's mount, point the reader at the registry root instead", path, found)
	}
	return fmt.Errorf("%w: %s has no %s, no %s and no issue leaf — %s", ErrRoot, path, indexDirectory, liveDirectory, hint)
}

// hasRegistrySurface reports whether a root already holds anything a registry
// is made of: the reserved index or live directories, or one issue leaf.
//
// A leaf is checked rather than only the reserved names because a registry that
// nothing has claimed yet has neither `_index` nor `_live`, and it is still the
// registry a writer is about to fill.
func hasRegistrySurface(path string) bool {
	if exists(filepath.Join(path, indexDirectory)) || exists(filepath.Join(path, liveDirectory)) {
		return true
	}
	projects, err := os.ReadDir(path)
	if err != nil {
		return false
	}
	for _, project := range projects {
		if !project.IsDir() || strings.HasPrefix(project.Name(), "_") {
			continue
		}
		if hasLeafUnder(filepath.Join(path, project.Name()), project.Name(), 0) {
			return true
		}
	}
	return false
}

// hasLeafUnder walks the declared shard geometry looking for one leaf directory
// holding at least one collection. It stops at the first hit.
func hasLeafUnder(dir, project string, level int) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), "_") {
			continue
		}
		next := filepath.Join(dir, entry.Name())
		if level < depth {
			if hasLeafUnder(next, project, level+1) {
				return true
			}
			continue
		}
		if !strings.HasPrefix(entry.Name(), project+"-") {
			continue
		}
		collections, err := os.ReadDir(next)
		if err != nil {
			continue
		}
		for _, collection := range collections {
			if strings.HasPrefix(collection.Name(), "@") {
				return true
			}
		}
	}
	return false
}

// legacySearchDepth bounds the search for a retired marker below the root. The
// marker sits four levels down in the retired shape; a deeper match is a foreign
// file, not a tree this reader should reason about.
const legacySearchDepth = 4

func searchLegacy(path string, depth, limit int) (string, bool) {
	if depth >= limit {
		return "", false
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return "", false
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if legacyMarkers[entry.Name()] {
			return filepath.Join(path, entry.Name()), true
		}
		if found, ok := searchLegacy(filepath.Join(path, entry.Name()), depth+1, limit); ok {
			return found, true
		}
	}
	return "", false
}

// Path returns the root's absolute path.
func (r *Root) Path() string { return r.path }

func legacyError(path string) error {
	return fmt.Errorf("%w: %s carries a retired publication tree; the contract forbids reading it (keyed by host, date and instance, so an issue cannot be found from a path at all)",
		ErrLegacy, path)
}

func hasLegacyMarker(path string) bool {
	entries, err := os.ReadDir(path)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() && legacyMarkers[entry.Name()] {
			return true
		}
	}
	return false
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// Leaf is one issue's leaf directory.
type Leaf struct {
	// finish caches the collection's last finish row. It belongs to the root, so it
	// outlives the leaf values a refresh recreates.
	finish *finishCache
	// storageRoot is the storage root this leaf reads local state through. It is
	// empty when none was configured or derivable.
	storageRoot string
	// Path is the absolute path of the leaf.
	Path string
	// Rel is the leaf path relative to the root, which is what index and pointer
	// rows carry.
	Rel string
	// Via is the pointer that redirected this lookup, when one did.
	Via *records.Pointer
}

// StorageRoot returns the storage root this leaf reads local state through.
func (l *Leaf) StorageRoot() string { return l.storageRoot }

// Liveness returns the leaf's `@liveness` row, or nil when it has none.
func (l *Leaf) Liveness() (*records.Liveness, error) {
	row, err := sassaby.Last(filepath.Join(l.Path, "@liveness"))
	if err != nil {
		if errors.Is(err, sassaby.ErrNoRecord) {
			return nil, nil
		}
		return nil, err
	}
	decoded, err := records.DecodeLiveness(row.Bytes)
	if err != nil {
		return nil, err
	}
	return &decoded, nil
}

// Supervision returns the leaf's `@supervision` row, or nil when it has none.
func (l *Leaf) Supervision() (*records.Supervision, error) {
	row, err := sassaby.Last(filepath.Join(l.Path, "@supervision"))
	if err != nil {
		if errors.Is(err, sassaby.ErrNoRecord) {
			return nil, nil
		}
		return nil, err
	}
	decoded, err := records.DecodeSupervision(row.Bytes)
	if err != nil {
		return nil, err
	}
	return &decoded, nil
}

// Session returns the leaf's `@session` row, or nil when it has none.
func (l *Leaf) Session() (*records.Session, error) {
	row, err := sassaby.Last(filepath.Join(l.Path, "@session"))
	if err != nil {
		if errors.Is(err, sassaby.ErrNoRecord) {
			return nil, nil
		}
		return nil, err
	}
	decoded, err := records.DecodeSession(row.Bytes)
	if err != nil {
		return nil, err
	}
	return &decoded, nil
}

// ReadySession returns the newest `@session` row that carries a storage block.
//
// Ready rows name the run the leaf is serving; the newest row may be a stop or
// an intervention with no paths on it. This is the reference a reader follows to
// the run directory, so it walks back to the newest row that recorded one rather
// than assuming the last row did.
func (l *Leaf) ReadySession() (*records.Session, error) {
	rows, err := sassaby.All(filepath.Join(l.Path, "@session"))
	if err != nil {
		if errors.Is(err, sassaby.ErrNoRecord) {
			return nil, nil
		}
		return nil, err
	}
	for index := len(rows) - 1; index >= 0; index-- {
		decoded, err := records.DecodeSession(rows[index].Bytes)
		if err != nil {
			return nil, err
		}
		if decoded.Storage != nil {
			return &decoded, nil
		}
	}
	return nil, nil
}

// SessionSpan is one instance's span in a leaf: the ready row that started it,
// and the stop row that ended it when one was written.
type SessionSpan struct {
	Instance    string
	Agent       string
	Step        string
	Run         string
	PID         int
	StartedAt   string
	Stopped     bool
	StopReason  string
	StoppedAt   string
	ExitCode    int
	WallMs      int64
	TreeKilled  string
	LogFailures int64
	SessionID   string
	// Storage is the ready row's storage geometry. It names the run's log
	// directory, which is where the per-instance telemetry lives; a legacy row
	// without it has no history log to read.
	Storage *records.Storage
}

// Sessions returns every instance that has written to this leaf, newest first,
// bounded to limit, with the total count.
//
// The leaf is per issue, not per instance: each Klipspringer instance appends its
// own `ready` row when it starts and its `stop` row when it ends, so the
// collection is the history of everything that has worked the issue. Reading only
// the newest row answers "what is running"; reading the collection answers "what
// has run", which is what a job tree is for.
func (l *Leaf) Sessions(limit int) ([]SessionSpan, int, error) {
	rows, err := sassaby.All(filepath.Join(l.Path, "@session"))
	if err != nil {
		if errors.Is(err, sassaby.ErrNoRecord) {
			return nil, 0, nil
		}
		return nil, 0, err
	}
	var order []string
	spans := map[string]*SessionSpan{}
	for _, row := range rows {
		decoded, err := records.DecodeSession(row.Bytes)
		if err != nil {
			return nil, 0, err
		}
		// Instances are paired on the identifier the writer gives every row. Older
		// rows may predate one field, so the fallbacks run in order of reliability.
		key := decoded.Instance
		if key == "" {
			key = decoded.LiveKey
		}
		if key == "" && decoded.PID != 0 {
			key = fmt.Sprintf("pid-%d", decoded.PID)
		}
		if key == "" {
			continue
		}
		span, known := spans[key]
		if !known {
			span = &SessionSpan{}
			spans[key] = span
			order = append(order, key)
		}
		switch decoded.Kind {
		case records.SessionReady:
			if span.Instance == "" {
				span.Instance = decoded.Instance
				span.Agent = decoded.Agent
				span.Step = decoded.Step
				span.Run = decoded.Run
				span.PID = decoded.PID
				span.StartedAt = decoded.Timestamp()
				span.SessionID = decoded.SessionID
				span.Storage = decoded.Storage
			}
		case records.SessionStop:
			span.Stopped = true
			span.StoppedAt = decoded.Timestamp()
			span.StopReason = decoded.Reason
			span.ExitCode = decoded.ExitCode
			span.WallMs = decoded.WallMs
			span.TreeKilled = decoded.TreeKilled.String()
			span.LogFailures = decoded.LogFailures
		}
	}
	out := make([]SessionSpan, 0, len(order))
	for index := len(order) - 1; index >= 0; index-- {
		out = append(out, *spans[order[index]])
	}
	total := len(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, total, nil
}

// Tools returns the leaf's last `@tools` row, or nil when it has none.
func (l *Leaf) Tools() (*records.Tools, error) {
	row, err := sassaby.Last(filepath.Join(l.Path, "@tools"))
	if err != nil {
		if errors.Is(err, sassaby.ErrNoRecord) {
			return nil, nil
		}
		return nil, err
	}
	decoded, err := records.DecodeTools(row.Bytes)
	if err != nil {
		return nil, err
	}
	return &decoded, nil
}

// Summary returns the leaf's last `@summary` row, or nil when it has none.
func (l *Leaf) Summary() (*records.Summary, error) {
	row, err := sassaby.Last(filepath.Join(l.Path, "@summary"))
	if err != nil {
		if errors.Is(err, sassaby.ErrNoRecord) {
			return nil, nil
		}
		return nil, err
	}
	decoded, err := records.DecodeSummary(row.Bytes)
	if err != nil {
		return nil, err
	}
	return &decoded, nil
}

// finishCache remembers each leaf's last finish row, keyed by the collection's
// record count.
//
// A move of the cursor re-reads the selected job's record, and the scan that finds
// the finish row walks back up to finishScanBudget rows through the mount. The
// count is appended to on every write, so an unchanged count is proof that the
// cached answer still describes the collection.
type finishCache struct {
	mu      sync.Mutex
	entries map[string]finishEntry
}

type finishEntry struct {
	count  int64
	finish *records.Provider
}

// lookup returns the cached finish row for a count, and whether it is known. A
// known nil is the answer "this collection has no finish row at this count".
func (c *finishCache) lookup(path string, count int64) (*records.Provider, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, known := c.entries[path]
	if !known || entry.count != count {
		return nil, false
	}
	return entry.finish, true
}

// store files the answer for a count.
func (c *finishCache) store(path string, count int64, finish *records.Provider) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]finishEntry{}
	}
	c.entries[path] = finishEntry{count: count, finish: finish}
}

// finishScanBudget bounds how far back a selector scan looks for a finish row.
// A turn writes one finish row and then deltas for the next, so the newest
// finish is always within a handful of rows; the budget exists so a pathological
// log cannot turn one read into a hundred.
const finishScanBudget = 64

// LastProviderFinish returns the last `@provider` row whose kind is `finish`.
//
// The last row is not necessarily a finish row: mid-turn it is the newest delta,
// whose `chars` is an integer rather than a class triple. Reading the last row
// and calling it a finish is the mistake the contract warns about explicitly.
//
// Where the store serves selectors, the scan walks back from the end and stops at
// the first finish row, so a long log costs a few rows rather than the whole
// collection. Nowhere else is a whole-file read; a plain directory has no random
// access to offer, so it is read once and scanned forward.
func (l *Leaf) LastProviderFinish() (*records.Provider, error) {
	path := filepath.Join(l.Path, "@provider")
	if sassaby.SelectorsServed(path) {
		total, err := sassaby.Count(path)
		if err != nil {
			if errors.Is(err, sassaby.ErrNoRecord) {
				return nil, nil
			}
			return nil, err
		}
		// The count changes on every append, so a matching count proves the cached
		// answer is still the current one. That turns a 64-row walk on every cursor
		// move into one cheap read, without ever reporting a stale turn.
		if finish, known := l.finish.lookup(path, total); known {
			return finish, nil
		}
		finish, found, err := lastFinishBySelector(path, total)
		if err != nil {
			return nil, err
		}
		if found {
			l.finish.store(path, total, finish)
			return finish, nil
		}
	}
	rows, err := sassaby.All(path)
	if err != nil {
		if errors.Is(err, sassaby.ErrNoRecord) {
			return nil, nil
		}
		return nil, err
	}
	var finished *records.Provider
	for _, row := range rows {
		decoded, err := records.DecodeProvider(row.Bytes)
		if err != nil {
			return nil, err
		}
		if decoded.Kind == records.ProviderFinish {
			candidate := decoded
			finished = &candidate
		}
	}
	if total, err := sassaby.Count(path); err == nil {
		l.finish.store(path, total, finished)
	}
	return finished, nil
}

// lastFinishBySelector walks back from the newest row until it finds a finish
// row, or exhausts the budget.
func lastFinishBySelector(path string, total int64) (*records.Provider, bool, error) {
	for index := total - 1; index >= 0 && index >= total-finishScanBudget; index-- {
		row, err := sassaby.At(path, index)
		if err != nil {
			if errors.Is(err, sassaby.ErrNoRecord) {
				return nil, false, nil
			}
			return nil, false, err
		}
		decoded, err := records.DecodeProvider(row.Bytes)
		if err != nil {
			return nil, false, err
		}
		if decoded.Kind == records.ProviderFinish {
			return &decoded, true, nil
		}
	}
	return nil, false, nil
}

// Interventions returns every `@interventions` row in file order, and whether
// the collection exists at all.
//
// Rows are decoded as the union of both writers' vocabularies: the contract's
// kind rows and Eland's action rows. The two answers are distinct: a collection
// that exists and holds no rows says nothing tried to help, and a collection that
// does not exist says nothing at all. Collapsing them would report "no attempt"
// whenever no producer has ever written the collection, which is the false
// negative the collection exists to prevent.
func (l *Leaf) Interventions() ([]records.InterventionLog, bool, error) {
	path := filepath.Join(l.Path, "@interventions")
	rows, err := sassaby.All(path)
	if err != nil {
		if errors.Is(err, sassaby.ErrNoRecord) {
			return nil, false, nil
		}
		return nil, false, err
	}
	out := make([]records.InterventionLog, 0, len(rows))
	for _, row := range rows {
		decoded, err := records.DecodeInterventionLog(row.Bytes)
		if err != nil {
			return nil, true, err
		}
		out = append(out, decoded)
	}
	return out, true, nil
}

// LastIntervention returns the newest HELP row in `@interventions` and whether
// the collection exists.
//
// The newest row may be a lifecycle action (start-issued, stop-issued, adopted),
// which says what Eland did to the session rather than whether the step was
// helped. The decision needs the newest nudge/steer/interrupt or wake row, so the
// collection is scanned from the end and the first help row is returned. When no
// help row exists the result is nil, and Recorded still distinguishes an empty
// collection (nothing tried) from an absent one (nothing recorded).
func (l *Leaf) LastIntervention() (*records.InterventionLog, bool, error) {
	path := filepath.Join(l.Path, "@interventions")
	rows, err := sassaby.All(path)
	if err != nil {
		if errors.Is(err, sassaby.ErrNoRecord) {
			// A missing collection and an empty one both answer ENOENT, so the
			// existence check is what tells them apart.
			present, existsErr := sassaby.Exists(path)
			if existsErr != nil {
				return nil, false, existsErr
			}
			return nil, present, nil
		}
		return nil, false, err
	}
	out := make([]records.InterventionLog, 0, len(rows))
	for _, row := range rows {
		decoded, err := records.DecodeInterventionLog(row.Bytes)
		if err != nil {
			return nil, true, err
		}
		out = append(out, decoded)
	}
	return records.NewestHelp(out), true, nil
}

// Log returns the most recent rows of one collection, oldest first, each as
// "<time> <event>".
//
// The collection is named by the caller, not inferred: a reader choosing which log
// to read is asking a question about one collection, and answering with a merge of
// several would report an order that no writer produced.
//
// Fields are laid out in columns: a name begins at a fixed column and its value ends
// at one, so a run of samples can be read down a column instead of across every
// line. Widths are measured over the rows this read returned, per shape — the
// ordered field names — because a row that does not carry a field must not be
// padded for it to the width of a row that does.
func (l *Leaf) Log(collection string, limit int) ([]string, error) {
	if collection == "" {
		return nil, nil
	}
	if strings.HasPrefix(collection, "history/") {
		name := strings.TrimPrefix(collection, "history/")
		if strings.HasSuffix(name, ".md") {
			return l.archivistReport(strings.TrimSuffix(name, ".md"))
		}
		name = strings.TrimSuffix(name, ".log")
		return l.historyLog(name, limit)
	}
	if strings.HasPrefix(collection, "local/") {
		return l.logLocal(collection, limit)
	}
	rows, err := sassaby.All(filepath.Join(l.Path, collection))
	if err != nil {
		if errors.Is(err, sassaby.ErrNoRecord) {
			return nil, nil
		}
		return nil, err
	}
	if limit > 0 && len(rows) > limit {
		rows = rows[len(rows)-limit:]
	}
	logged := make([]logRow, 0, len(rows))
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		entry, err := describeLogRow(collection, row.Bytes)
		if err != nil {
			// One unreadable row must not empty the pane; it is reported in place.
			out = append(out, collection+" unreadable: "+err.Error())
			continue
		}
		logged = append(logged, entry)
		// A readable row keeps its place until every column width is known.
		out = append(out, "")
	}
	layout := logLayoutFor(logged)
	next := 0
	for index, line := range out {
		if line != "" {
			continue
		}
		out[index] = logged[next].render(layout)
		next++
	}
	return out, nil
}

// logField is one named value in a log row. Timestamp values are left aligned
// so differing fractional precision never inserts leading padding after the
// key; other values are right aligned.
type logField struct {
	name      string
	value     string
	alignLeft bool
}

// logRow is one row's log event before it is laid out: when it was written, what
// wrote it, the bare words it states, and its named fields.
type logRow struct {
	at      time.Time
	subject string
	words   []string
	fields  []logField
}

// maxValueColumn bounds a value column. Fields that fit — counts, verdicts, ids,
// CPU times and RFC3339 timestamps — line up; free text such as a reason or a
// message does not set a column hundreds of columns wide, which would push every
// other value off screen. The bound is wide enough for a nanosecond timestamp
// with a numeric zone offset, so timestamp columns stay aligned instead of
// overflowing and shifting every later key.
const maxValueColumn = 36

// logLayout is the column layout for one read. It is one layout for every row:
// a key that appears in any row gets a column, and a row without it leaves the
// column blank, so the same key starts at the same cell on every line.
type logLayout struct {
	subject int
	words   int
	fields  []string
	keys    []int
	values  []int
}

// logLayoutFor measures one union layout over every row in the read. Fields are
// merged in the order their rows state them, so a decision stays before the
// reason that follows it even when the oldest row has no decision.
func logLayoutFor(rows []logRow) *logLayout {
	layout := &logLayout{}
	for _, row := range rows {
		if width := textwidth.DisplayWidth(row.subject); width > layout.subject {
			layout.subject = width
		}
		if width := textwidth.DisplayWidth(strings.Join(row.words, " ")); width > layout.words {
			layout.words = width
		}
		layout.fields = mergeFieldOrder(layout.fields, row.fields)
	}
	layout.keys = make([]int, len(layout.fields))
	layout.values = make([]int, len(layout.fields))
	for _, row := range rows {
		for _, field := range row.fields {
			index := fieldIndex(layout.fields, field.name)
			if index < 0 {
				continue
			}
			// A key is measured with its '=', which is part of the label's width.
			if width := textwidth.DisplayWidth(field.name) + 1; width > layout.keys[index] {
				layout.keys[index] = width
			}
			if width := textwidth.DisplayWidth(field.value); width > layout.values[index] {
				if width > maxValueColumn {
					width = maxValueColumn
				}
				layout.values[index] = width
			}
		}
	}
	return layout
}

// mergeFieldOrder adds one row's fields to the shared order, preserving the
// relative order every row states. A new field goes before the next field of
// this row that is already known, or at the end when none follows.
func mergeFieldOrder(order []string, fields []logField) []string {
	for index, field := range fields {
		if fieldIndex(order, field.name) >= 0 {
			continue
		}
		at := len(order)
		for next := index + 1; next < len(fields); next++ {
			if known := fieldIndex(order, fields[next].name); known >= 0 {
				at = known
				break
			}
		}
		order = append(order, "")
		copy(order[at+1:], order[at:])
		order[at] = field.name
	}
	return order
}

func fieldIndex(fields []string, name string) int {
	for index, field := range fields {
		if field == name {
			return index
		}
	}
	return -1
}

func findField(fields []logField, name string) (logField, bool) {
	for _, field := range fields {
		if field.name == name {
			return field, true
		}
	}
	return logField{}, false
}

// render lays one row out in the read's columns: the clock, the subject, the bare
// words, then each key and value. A field this row does not carry leaves its
// columns blank rather than shifting the keys that follow.
func (r logRow) render(layout *logLayout) string {
	var out strings.Builder
	if r.at.IsZero() {
		out.WriteString("        ")
	} else {
		out.WriteString(r.at.UTC().Format("15:04:05"))
	}
	out.WriteString(" ")
	out.WriteString(textwidth.PadRight(r.subject, layout.subject))
	if layout.words > 0 {
		out.WriteString(" ")
		out.WriteString(textwidth.PadRight(strings.Join(r.words, " "), layout.words))
	}
	for index, name := range layout.fields {
		out.WriteString(" ")
		field, ok := findField(r.fields, name)
		if !ok {
			out.WriteString(strings.Repeat(" ", layout.keys[index]+layout.values[index]))
			continue
		}
		out.WriteString(textwidth.PadRight(name+"=", layout.keys[index]))
		if field.alignLeft {
			out.WriteString(textwidth.PadRight(field.value, layout.values[index]))
		} else {
			out.WriteString(textwidth.PadLeft(field.value, layout.values[index]))
		}
	}
	return strings.TrimRight(out.String(), " ")
}

// describeLogRow renders one row as a log event.
func describeLogRow(collection string, raw []byte) (logRow, error) {
	switch collection {
	case "@supervision":
		row, err := records.DecodeSupervision(raw)
		if err != nil {
			return logRow{}, err
		}
		alive := row.Alive != nil && *row.Alive
		return logRow{
			at:      parseInstant(row.TS),
			subject: "supervision",
			fields: []logField{
				{name: "alive", value: strconv.FormatBool(alive)},
				{name: "rss", value: records.Mebibytes(row.RSSBytes)},
				{name: "cpu", value: records.CPUTime(row.CPUTicks)},
				{name: "openFiles", value: strconv.Itoa(row.OpenFiles)},
				{name: "journalAge", value: fmt.Sprintf("%dms", row.LastJournalAgeMs)},
			},
		}, nil
	case "@tools":
		row, err := records.DecodeTools(raw)
		if err != nil {
			return logRow{}, err
		}
		fields := []logField{{name: "phase", value: string(row.Phase)}}
		if row.Status != "" {
			fields = append(fields, logField{name: "status", value: row.Status})
		}
		if row.InputCharsSoFar != 0 {
			fields = append(fields, logField{name: "inputChars", value: strconv.FormatInt(row.InputCharsSoFar, 10)})
		}
		return logRow{at: parseInstant(row.Timestamp()), subject: "tools",
			words: []string{valueOrDash(row.Tool)}, fields: fields}, nil
	case "@session":
		row, err := records.DecodeSession(raw)
		if err != nil {
			return logRow{}, err
		}
		words := []string{string(row.Kind)}
		if row.Reason != "" {
			words = append(words, row.Reason)
		}
		if row.Instance != "" {
			words = append(words, row.Instance)
		}
		return logRow{at: parseInstant(row.Timestamp()), subject: "session", words: words}, nil
	case "@state":
		row, err := records.DecodeRouteState(raw)
		if err != nil {
			return logRow{}, err
		}
		words := []string{valueOrDash(row.From) + "→" + valueOrDash(row.To)}
		if row.Outcome != "" {
			words = append(words, string(row.Outcome))
		}
		fields := []logField{
			{name: "run", value: valueOrDash(runLabel(row.Run))},
			{name: "seq", value: strconv.FormatUint(row.Seq, 10)},
		}
		if row.Decision != "" {
			fields = append(fields, logField{name: "decision", value: row.Decision})
		}
		if reason := strings.Join(strings.Fields(row.Reason), " "); reason != "" {
			fields = append(fields, logField{name: "reason", value: reason})
		}
		if row.Terminal {
			fields = append(fields, logField{name: "terminal", value: "true"})
		}
		return logRow{at: parseInstant(row.Timestamp()), subject: "state", words: words, fields: fields}, nil
	case "@liveness":
		row, err := records.DecodeLiveness(raw)
		if err != nil {
			return logRow{}, err
		}
		return logRow{
			at:      parseInstant(row.Timestamp()),
			subject: "liveness",
			words:   []string{string(row.State)},
			fields: []logField{
				{name: "verdict", value: string(row.Verdict)},
				{name: "idleMs", value: strconv.FormatInt(row.IdleMs, 10)},
				{name: "progress", value: strconv.FormatUint(row.Progress().ProgressSeq, 10)},
			},
		}, nil
	case "@provider":
		row, err := records.DecodeProvider(raw)
		if err != nil {
			return logRow{}, err
		}
		fields := []logField{{name: "reqId", value: valueOrDash(row.ReqID)}}
		if row.Kind == records.ProviderFinish && row.Terminal != nil {
			terminal := row.Terminal.Kind
			if row.Terminal.Source != "" {
				terminal += "/" + row.Terminal.Source
			}
			fields = append(fields, logField{name: "terminal", value: terminal})
		}
		if row.Kind == records.ProviderDelta {
			fields = append(fields, logField{name: "class", value: string(row.Class)})
		}
		return logRow{at: parseInstant(row.Timestamp()), subject: "provider",
			words: []string{string(row.Kind)}, fields: fields}, nil
	case "@summary":
		row, err := records.DecodeSummary(raw)
		if err != nil {
			return logRow{}, err
		}
		return logRow{
			at:      parseInstant(row.Timestamp()),
			subject: "summary",
			fields: []logField{
				{name: "turns", value: strconv.FormatInt(row.Turns, 10)},
				{name: "modelCalls", value: strconv.FormatInt(row.ModelCalls, 10)},
				{name: "toolCalls", value: strconv.FormatInt(row.ToolCalls, 10)},
			},
		}, nil
	case "@interventions":
		row, err := records.DecodeInterventionLog(raw)
		if err != nil {
			return logRow{}, err
		}
		what := row.Kind
		if what == "" {
			what = row.Action
		}
		words := []string{valueOrDash(what)}
		if row.Source != "" {
			words = append(words, row.Source)
		}
		if row.Outcome != "" {
			words = append(words, row.Outcome)
		}
		var fields []logField
		if row.Delivery != "" {
			fields = append(fields, logField{name: "delivery", value: row.Delivery})
		}
		if reason := strings.Join(strings.Fields(row.Reason), " "); reason != "" {
			fields = append(fields, logField{name: "reason", value: reason})
		}
		return logRow{at: parseInstant(row.Timestamp()), subject: "intervention",
			words: words, fields: fields}, nil
	case "@pointer":
		row, err := records.DecodePointer(raw)
		if err != nil {
			return logRow{}, err
		}
		// A pointer carries no timestamp: it is an address, written once.
		return logRow{subject: "pointer", fields: []logField{
			{name: "umbrella", value: row.Umbrella},
			{name: "leaf", value: row.Leaf},
		}}, nil
	case "@attempts":
		row, err := records.DecodeAttempt(raw)
		if err != nil {
			return logRow{}, err
		}
		words := []string{row.Kind, string(row.Status)}
		if row.State != "" {
			words = append(words, row.State)
		}
		if row.Terminal != nil {
			words = append(words, string(row.Terminal.Outcome))
		}
		fields := []logField{
			{name: "ticket", value: strconv.FormatUint(row.Ticket, 10)},
			{name: "requested", value: fixedAttemptTimestamp(row.RequestedAt), alignLeft: true},
		}
		if row.TS != "" {
			fields = append(fields, logField{name: "updated", value: fixedAttemptTimestamp(row.TS), alignLeft: true})
		}
		return logRow{at: parseInstant(row.TS), subject: "attempt", words: words, fields: fields}, nil
	case "@issue":
		row, err := records.DecodeIssue(raw)
		if err != nil {
			return logRow{}, err
		}
		fields := []logField{}
		if row.Title != "" {
			fields = append(fields, logField{name: "title", value: row.Title})
		}
		if row.Description != "" {
			fields = append(fields, logField{name: "description", value: strings.Join(strings.Fields(row.Description), " ")})
		}
		return logRow{at: parseInstant(row.TS), subject: "issue", words: []string{row.Issue}, fields: fields}, nil
	}
	return logRow{}, fmt.Errorf("no log format for %s", collection)
}

// fixedAttemptTimestamp formats one timestamp with exactly nine fractional
// digits, preserving the timezone spelling. RFC3339Nano suppresses trailing
// zeros, so `...01Z` would otherwise be one column shorter than `...010Z` and
// leave a missing zero before the suffix.
func fixedAttemptTimestamp(value string) string {
	if value == "" {
		return value
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return value
	}
	return parsed.Format("2006-01-02T15:04:05.000000000Z07:00")
}

// parseInstant reads a row's timestamp, tolerating the writers' spellings.
func parseInstant(value string) time.Time {
	if value == "" {
		return time.Time{}
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

func valueOrDash(text string) string {
	if text == "" {
		return "-"
	}
	return text
}

// runLabel shortens a Hartebeest run id for a one-line log: the date-and-time
// prefix identifies a run, and the trailing hex makes the line too wide for the
// log pane.
func runLabel(run string) string {
	if at := strings.IndexByte(run, '-'); at > 0 {
		return run[:at]
	}
	return run
}

// Collections lists the `@` collections present in the leaf, sorted.
func (l *Leaf) Collections() ([]string, error) {
	entries, err := os.ReadDir(l.Path)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "@") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// Leaf resolves one issue to its leaf, following at most one pointer.
//
// The second return value reports whether any data was found. A found leaf may
// still have no `@liveness` row; that is the decide package's question, not
// this one's.
func (r *Root) Leaf(issue address.Issue) (*Leaf, bool, error) {
	rel, err := issue.LeafPath()
	if err != nil {
		return nil, false, err
	}
	return r.leafAt(rel, false)
}

// leafAt resolves a root-relative leaf path. When followPointer is false, a leaf
// carrying only a pointer is followed once; a second pointer is a defect.
func (r *Root) leafAt(rel string, followPointer bool) (*Leaf, bool, error) {
	abs, err := r.resolve(rel)
	if err != nil {
		return nil, false, err
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		if errors.Is(err, fs.ErrNotExist) || err == nil {
			return nil, false, nil
		}
		return nil, false, err
	}

	leaf := &Leaf{Path: abs, Rel: rel, finish: r.finish, storageRoot: r.storageRoot}
	live := exists(filepath.Join(abs, "@liveness"))
	pointerPresent := exists(filepath.Join(abs, "@pointer"))
	if live {
		return leaf, true, nil
	}
	if !pointerPresent {
		// The leaf exists but records neither a liveness row nor a pointer. It is
		// still a leaf with data, so the liveness decision applies: a missing
		// `@liveness` row is reported dead rather than treated as no data. Only a
		// leaf directory that holds nothing at all is "no data for this issue".
		collections, err := leaf.Collections()
		if err != nil {
			return nil, false, err
		}
		if len(collections) == 0 {
			return nil, false, nil
		}
		return leaf, true, nil
	}
	if followPointer {
		return nil, false, fmt.Errorf("%w: %s points onward instead of holding rows", ErrPointerChain, rel)
	}
	row, err := sassaby.Last(filepath.Join(abs, "@pointer"))
	if err != nil {
		return nil, false, err
	}
	pointer, err := records.DecodePointer(row.Bytes)
	if err != nil {
		return nil, false, err
	}
	target, found, err := r.leafAt(pointer.Leaf, true)
	if err != nil {
		return nil, false, err
	}
	if !found {
		return nil, false, fmt.Errorf("%w: %s points at %q, which does not exist", ErrPointerChain, rel, pointer.Leaf)
	}
	target.Via = &pointer
	return target, true, nil
}

// resolve turns a root-relative reference into an absolute path, refusing any
// reference that leaves the root.
func (r *Root) resolve(rel string) (string, error) {
	if rel == "" {
		return "", fmt.Errorf("%w: empty reference", ErrEscape)
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("%w: %q is absolute", ErrEscape, rel)
	}
	cleaned := filepath.Clean(rel)
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %q escapes", ErrEscape, rel)
	}
	abs := filepath.Join(r.path, cleaned)
	if !within(abs, r.path) {
		return "", fmt.Errorf("%w: %q escapes", ErrEscape, rel)
	}
	return abs, nil
}

func within(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Live is one entry of a link index: a running claim or a suspended or
// finished route.
type Live struct {
	// Key is the link's name, which is the leaf's own name.
	Key string
	// Target is the link's target as read back, which the store keeps relative.
	Target string
	// Leaf is the resolved leaf. It is nil when the target is missing.
	Leaf *Leaf
	// Err is set when the entry could not be read or resolved. An unreadable
	// target is reported as a link and treated as ended, never as absent.
	Err error
}

// LiveLinks enumerates `_live`.
//
// The links are the enumeration: no index read, no path function and no tree
// walk is involved, which is the whole reason the directory exists.
func (r *Root) LiveLinks() ([]Live, error) {
	return r.linksIn(liveDirectory, false)
}

// SuspendedLinks is retired with `_suspended`. There is deliberately no method:
// a suspended route lives in `_attention` or `_waiting`, and a reader that still
// looks for the retired directory would give the old model a second meaning.

// WaitingLinks enumerates `_waiting`, the suspended routes waiting on a lease or
// a dependency.
func (r *Root) WaitingLinks() ([]Live, error) {
	return r.linksIn(waitingDirectory, true)
}

// AttentionLinks enumerates `_attention`, the suspended routes that need a
// question, decision, failure or completion resolved.
func (r *Root) AttentionLinks() ([]Live, error) {
	return r.linksIn(attentionDirectory, true)
}

// SucceededLinks enumerates `_succeeded`, the terminal routes whose outcome is
// delivered. Its absence is an empty set: a registry whose runs have not
// finished yet has no directory.
func (r *Root) SucceededLinks() ([]Live, error) {
	return r.linksIn(succeededDirectory, true)
}

// ClosedLinks enumerates `_closed`, the terminal routes whose authorised
// non-delivery outcome closed them.
func (r *Root) ClosedLinks() ([]Live, error) {
	return r.linksIn(closedDirectory, true)
}

// RemoveSucceeded unlinks one entry from _succeeded. It is one of the reader's
// only two mutations: the leaf, _live and every other entry are left alone. The
// key is a link name, never a path; a value that escapes the index is refused
// rather than resolved.
func (r *Root) RemoveSucceeded(key string) error {
	return r.removeIndexLink(succeededDirectory, key)
}

// RemoveClosed unlinks one entry from _closed, acknowledging a completed
// terminal non-delivery route. The leaf, _live and every other index entry are
// left alone.
func (r *Root) RemoveClosed(key string) error {
	return r.removeIndexLink(closedDirectory, key)
}

// RemoveStaleSuspendedLink unlinks key from _attention or _waiting and returns
// the index directory it was removed from. It is the cleanup path for a stale
// suspended link whose leaf's current writer record is terminal; the caller
// establishes terminality first. An absent link in both indexes returns "".
func (r *Root) RemoveStaleSuspendedLink(key string) (string, error) {
	for _, directory := range []string{attentionDirectory, waitingDirectory} {
		err := r.removeIndexLink(directory, key)
		if err == nil {
			return directory, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	return "", nil
}

func (r *Root) removeIndexLink(directory, key string) error {
	if strings.TrimSpace(key) == "" || key != filepath.Base(key) || key == "." || key == ".." {
		return fmt.Errorf("%w: %q is not a %s key", ErrRoot, key, directory)
	}
	path := filepath.Join(r.path, directory, key)
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("remove %s link %s: %w", directory, path, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return fmt.Errorf("%w: %s is not a symlink", ErrRoot, path)
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove %s link %s: %w", directory, path, err)
	}
	return nil
}

func (r *Root) linksIn(directory string, optional bool) ([]Live, error) {
	entries, err := os.ReadDir(filepath.Join(r.path, directory))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			if optional {
				return nil, nil
			}
			return nil, fmt.Errorf("%w: %s has no %s directory", ErrRoot, r.path, directory)
		}
		return nil, err
	}
	var links []Live
	for _, entry := range entries {
		linkPath := filepath.Join(r.path, directory, entry.Name())
		target, err := os.Readlink(linkPath)
		if err != nil {
			links = append(links, Live{Key: entry.Name(), Err: fmt.Errorf("read link: %w", err)})
			continue
		}
		// The store keeps link targets relative so a mount survives being
		// remounted elsewhere; resolve against the link's own directory.
		resolved := target
		if !filepath.IsAbs(resolved) {
			resolved = filepath.Join(filepath.Dir(linkPath), resolved)
		}
		leaf := &Leaf{Path: filepath.Clean(resolved), finish: r.finish, storageRoot: r.storageRoot}
		if rel, err := filepath.Rel(r.path, leaf.Path); err == nil {
			leaf.Rel = rel
		}
		link := Live{Key: entry.Name(), Target: target, Leaf: leaf}
		if info, err := os.Stat(leaf.Path); err != nil || !info.IsDir() {
			// A dangling link is a link. It is reported, and its instance is
			// treated as ended.
			link.Err = fmt.Errorf("target %q is not a readable leaf: %w", target, err)
		}
		links = append(links, link)
	}
	sort.Slice(links, func(i, j int) bool { return links[i].Key < links[j].Key })
	return links, nil
}

// Agents reads `_index/@agents`.
func (r *Root) Agents() ([]records.IndexAgent, error) {
	return readIndex(filepath.Join(r.path, indexDirectory, "@agents"), records.DecodeIndexAgent)
}

// Runs reads `_index/@runs`.
func (r *Root) Runs() ([]records.IndexRun, error) {
	return readIndex(filepath.Join(r.path, indexDirectory, "@runs"), records.DecodeIndexRun)
}

// PendingLeases reads `_index/@pendingLeases`, Eland's append-only admission
// log, and returns the newest row per ticket in ticket order. Terminal rows are
// kept in the collection for audit; the caller can filter with State.Active.
func (r *Root) PendingLeases() ([]records.PendingLease, error) {
	rows, err := readIndex(filepath.Join(r.path, indexDirectory, "@pendingLeases"), records.DecodePendingLease)
	if err != nil {
		return nil, err
	}
	latest := map[uint64]records.PendingLease{}
	for _, row := range rows {
		latest[row.Ticket] = row
	}
	out := make([]records.PendingLease, 0, len(latest))
	for _, row := range latest {
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Ticket < out[j].Ticket })
	return out, nil
}

func readIndex[T any](path string, decode func([]byte) (T, error)) ([]T, error) {
	rows, err := sassaby.All(path)
	if err != nil {
		if errors.Is(err, sassaby.ErrNoRecord) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]T, 0, len(rows))
	for _, row := range rows {
		decoded, err := decode(row.Bytes)
		if err != nil {
			return nil, err
		}
		out = append(out, decoded)
	}
	return out, nil
}

// Leaves enumerates every leaf directory under the root by walking the declared
// geometry: project, then four shard levels, then the leaf.
//
// This is the expensive enumeration and it is deliberately not the default; the
// default is `_live`. It exists for verification, where completeness matters
// more than cost, and it never descends below a leaf.
func (r *Root) Leaves() ([]*Leaf, error) {
	var leaves []*Leaf
	projects, err := os.ReadDir(r.path)
	if err != nil {
		return nil, err
	}
	for _, project := range projects {
		if !project.IsDir() || strings.HasPrefix(project.Name(), "_") {
			continue
		}
		leaves = append(leaves, r.shardLeaves(project.Name(), []string{}, 0)...)
	}
	sort.Slice(leaves, func(i, j int) bool { return leaves[i].Rel < leaves[j].Rel })
	return leaves, nil
}

// depth is the number of shard levels between a project and its leaves.
const depth = 4

func (r *Root) shardLeaves(prefix string, parts []string, level int) []*Leaf {
	current := filepath.Join(append([]string{r.path, prefix}, parts...)...)
	entries, err := os.ReadDir(current)
	if err != nil {
		return nil
	}
	var leaves []*Leaf
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), "_") {
			continue
		}
		next := append(append([]string(nil), parts...), entry.Name())
		if level < depth {
			leaves = append(leaves, r.shardLeaves(prefix, next, level+1)...)
			continue
		}
		rel := filepath.Join(append([]string{prefix}, next...)...)
		leaves = append(leaves, &Leaf{Path: filepath.Join(current, entry.Name()), Rel: rel, finish: r.finish, storageRoot: r.storageRoot})
	}
	return leaves
}
