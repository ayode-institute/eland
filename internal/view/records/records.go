// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package records models the registry's row vocabulary exactly as the contract
// declares it.
//
// This package reads. It never derives a verdict, recomputes a counter or
// repairs a row: the writer owns the verdict, and a reader that forms a second
// opinion about whether an agent is working is the defect the contract exists
// to remove.
//
// # Two writers, one vocabulary
//
// The contract declares one row shape, and the writers that implement it have
// not converged on every spelling. Where they differ in a way a reader can
// absorb without guessing, this package absorbs it and says so — a timestamp
// written as `at` is a timestamp; an issue written as a bare number is what the
// writer recorded; `covers` carrying collection names instead of issue
// references is a different vocabulary in the same field, and is not reported as
// an umbrella relation. Where they differ in a way that would require a guess,
// the row is refused.
package records

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// Text decodes a JSON string, or a JSON number rendered as its decimal text.
//
// Some writers record an identifier as a number and others as the canonical
// string. Refusing the other spelling would make the reader unable to read a leaf
// at all; coercing silently would hide which spelling the writer chose. This
// accepts both and preserves what was recorded.
type Text string

// UnmarshalJSON accepts a string, a number or null.
func (t *Text) UnmarshalJSON(raw []byte) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	switch trimmed[0] {
	case '"':
		var value string
		if err := json.Unmarshal(trimmed, &value); err != nil {
			return err
		}
		*t = Text(value)
		return nil
	case 'n':
		if string(trimmed) != "null" {
			return fmt.Errorf("expected a string, a number or null, got %s", trimmed)
		}
		*t = ""
		return nil
	}
	var number json.Number
	if err := json.Unmarshal(trimmed, &number); err != nil {
		return fmt.Errorf("expected a string, a number or null, got %s", trimmed)
	}
	*t = Text(number.String())
	return nil
}

// String returns the recorded text.
func (t Text) String() string { return string(t) }

// Flag decodes a JSON boolean, a JSON integer or null.
//
// One writer records a yes/no fact as a boolean and another as a count; a third
// distinguishes "no process" from "exit 0" by writing a number or an explicit
// null. The field answers the same question either way, so the reader keeps
// whichever spelling it was given instead of refusing the row.
type Flag struct {
	set   bool
	text  string
	count int64
	isInt bool
}

// UnmarshalJSON accepts true, false, a number or null.
func (f *Flag) UnmarshalJSON(raw []byte) error {
	trimmed := strings.TrimSpace(string(raw))
	switch trimmed {
	case "":
		return nil
	case "null":
		f.set, f.text, f.isInt, f.count = false, "", false, 0
		return nil
	case "true", "false":
		f.set, f.text, f.isInt, f.count = true, trimmed, false, 0
		return nil
	}
	var number json.Number
	if err := json.Unmarshal(raw, &number); err != nil {
		return fmt.Errorf("expected a boolean, a number or null, got %s", trimmed)
	}
	f.set, f.text, f.isInt = true, number.String(), true
	if value, err := number.Int64(); err == nil {
		f.count = value
	}
	return nil
}

// MarshalJSON round-trips the spelling UnmarshalJSON accepted so Eland's MCP
// structuredContent uses the same JSON vocabulary as the writer rows.
func (f Flag) MarshalJSON() ([]byte, error) {
	if !f.set {
		return []byte("null"), nil
	}
	return []byte(f.text), nil
}

// Set reports whether the writer recorded the fact at all.
func (f Flag) Set() bool { return f.set }

// Count returns the recorded number, and whether the writer wrote one.
func (f Flag) Count() (int64, bool) { return f.count, f.isInt }

// String renders the recorded value, or "" when none was written.
func (f Flag) String() string { return f.text }

// Common is the identity every projection row carries: `v`, `issue`, `run`,
// `host`, `step`, `instance`, `agent` and a timestamp, plus `srcSeq` where the
// row projects a chained-journal entry.
//
// `@supervision` and `@pointer` rows carry none of these, which is why they do
// not embed this type.
type Common struct {
	V        int    `json:"v"`
	SrcSeq   uint64 `json:"srcSeq,omitempty"`
	TS       string `json:"ts,omitempty"`
	At       string `json:"at,omitempty"`
	Issue    Text   `json:"issue,omitempty"`
	Run      string `json:"run,omitempty"`
	Host     string `json:"host,omitempty"`
	Step     string `json:"step,omitempty"`
	Instance string `json:"instance,omitempty"`
	Agent    string `json:"agent,omitempty"`
}

// Timestamp returns the row's time in whichever spelling the writer used.
//
// `ts` is the contract's spelling and `at` is the one the gateway writes. Taking
// either is not an inference: both name the instant the row was written, and a
// reader that insisted on one would refuse half the leaves it is meant to read.
func (c Common) Timestamp() string {
	if c.TS != "" {
		return c.TS
	}
	return c.At
}

// Missing reports the first field a reader cannot work without, or "" when the
// row carries them all. Only a version and a timestamp are load-bearing: without
// them the row cannot be placed in time or checked against the schema it claims.
func (c Common) Missing() string {
	if c.V == 0 {
		return "v"
	}
	if c.Timestamp() == "" {
		return "ts"
	}
	return ""
}

// MissingIdentity reports the first attribution field the row omits, or "" when
// it carries them all.
//
// These are reported separately from Missing because, unlike a version and a
// timestamp, their absence does not stop the reader answering what it exists to
// answer — and because the writers do not yet publish all of them. A missing
// attribution is a statement about the leaf, not a defect that blocks a read.
func (c Common) MissingIdentity() string {
	for _, field := range []struct {
		name  string
		value string
	}{
		{"issue", c.Issue.String()},
		{"run", c.Run},
		{"host", c.Host},
		{"step", c.Step},
		{"instance", c.Instance},
		{"agent", c.Agent},
	} {
		if field.value == "" {
			return field.name
		}
	}
	return ""
}

// State is the `@liveness` state vocabulary. `thinking` and `tool_input` are
// both working states.
type State string

const (
	StateStarting  State = "starting"
	StateThinking  State = "thinking"
	StateToolInput State = "tool_input"
	StateToolRun   State = "tool_run"
	StateIdle      State = "idle"
	StateStopping  State = "stopping"
)

// Known reports whether s is a state this contract defines.
func (s State) Known() bool {
	switch s {
	case StateStarting, StateThinking, StateToolInput, StateToolRun, StateIdle, StateStopping:
		return true
	}
	return false
}

// Verdict is the writer's authoritative liveness conclusion. A reader renders
// it; it never recomputes one.
type Verdict string

const (
	VerdictWorking Verdict = "working"
	VerdictStalled Verdict = "stalled"
	VerdictDead    Verdict = "dead"

	// VerdictUnmeasured is NOT a writer's verdict. It is the reader's statement
	// that no `@liveness` row exists while the supervisor reports the instance
	// alive, so the question was never answered. Known excludes it deliberately:
	// a writer that emitted it would be inventing a conclusion, and DecodeLiveness
	// refuses such a row.
	VerdictUnmeasured Verdict = "unmeasured"

	// VerdictLeasePending is NOT a liveness verdict. It is the board status of a
	// route whose writer recorded a blocked lease acquisition: the route is
	// healthy and serialized behind another holder. Like SuspendedVerdict it is a
	// status the reader reports from a writer's row, not a value a @liveness row
	// may carry, so Known excludes it.
	VerdictLeasePending Verdict = "lease-pending"
)

// Known reports whether v is a verdict a WRITER may emit. An unrecognized
// verdict is refused rather than coerced: a reader that guesses at a new value
// reports a fiction.
func (v Verdict) Known() bool {
	switch v {
	case VerdictWorking, VerdictStalled, VerdictDead:
		return true
	}
	return false
}

// SinceStart is the five components of the progress counter P, plus the two
// counters a gateway adds beside them.
//
// The contract's five are the ones a refusal may cite. `progressSeq` and
// `frames` are the gateway's own counters and are carried for a reader that
// wants them; neither is a substitute for P.
type SinceStart struct {
	ReasoningChars int64  `json:"reasoningChars"`
	ContentChars   int64  `json:"contentChars"`
	ToolArgChars   int64  `json:"toolArgChars"`
	EndedToolCalls int64  `json:"endedToolCalls"`
	Turns          int64  `json:"turns"`
	ProgressSeq    uint64 `json:"progressSeq,omitempty"`
	Frames         int64  `json:"frames,omitempty"`
}

// Sum is the progress counter P itself.
func (s SinceStart) Sum() int64 {
	return s.ReasoningChars + s.ContentChars + s.ToolArgChars + s.EndedToolCalls + s.Turns
}

// Message is the shape of the message being generated, not a measurement.
type Message struct {
	Turns       int64            `json:"turns"`
	Bytes       int64            `json:"bytes"`
	PartsByType map[string]int64 `json:"partsByType"`
}

// String renders the shape in a stable order.
func (m Message) String() string {
	if m.Turns == 0 && m.Bytes == 0 && len(m.PartsByType) == 0 {
		return ""
	}
	out := fmt.Sprintf("turns=%d bytes=%d", m.Turns, m.Bytes)
	if len(m.PartsByType) > 0 {
		names := make([]string, 0, len(m.PartsByType))
		for name := range m.PartsByType {
			names = append(names, name)
		}
		sort.Strings(names)
		parts := make([]string, 0, len(names))
		for _, name := range names {
			parts = append(parts, fmt.Sprintf("%s=%d", name, m.PartsByType[name]))
		}
		out += " parts{" + strings.Join(parts, " ") + "}"
	}
	return out
}

// Model is the model identity, carried as provenance.
type Model struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
}

// Liveness is one `@liveness` row.
//
// Rows are written every ten seconds and immediately on any state change, so a
// row's own timestamp is not evidence of liveness on its own: `lastProgressAt`
// is the only instant a refusal may cite, and when the writer did not record it
// the refusal must say the instant is unknown rather than invent one.
type Liveness struct {
	Common
	PID            int        `json:"pid"`
	SessionID      string     `json:"sessionId"`
	State          State      `json:"state"`
	ProgressSeq    uint64     `json:"progressSeq,omitempty"`
	LastProgressAt string     `json:"lastProgressAt"`
	IdleMs         int64      `json:"idleMs"`
	SinceStart     SinceStart `json:"sinceStart"`
	CompletedTurns int64      `json:"completedTurns,omitempty"`
	EndedToolCalls *int64     `json:"endedToolCalls,omitempty"`
	Message        Message    `json:"message"`
	Model          Model      `json:"model"`
	LiveLink       *bool      `json:"liveLink,omitempty"`
	LogFailures    int64      `json:"logFailures"`
	Verdict        Verdict    `json:"verdict"`
}

// Progress returns P's components in one shape, taking each counter from
// whichever spelling the writer used.
//
// The contract puts `progressSeq`, `endedToolCalls` and `turns` at the top level
// of the row; the gateway puts `progressSeq` inside `sinceStart`, `turns` as
// `completedTurns`, and `endedToolCalls` at the top level. Both describe the same
// instance, so the reader states them once.
func (l Liveness) Progress() SinceStart {
	progress := l.SinceStart
	if progress.ProgressSeq == 0 {
		progress.ProgressSeq = l.ProgressSeq
	}
	if progress.Turns == 0 {
		progress.Turns = l.CompletedTurns
	}
	if progress.EndedToolCalls == 0 && l.EndedToolCalls != nil {
		progress.EndedToolCalls = *l.EndedToolCalls
	}
	return progress
}

// DecodeLiveness decodes one `@liveness` row.
func DecodeLiveness(raw []byte) (Liveness, error) {
	var row Liveness
	if err := strict(raw, &row); err != nil {
		return Liveness{}, fmt.Errorf("decode @liveness: %w", err)
	}
	return row, nil
}

// SessionKind is the `@session` row kind. A `stop` row ends the step regardless
// of any other read.
type SessionKind string

const (
	SessionReady SessionKind = "ready"
	SessionStop  SessionKind = "stop"
)

// Storage is the set of absolute paths a run publishes on its `@session` ready
// row. The references are what a reader prefers over deriving a path from
// `--storage-root`, because the writer recorded where it actually wrote.
//
// The fields are all strings and all optional at decode: an old ready row has no
// storage object at all, and a reader falls back to `--storage-root` or to the
// legacy collections rather than refusing the row.
type Storage struct {
	Root        string `json:"root,omitempty"`
	IssueDir    string `json:"issueDir,omitempty"`
	RunDir      string `json:"runDir,omitempty"`
	LogDir      string `json:"logDir,omitempty"`
	PlansDir    string `json:"plansDir,omitempty"`
	EvidenceDir string `json:"evidenceDir,omitempty"`
	StateDir    string `json:"stateDir,omitempty"`
}

// fields names the storage paths in the order verification reports them.
func (s Storage) fields() []struct {
	name  string
	value string
} {
	return []struct {
		name  string
		value string
	}{
		{"root", s.Root},
		{"issueDir", s.IssueDir},
		{"runDir", s.RunDir},
		{"logDir", s.LogDir},
		{"plansDir", s.PlansDir},
		{"evidenceDir", s.EvidenceDir},
		{"stateDir", s.StateDir},
	}
}

// Missing returns the first storage path the writer did not record, or "" when
// the object carries them all.
func (s Storage) Missing() string {
	for _, field := range s.fields() {
		if strings.TrimSpace(field.value) == "" {
			return field.name
		}
	}
	return ""
}

// Relative returns the first storage path that is not absolute, or "" when every
// recorded path is absolute. A relative path would be interpreted against the
// reader's working directory, which is exactly the silent divergence the
// storage root exists to remove.
func (s Storage) Relative() string {
	for _, field := range s.fields() {
		if strings.TrimSpace(field.value) == "" {
			continue
		}
		if !filepath.IsAbs(field.value) {
			return field.name
		}
	}
	return ""
}

// Session is one `@session` row: the `ready` shape, the `stop` shape, or the
// fields they share.
//
// The stop shape answers how the instance ended — its reason, exit code, wall
// time and whether its process tree was killed — and a reader that only reads
// `kind` throws away the answer.
type Session struct {
	Common
	Kind SessionKind `json:"kind"`

	// ready-row detail
	PID               int      `json:"pid,omitempty"`
	Leaf              string   `json:"leaf,omitempty"`
	Collections       []string `json:"collections,omitempty"`
	Covers            []string `json:"covers,omitempty"`
	LiveLink          *bool    `json:"liveLink,omitempty"`
	LiveKey           string   `json:"liveKey,omitempty"`
	InstructionDigest string   `json:"instructionDigest,omitempty"`
	EnvNames          []string `json:"envNames,omitempty"`
	SassabyRoot       string   `json:"sassabyRoot,omitempty"`
	Storage           *Storage `json:"storage,omitempty"`
	SessionID         string   `json:"sessionId,omitempty"`

	// stop-row detail
	Reason      string `json:"reason,omitempty"`
	ExitCode    int    `json:"exitCode,omitempty"`
	WallMs      int64  `json:"wallMs,omitempty"`
	TreeKilled  Flag   `json:"treeKilled,omitempty"`
	LogFailures int64  `json:"logFailures,omitempty"`
}

// issueMarker is what distinguishes a canonical issue reference from the other
// vocabulary one writer puts in `covers`.
const issueMarker = "#"

// CoveredIssues returns the `covers` entries that name an issue.
func (s Session) CoveredIssues() []string {
	var issues []string
	for _, entry := range s.Covers {
		if strings.Contains(entry, issueMarker) {
			issues = append(issues, entry)
		}
	}
	return issues
}

// CoveredCollections returns the collections the instance declares it writes.
//
// A writer names them in `collections`. An older writer put the same list in
// `covers`, which the contract uses for covered issues, so a row from that
// writer is read by the same rule that separates the two vocabularies.
func (s Session) CoveredCollections() []string {
	if len(s.Collections) > 0 {
		return s.Collections
	}
	var collections []string
	for _, entry := range s.Covers {
		if !strings.Contains(entry, issueMarker) {
			collections = append(collections, entry)
		}
	}
	return collections
}

// DecodeSession decodes one `@session` row.
func DecodeSession(raw []byte) (Session, error) {
	var row Session
	if err := strict(raw, &row); err != nil {
		return Session{}, fmt.Errorf("decode @session: %w", err)
	}
	return row, nil
}

// ToolPhase is the `@tools` phase. An `input` phase means a tool input is still
// being generated, which is work, not idleness.
type ToolPhase string

const (
	ToolStart ToolPhase = "start"
	ToolInput ToolPhase = "input"
	ToolEnd   ToolPhase = "end"
)

// Tools is one `@tools` row.
//
// The row states what the tool call is doing and, at its end, what it produced.
// `phase:"input"` with a growing `inputCharsSoFar` is work, not idleness — which
// is the whole reason the collection exists.
type Tools struct {
	Common
	CallID string    `json:"callId"`
	Tool   string    `json:"tool,omitempty"`
	Phase  ToolPhase `json:"phase"`

	InputBytes  int64  `json:"inputBytes,omitempty"`
	InputSHA256 string `json:"inputSha256,omitempty"`
	Summary     string `json:"summary,omitempty"`

	InputCharsSoFar int64  `json:"inputCharsSoFar,omitempty"`
	ElapsedMs       int64  `json:"elapsedMs,omitempty"`
	Source          string `json:"source,omitempty"`

	Status      string          `json:"status,omitempty"`
	DurationMs  int64           `json:"durationMs,omitempty"`
	OutputBytes int64           `json:"outputBytes,omitempty"`
	Truncated   *bool           `json:"truncated,omitempty"`
	ExitCode    json.RawMessage `json:"exitCode,omitempty"`
}

// ExitText renders the recorded exit code, or "" when none was written.
//
// The writer distinguishes "no process" from "exit 0" by writing null or a
// number, so the reader passes on which it was rather than collapsing both to
// zero.
func (t Tools) ExitText() string {
	raw := strings.TrimSpace(string(t.ExitCode))
	if raw == "" || raw == "null" {
		return ""
	}
	return raw
}

// DecodeTools decodes one `@tools` row.
func DecodeTools(raw []byte) (Tools, error) {
	var row Tools
	if err := strict(raw, &row); err != nil {
		return Tools{}, fmt.Errorf("decode @tools: %w", err)
	}
	return row, nil
}

// Summary is one `@summary` row. It carries both spellings the writers use: the
// contract's totals and the gateway's per-turn record. Token keys are carried
// uninterpreted, because the contract names `tokens.*` without fixing the
// members.
type Summary struct {
	Common
	Turn          int64       `json:"turn,omitempty"`
	ReqID         string      `json:"reqId,omitempty"`
	Chars         Counts      `json:"chars"`
	Turns         int64       `json:"turns,omitempty"`
	ModelCalls    int64       `json:"modelCalls,omitempty"`
	ToolCalls     int64       `json:"toolCalls,omitempty"`
	LongestTurnMs int64       `json:"longestTurnMs,omitempty"`
	LongestGapMs  int64       `json:"longestGapMs,omitempty"`
	Verdict       Verdict     `json:"verdict,omitempty"`
	Tokens        TokenCounts `json:"tokens"`
}

// TokenCounts are the provider's cumulative token counts, keyed by kind.
//
// The store may hold a redaction placeholder where the counts were. The row is
// still readable in every other member, and calling it unreadable because one
// field was withheld would throw away a record that is intact: the reader shows
// the placeholder and says nothing about counts it cannot see.
type TokenCounts struct {
	Counts map[string]int64
	// Marker is the placeholder that replaced the counts, when they were withheld.
	Marker string
}

// UnmarshalJSON accepts the object the writer records or the string the store
// leaves in its place.
func (t *TokenCounts) UnmarshalJSON(raw []byte) error {
	text := strings.TrimSpace(string(raw))
	switch {
	case text == "" || text == "null":
		return nil
	case strings.HasPrefix(text, `"`):
		return json.Unmarshal(raw, &t.Marker)
	default:
		return json.Unmarshal(raw, &t.Counts)
	}
}

// MarshalJSON round-trips TokenCounts as the object or redaction string that
// UnmarshalJSON accepts.
func (t TokenCounts) MarshalJSON() ([]byte, error) {
	if t.Marker != "" {
		return json.Marshal(t.Marker)
	}
	if t.Counts == nil {
		return []byte("null"), nil
	}
	return json.Marshal(t.Counts)
}

// DecodeSummary decodes one `@summary` row.
func DecodeSummary(raw []byte) (Summary, error) {
	var row Summary
	if err := strict(raw, &row); err != nil {
		return Summary{}, fmt.Errorf("decode @summary: %w", err)
	}
	return row, nil
}

// Supervision is one `@supervision` row: what the process table says, written by
// the supervisor on its own timer.
//
// It carries none of the common identity fields, so it cannot be attributed to
// an instance by itself — it is read from the leaf it sits in. Its counters are
// the independent witness a reader uses when the instance's own record is
// silent, so they are carried rather than dropped.
type Supervision struct {
	V                int    `json:"v"`
	TS               string `json:"ts"`
	Issue            string `json:"issue,omitempty"`
	Run              string `json:"run,omitempty"`
	Host             string `json:"host,omitempty"`
	Agent            string `json:"agent"`
	Step             string `json:"step"`
	Instance         string `json:"instance"`
	PID              int    `json:"pid"`
	Alive            *bool  `json:"alive"`
	RSSBytes         int64  `json:"rssBytes,omitempty"`
	CPUTicks         int64  `json:"cpuTicks,omitempty"`
	LastJournalSeq   int64  `json:"lastJournalSeq,omitempty"`
	LastJournalAgeMs int64  `json:"lastJournalAgeMs,omitempty"`
	OpenFiles        int    `json:"openFiles,omitempty"`
}

// clockTicksPerSecond is USER_HZ: the unit of /proc/<pid>/stat's utime and stime,
// which is what @supervision.cpuTicks sums. Linux fixes it at 100 for the
// userspace ABI, independently of the kernel's internal HZ.
const clockTicksPerSecond = 100

// Mebibytes renders a byte count for a one-line field, in the unit both panes
// show. An absent reading is a dash, not a zero the supervisor never took.
func Mebibytes(bytes int64) string {
	if bytes <= 0 {
		return "-"
	}
	return fmt.Sprintf("%.1fMiB", float64(bytes)/(1<<20))
}

// CPUTime renders a tick count as elapsed CPU time in seconds.
//
// It reports milliseconds because that is the precision the reading carries: one
// tick is ten milliseconds, so a coarser figure would throw away resolution and a
// finer one would invent it. An absent reading is a dash, not zero — the row omits
// the field when the supervisor could not read it.
func CPUTime(ticks int64) string {
	if ticks <= 0 {
		return "-"
	}
	return fmt.Sprintf("%.3fs", float64(ticks)/clockTicksPerSecond)
}

// DecodeSupervision decodes one `@supervision` row.
func DecodeSupervision(raw []byte) (Supervision, error) {
	var row Supervision
	if err := strict(raw, &row); err != nil {
		return Supervision{}, fmt.Errorf("decode @supervision: %w", err)
	}
	if row.Alive == nil {
		return Supervision{}, fmt.Errorf("decode @supervision: alive is absent")
	}
	return row, nil
}

// Pointer is one `@pointer` row: a covered issue pointing at the umbrella's
// leaf. It carries none of the common identity fields.
type Pointer struct {
	V        int    `json:"v"`
	Issue    string `json:"issue"`
	Umbrella string `json:"umbrella"`
	Leaf     string `json:"leaf"`
}

// DecodePointer decodes one `@pointer` row.
func DecodePointer(raw []byte) (Pointer, error) {
	var row Pointer
	if err := strict(raw, &row); err != nil {
		return Pointer{}, fmt.Errorf("decode @pointer: %w", err)
	}
	if row.Leaf == "" {
		return Pointer{}, fmt.Errorf("decode @pointer: leaf is absent")
	}
	return row, nil
}

// IndexAgent is one `_index/@agents` row: an instance, and the leaf it wrote.
type IndexAgent struct {
	V        int    `json:"v"`
	Run      string `json:"run"`
	Agent    string `json:"agent"`
	Role     string `json:"role"`
	Step     string `json:"step"`
	Instance string `json:"instance"`
	Leaf     string `json:"leaf"`
	Host     string `json:"host"`
	TS       string `json:"ts"`
}

// DecodeIndexAgent decodes one `_index/@agents` row.
func DecodeIndexAgent(raw []byte) (IndexAgent, error) {
	var row IndexAgent
	if err := strict(raw, &row); err != nil {
		return IndexAgent{}, fmt.Errorf("decode _index/@agents: %w", err)
	}
	return row, nil
}

// IndexRun is one `_index/@runs` row: a run, and the leaves it touched.
type IndexRun struct {
	V      int      `json:"v"`
	Run    string   `json:"run"`
	Leaves []string `json:"leaves"`
	Host   string   `json:"host"`
	TS     string   `json:"ts"`
}

// DecodeIndexRun decodes one `_index/@runs` row.
func DecodeIndexRun(raw []byte) (IndexRun, error) {
	var row IndexRun
	if err := strict(raw, &row); err != nil {
		return IndexRun{}, fmt.Errorf("decode _index/@runs: %w", err)
	}
	return row, nil
}

// strict decodes one JSON object and refuses anything it cannot use: a value
// that is not an object, or trailing content after it.
func strict(raw []byte, target any) error {
	return decodeStrict(raw, target, false)
}

// strictFields decodes a versioned row whose schema is closed: an unknown field
// is refused rather than ignored, so a producer that adds a field without
// bumping the version is caught at the read boundary.
func strictFields(raw []byte, target any) error {
	return decodeStrict(raw, target, true)
}

func decodeStrict(raw []byte, target any, closed bool) error {
	if len(raw) == 0 {
		return fmt.Errorf("empty row")
	}
	if raw[0] != '{' {
		return fmt.Errorf("row is not a JSON object")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if closed {
		decoder.DisallowUnknownFields()
	}
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if decoder.More() {
		return fmt.Errorf("trailing content after the row")
	}
	return nil
}
