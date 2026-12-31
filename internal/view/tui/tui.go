// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package tui renders the interactive view of a registry.
//
// The layout is the fleet board's, deliberately: a fixed nine-row header band
// that never scrolls and is never used for body rows, split at the pane divider.
// Rows 2-4 carry CPU, Memory and Swap on the left and the three filesystem
// gauges on the right; row 5 carries the process history beside the disk gauge;
// row 6 the load history beside a blank; row 7 the byte-rate band and the live
// tally; row 8 the Workflows/Escalations tab layer; row 9 the pane headings
// beside SELECTED DETAILS and SELECTION DETAILS. The last row is the control
// legend. Host metrics are host-local, so they stay
// live when the registry is stale or unreadable.
//
// The body has three columns: one line per live instance on the left, that
// instance's whole record over one collection of its log in the centre, and the
// details of the centre selection on the right. A job is one line and is never
// expanded: the record pane already carries every producer's record for the
// selected job, so there is no second level to open. When the records pane holds
// the cursor the details describe the selected record line; when the log holds
// it they show the complete selected log line and, for a tool call, the raw
// journal entry the telemetry measured but does not carry. Tab reaches that
// column too; it has its own visible cursor, scrolls to keep it in view with the
// arrow and page keys, and draws a scrollbar when its text is taller than the
// body. `e` replaces the body with the questions view: the live rows' current
// escalations, questions and decisions, the full question history below them
// (every record the storage tree holds, newest first), and the selected row's
// full text. Nothing here is decorated with data it did not read.
package tui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/ayode-institute/eland/internal/view/render"
	"github.com/ayode-institute/eland/internal/view/textwidth"
)

const (
	// MinimumWidth is the narrowest screen this view renders. At this width the
	// job list keeps its 70-column floor and the centre and details columns share
	// what is left.
	MinimumWidth = 143
	// MinimumHeight keeps enough body rows below the fixed header band.
	MinimumHeight = 14
	// WidthNotice is the exact message shown when the screen is too narrow.
	WidthNotice = "Unable to render with screen width < 143 characters"
	// HeaderBandRows is the fixed height of the header band: rows 1-9.
	HeaderBandRows = 9

	// WarnPercent and AlertPercent are the ONE definition of the shared
	// percentage-gauge thresholds: green below 80, yellow from 80 to below 90,
	// and red from 90.
	WarnPercent  = 80.0
	AlertPercent = 90.0

	verdictWidth = 17
	idleWidth    = 7
	stepWidth    = 13
	// The measured-use columns sit between STATE and KEY. They are right aligned
	// and narrow enough that the instance key keeps its discriminator.
	ttokWidth = 6
	toolWidth = 5
	costWidth = 8
	// AGENTS and WALL follow COST when the pane can fit them without collapsing
	// the key; the 160-column review frame keeps the six-column layout.
	agentsWidth = 6
	wallWidth   = 9
	keyFloor    = 10

	minJobsWidth = 74
)

const (
	resetStyle  = "\x1b[0m"
	greenStyle  = "\x1b[32m"
	yellowStyle = "\x1b[33m"
	redStyle    = "\x1b[31m"
	cyanStyle   = "\x1b[36m"
	boldStyle   = "\x1b[1m"
	// selectStyle is the cursor: black on a white background, so the focused
	// line is unmistakable in a colour terminal.
	selectStyle = "\x1b[30;47m"
	// selectionStyle is the stable selection mark (the brackets): bright white
	// text, readable while the cursor is in another pane.
	selectionStyle = "\x1b[97m"
	// followStyle is the cursor of a pane that follows its newest line: black on
	// a bright-yellow background instead of the white one. A following pane moves
	// on its own, so it must not look like a pane that will stay where it is.
	followStyle = "\x1b[30;103m"
	// adverseStyle marks a circumstance that needs the reader: a stop, a block,
	// a finding that keeps coming back. It is a colour, so --no-color drops it
	// and the words carry the meaning alone.
	adverseStyle = "\x1b[31m"
	// alertStyle is bright white on a red background for the counters that
	// require a human (escalations and decisions). It is an SGR attribute, so
	// --no-color drops it and the words carry the meaning alone.
	alertStyle = "\x1b[97;41m"
	// alertCursorStyle reverses alertStyle (red on bright white) when the job
	// list cursor sits on a human-action row, so the cursor stays visible inside
	// the alert highlight.
	alertCursorStyle = "\x1b[31;107m"
	// titleBarStyle is black on cyan: the pane title bar is one bar with one
	// colour, not two cells that happen to be inverted.
	titleBarStyle = "\x1b[30;46m"
)

// unavailableText is the single placeholder for a gauge with no value. It is
// deliberately distinct from a zero reading.
const unavailableText = "Unavailable"

// noRowsText is what the log pane says when the chosen collection has no rows. It
// is not a placeholder for a read: a read leaves the previous rows alone.
const noRowsText = "(no rows)"

// Focus values name the pane holding the cursor. FocusJobs is the left pane:
// the one-line-per-job list.
const (
	FocusJobs = iota
	FocusDetails
	FocusLogs
	FocusSelection
	FocusTabs
	FocusQuestionList
	FocusQuestionHistory
	FocusQuestionDetail
)

// SelectedLog is the collection the log pane is showing.
func (m *Model) SelectedLog() string { return m.LogName }

// logNameIndex is where the chosen log sits in the leaf's collections, or -1 when
// this leaf does not publish it.
// logTopDown reports whether the chosen log is a report read in file order
// rather than a history read newest first. Markdown is the report form.
func (m *Model) logTopDown() bool {
	return strings.HasSuffix(m.LogName, ".md")
}

func (m *Model) logNameIndex() int {
	for index, name := range m.LogNames {
		if name == m.LogName {
			return index
		}
	}
	return -1
}

// adoptLogNames records the collections the leaf publishes and keeps the chosen
// log when this leaf has it. It reports whether the log being shown changed, which
// is true only when the reader's choice was not available here.
func (m *Model) adoptLogNames(names []string) bool {
	m.LogNames = names
	if strings.HasPrefix(m.LogName, "history/") && m.hasHistoryLog(m.LogName) {
		return false
	}
	// An MCP node is a name this reader builds from a history row, not a
	// collection the leaf publishes: it stays chosen while the leaf is the one
	// that row belongs to, and another leaf's node is not this leaf's log.
	if strings.HasPrefix(m.LogName, "mcp/") {
		instance := strings.SplitN(strings.TrimPrefix(m.LogName, "mcp/"), "/", 2)[0]
		if m.hasHistoryLog("history/"+instance+".log") || m.hasHistoryLog("history/"+instance+".md") {
			return false
		}
	}
	if m.logNameIndex() >= 0 {
		return false
	}
	m.LogName = ""
	if len(names) > 0 {
		m.LogName = names[0]
	}
	return true
}

// ensureLogChoice makes the strip's cursor visible when the records pane takes
// focus. A history row can choose a history/<instance>.log, which is not a strip
// entry; the strip then has no chosen name and the cursor looks invisible. The
// pane lands on the first collection instead, which is an actual log.
func (m *Model) ensureLogChoice() {
	if m.Focus != FocusDetails || len(m.LogNames) == 0 || m.logNameIndex() >= 0 {
		return
	}
	m.LogName = m.LogNames[0]
	m.LogCursor, m.LogOffset = 0, 0
}

// hasHistoryLog reports whether this record publishes the named history log.
func (m *Model) hasHistoryLog(name string) bool {
	for _, candidate := range m.Records.HistoryLogs {
		if candidate == name {
			return true
		}
	}
	return false
}

// moveLogChoice moves the chosen log along the leaf's collections.
//
// The choice is a name, not a position: it is the name that travels with the
// reader from job to job, and the position is only where that name happens to sit
// in this leaf's list.
func (m *Model) moveLogChoice(delta int) {
	names := m.LogNames
	if len(names) == 0 {
		return
	}
	at := m.logNameIndex()
	if at < 0 {
		at = 0
	} else {
		at += delta
	}
	if at < 0 {
		at = 0
	}
	if at >= len(names) {
		at = len(names) - 1
	}
	m.LogName = names[at]
	m.LogCursor, m.LogOffset = 0, 0
}

// Question is the presentation row `oribi questions` and the interactive
// question list share. Every field is a writer record; an absent field is
// absent, never inferred.
type Question = render.Question

// Record is one job's record: every producer's lines, gateway status first.
//
// The producers are not separate views: the record of a job already contains
// what Hartebeest (the issue and route), Klipspringer (the session and process)
// and Blesbok (the gateway status) recorded, so the pane that shows a job shows
// all of it.
type Record struct {
	Whole []string
	// Collections are the leaf's collections, which the log pane's selector lists.
	Collections []string
	// RoleDescriptions is each role's recorded purpose, keyed by role name, read
	// from the agents configuration the run recorded. It is reference text for the
	// description column: absent when the run recorded no configuration, or the
	// configuration carries no purpose for that role.
	RoleDescriptions map[string]string
	// Suspension is why a route is suspended: the recorded reason, the elapsed
	// time, the question and finding and any lease or dependency attributes. It
	// belongs to the job, so the pane shows it whichever line is selected. Empty
	// for a route that is not suspended.
	Suspension string
	// Workflow is the writer-read version-2 workflow record and its attributes.
	// It is reference text for the selection pane, not a liveness verdict.
	Workflow []string
	// HistoryLogs are the per-instance logs the history rows can select, named
	// history/<instance>.log, or history/<instance>.md for an archivist report.
	// They are not strip entries: a history row chooses one, and the log pane's
	// title names it.
	HistoryLogs []string
	// History is the instance identity behind each displayed history row. The
	// row no longer repeats the instance; the log pane's title does.
	History []HistoryEntry
}

// HistoryEntry is one row of the instance-history table. The row no longer
// repeats the instance name — the log pane already shows it — but the reader
// still needs the instance to select that row's log.
type HistoryEntry struct {
	Step     string
	Agent    string
	Instance string
}

// HistoryStat is one past instance's measured metrics. Cost is absent when no
// store recorded one; token counts come from the raw gateway journal and tool
// calls from the run telemetry.
type HistoryStat struct {
	Start           time.Time
	End             time.Time
	Running         bool
	Wall            time.Duration
	CostUSD         *float64
	CostEstimated   bool
	InputTokens     int64
	CachedTokens    int64
	OutputTokens    int64
	ReasoningTokens int64
	ToolCalls       int
	Err             string
}

// Row is one live instance: the one line the board shows for it.
type Row struct {
	Key         string
	Issue       string
	Title       string
	Description string
	Verdict     string
	Workflow    string
	// Kind is the queue row's kind (author, route, run), and QueueStatus its
	// admission status. StateKind is the workflow state's kind.
	Kind        string
	QueueStatus string
	StateKind   string
	// WorkflowStatus is the version-2 execution status: running, suspended,
	// terminal or queued. Empty means the writer recorded no workflow.
	WorkflowStatus string
	// SuspensionReason is the recorded suspension reason when the route is
	// suspended (question, failure, lease, decision, dependency, completion).
	SuspensionReason string
	// ControlState is the newest Sassaby @control state for this instance:
	// running, pause-requested, pause-effective or resume-requested.
	ControlState string
	// Outcome is the terminal outcome when the status is terminal. It is empty
	// for a running or suspended route.
	Outcome string
	Idle    string
	// Step is the step the job's newest instance served: the liveness row's
	// step, or the supervisor's when the liveness row recorded none. It is the
	// same first field the record's history row shows.
	Step string
	// Instance is the current agent instance of the job, so the history block
	// can tell whether a selected history row is the one still running.
	Instance string
	// Usage is what every agent log in the job measured, summed. Nil means the
	// leaf or its journals could not be read, which is not the same as zero use.
	Usage *JobUsage
	// Escalation is the human escalation the row is suspended on, when one is
	// recorded and answerable. Nil for every other row.
	Escalation *Escalation
	// RouteProgress is one status per unique agent on the accepted route, in
	// canonical delivery order: current-running, current-not-running, visited or
	// future. RouteProgressCounts is the number of times each corresponding step
	// executed in the current run. RouteProgressAgents names each corresponding
	// owning agent in the same order.
	RouteProgress       []string
	RouteProgressCounts []int
	RouteProgressAgents []string
}

// Completed reports whether the row is a terminal route — the board's closed
// group. Terminality comes from the workflow status, so every terminal outcome
// is completed, including an authorised non-delivery such as not-reproducible.
func (r Row) Completed() bool {
	return r.WorkflowStatus == "terminal"
}

// CompletedLink names the terminal index link that records this completed row:
// _succeeded for delivered, _closed for an authorised non-delivery outcome.
func (r Row) CompletedLink() string {
	if !r.Completed() {
		return ""
	}
	if r.Outcome == "delivered" {
		return "_succeeded"
	}
	return "_closed"
}

// Escalation is one recorded question waiting for a human answer. It carries
// the queue ticket and correlation Eland needs; the record itself stays in the
// step directory and is never rewritten here.
type Escalation struct {
	Ticket        uint64
	CorrelationID string
	Owner         string
	Question      string
	Reason        string
	Reference     string
}

// AnswerRequest is the one-line answer the interactive view submits.
type AnswerRequest struct {
	Ticket        uint64
	CorrelationID string
	Question      string
	Answer        string
}

// AnswerPrompt is an open one-line answer editor. While it is set every key is
// text, Enter submits, and Escape cancels.
type AnswerPrompt struct {
	Ticket        uint64
	CorrelationID string
	Question      string
	Text          string
}

// DecisionRequest is one operator action on a bare decision suspension. The
// runner forwards it to Eland, which validates authority and performs the
// writer transition.
type DecisionRequest struct {
	Question     Question
	Ticket       uint64
	Issue        string
	Action       string
	AuthorizedBy string
	Reason       string
	Outcome      string
	Instructions string
}

// DecisionActions is the open action menu for one decision row. Mode is
// "actions" or "outcomes".
type DecisionActions struct {
	Question Question
	Mode     string
	Selected int
}

// DecisionPrompt is the open text prompt for a decision action.
type DecisionPrompt struct {
	Question     Question
	Action       string
	Outcome      string
	Stage        string
	Reason       string
	Text         string
	AuthorizedBy string
}

// JobUsage is the measured use of every agent log in a job, summed. TotalTokens
// is input plus output; cached is part of input and reasoning is reported beside
// output, so neither is added again. CostUSD is nil when any instance with
// measured usage has no charge, because a partial total is not a total, and
// CostEstimated marks a total where at least one instance had to be priced from
// the catalog instead of the provider's own reported cost.
type JobUsage struct {
	TotalTokens int64
	ToolCalls   int
	// Agents is the number of history rows (agent instances) the job has, and
	// Wall their elapsed time summed to WallAt. Running says the newest
	// instance contributed live elapsed time, so the display adds the time
	// since WallAt on every frame.
	Agents        int
	Wall          time.Duration
	WallAt        time.Time
	Running       bool
	CostUSD       *float64
	CostEstimated bool
}

// AnalysisLine is one line of the progress analysis. Adverse marks a
// circumstance that needs the reader — a stop, a block, a repeated finding — so
// the pane can say so in colour as well as in words.
type AnalysisLine struct {
	Text    string
	Adverse bool
}

// Model is the whole view state. It is a value the caller owns and the renderer
// reads; it holds no terminal handle and no clock.
type Model struct {
	// Root is the registry the rows were read from.
	Root string
	// ReadAt is when the rows were read. Zero means no read has completed.
	ReadAt time.Time
	// RecordAt is when the pane's records were read. The pane changes on its own
	// cycle — a record lands whenever it lands — so its change marks are recomputed
	// on this, not on ReadAt.
	RecordAt time.Time
	// Err is the last read failure. A failure marks the view stale; it never
	// empties it, because an unreadable registry is not an empty fleet.
	Err string
	// Rows are the live instances.
	Rows []Row
	// Questions are the escalations, questions and responses the live rows and
	// their current runs record. QuestionsOpen draws the full-body list instead of
	// the board, and QuestionSelected/QuestionOffset are its cursor and window.
	Questions        []Question
	QuestionsOpen    bool
	QuestionSelected int
	QuestionOffset   int
	questionListRows int
	// QuestionHistory is every escalation, question and response the storage tree
	// records, newest first. It is a separate pane below the current list: its
	// cursor and window are independent, and QuestionHistoryFocus says which of
	// the two lists the detail block follows.
	QuestionHistory         []Question
	QuestionHistorySelected int
	QuestionHistoryOffset   int
	QuestionHistoryFocus    bool
	questionHistoryRows     int
	questionHistoryIssue    string
	QuestionNotice          string
	// QuestionDetailCursor and QuestionDetailOffset are the cursor and window of
	// the Escalations detail pane. questionDetailRows and questionDetailCount
	// remember the last frame's window and line count so the keys can move the
	// cursor before the next frame is drawn.
	QuestionDetailCursor  int
	QuestionDetailOffset  int
	questionDetailRows    int
	questionDetailCount   int
	questionDetailKey     string
	questionDetailOptions bool
	// Assistant is the open AI Assistant conversation, and AssistantPort owns
	// the process behind it. Nil AssistantPort means the config does not enable
	// the assistant.
	Assistant     *AssistantView
	AssistantPort AssistantPort
	// RecordPending reports that a read for the selected job is outstanding, so the
	// pane may be showing its previous answer.
	RecordPending bool
	// RecordKey names the job the pane's lines belong to, which may not be the
	// selected one while a read is outstanding.
	RecordKey string
	// Records are the selected job's records, one per producer. They are loaded for
	// the selection only, never for every row: the pane shows one job, and reading
	// every leaf to fill the rest is work no one sees.
	Records Record
	// Analyse produces the deterministic progress analysis for one job. The caller
	// holds the registry leaf; the board reads only what it is given.
	Analyse func(key string) []AnalysisLine
	// GraphFor produces the selected job's route graphic at the right column's
	// width and redraw instant: an owning-agent diagram read from the run's
	// accepted route and state history. It is shown in the right column instead
	// of the progress text when Graphic is set, while the job list holds the
	// cursor. The instant lets an active visit's wall time tick on each redraw.
	GraphFor func(key string, width int, now time.Time) []AnalysisLine
	// Graphic selects the route graphic rather than the progress text for the
	// job list's right column. It is changed with t)ext and g)raphic.
	Graphic bool
	// MCPFor names the MCP servers a step declared, given the job and the step id
	// a history row records. The caller reads the run's route; the board only
	// renders it.
	MCPFor func(key, step string) []string
	// Remove unlinks one issue's terminal index entry. The caller owns the
	// registry and performs the mutation; the board only asks after a y/n
	// confirmation.
	Remove func(link, key string) error
	// RemovePrompt names the completed issue awaiting a y/n confirmation, and
	// RemoveLink names its terminal index (_succeeded or _closed). RemovePrompt
	// is empty when no prompt is open, and while it is set every other key
	// except quit and the confirmation is ignored.
	RemovePrompt string
	RemoveLink   string
	// RemoveNotice is the outcome of the last removal, shown until the next key.
	RemoveNotice string
	// RemoveRequested is set after a successful removal so the runner re-reads
	// the registry and the removed row leaves the board.
	RemoveRequested bool
	// Answer submits a human answer to Eland's queue. The board never writes the
	// decision file or the ticket itself; the queue owns that transition.
	Answer func(AnswerRequest) (string, error)
	// AnswerPrompt is the open one-line editor, and AnswerNotice is the outcome
	// of the last submission, shown until the next key.
	AnswerPrompt *AnswerPrompt
	AnswerNotice string
	// AnswerRequested is set after a submission so the runner re-reads the
	// registry and the resumed ticket's new status appears.
	AnswerRequested bool
	// pendingAnswer is the request an Enter captured. The runner takes it and
	// performs the call off the event loop, so a slow Eland never freezes the
	// board.
	pendingAnswer *AnswerRequest
	// Decide submits an action on a bare decision suspension to Eland. Actor is
	// the default human:<identity> authority shown in the decision prompt.
	Decide            func(DecisionRequest) (string, error)
	Actor             string
	DecisionActions   *DecisionActions
	DecisionPrompt    *DecisionPrompt
	DecisionNotice    string
	DecisionRequested bool
	pendingDecision   *DecisionRequest
	// Control submits a pause or resume action for the selected Workflows job to
	// Eland; Eland owns target resolution and the control transition.
	Control          func(ControlRequest) (string, error)
	ControlNotice    string
	ControlRequested bool
	pendingControl   *ControlRequest
	// analysis is the analysis on screen, analysisKey the job it describes and
	// analysisAt the read it was computed from. It is recomputed when the cursor
	// lands on a job and the records have been read again, so it is never a
	// stale reading shown against another job.
	analysis    []AnalysisLine
	analysisKey string
	analysisAt  time.Time
	// graph is the route graphic on screen, graphKey the job it describes and
	// graphAt the read it was computed from, so it is never a stale diagram shown
	// against another job.
	graph      []AnalysisLine
	graphKey   string
	graphAt    time.Time
	graphNow   time.Time
	graphWidth int
	// HistoryStat is the selected history instance's metrics, and
	// HistoryStatInstance is the instance it describes. Pending is set while a
	// read is in flight. The block is shown only when the selected row matches.
	HistoryStat         *HistoryStat
	HistoryStatInstance string
	HistoryStatPending  bool
	// Selected is the index of the highlighted row.
	Selected int
	// ListOffset and DetailOffset are the scroll positions of the job list and
	// records panes. SelectionOffset is the first line shown in the selection
	// details pane, and SelectionCursor the line its cursor is on.
	ListOffset      int
	DetailOffset    int
	SelectionOffset int
	SelectionCursor int
	// selectionText is the selection details column as last drawn, stripped of
	// its styling, and selectionTextFor the centre selection it described. A read
	// that leaves the centre selection alone still changes the text under the
	// cursor, so the column is anchored on its own lines while the identity holds.
	selectionText    []string
	selectionTextFor string
	// HistoryMCP is the node the cursor's history row exposes: 0 is the instance
	// itself, 1..n the MCP servers the row names. historyMCPFor remembers whose
	// row the index belongs to, so a move to another row starts at the instance.
	HistoryMCP    int
	historyMCPFor string

	// DetailCursor is the line of the details pane the cursor is on. Exactly one
	// pane shows a cursor, and it is the one with focus.
	DetailCursor int
	// FollowLogs and FollowDetails follow the newest line of their pane. The mode
	// moves the cursor only while the cursor is already on the newest line, and a
	// move off that line clears it, so a reader who scrolls back is never dragged
	// forward again.
	FollowLogs    bool
	FollowDetails bool
	// detailAnchor and detailAnchorLabel name the records line the cursor was on
	// when a read replaced the record, and followDetailNewest asks for the newest
	// line instead. The wrapped rows are rebuilt on every frame, so the anchor is
	// the source line rather than a row index, and Render resolves it once the new
	// wrapping is known.
	detailAnchor       string
	detailAnchorLabel  string
	followDetailNewest bool
	// paneRows is how many body rows the last frame had, so a cursor move can keep
	// itself visible without a render.
	paneRows int
	// detailLines is how many wrapped record lines the last frame had. The cursor
	// and the page keys live in that coordinate, not in source lines: one record
	// line can wrap to several rows. selectionRows and selectionLines do the same
	// for the selection details column, which has no line cursor.
	detailLines    int
	selectionRows  int
	selectionLines int
	// details is the wrapped record the last frame drew. A selection change
	// resolves the line's source through it, so a history row can name the
	// instance whose log the pane should read without re-reading the leaf.
	details []wrappedLine
	// Focus is the pane holding the cursor: the job list, the records, the log,
	// or the selection details.
	Focus int
	// LogNames are the collections the selected leaf has, which the records
	// strip row lists. LogName is the chosen one, held by name so moving
	// through the job list does not change which log is being read.
	LogNames []string
	LogName  string
	// DetailLogs names the centre selection the details column follows: true
	// for the log pane, false for the records pane. It survives focus moving to
	// the job list, so the details keep describing the last centre selection.
	DetailLogs bool
	// Journal is the raw journal entry for the selected tool call. JournalFor
	// names the call it belongs to and JournalPhase the phase it was read for,
	// so a late read is not shown against another line and a call that finishes
	// is read again; JournalPending is true while that read is in flight.
	Journal        []string
	JournalFor     string
	JournalPhase   string
	JournalPending bool
	// Log is the chosen collection's rows, oldest first; the pane draws it newest
	// first. LogCursor is the line the cursor is on and LogOffset the first line
	// the pane shows, both counted back from the newest row, so selecting and
	// scrolling share one coordinate.
	Log        []string
	LogCursor  int
	LogOffset  int
	LogPending bool
	// logBody is how many log lines the last frame showed, so a cursor move can
	// keep itself visible without a render.
	logBody int
	// entries is the one line per job from the last frame, so a key acts on
	// exactly what is on screen.
	entries []entry
}

// entry is one visible line of the board: one per job.
type entry struct {
	// key is the live instance the line belongs to; it is also what a change is
	// measured against, so a mark survives a cursor move or a rebuild.
	key string
	// text is the line's columns, without the leading status letter.
	text string
	// status is the ST cell: q, r, x, h, sq/sf/sl/sd/se/s, t or ?.
	status string
	// tone is the colour of the status cell.
	tone string
	// divider marks the horizontal line between the live/active rows and the
	// completed group at the bottom of the pane. It is not selectable.
	divider bool
	// summary marks a group subtotal line (open or closed below the divider).
	// It is not selectable.
	summary bool
}

// selectable reports whether the cursor may land on the entry.
func (e entry) selectable() bool { return !e.divider && !e.summary }

// statusWidth is the leading status column: the ST letter, a space, and the pad that
// keeps the ST heading from running into WORKFLOW. Every body line carries it, so
// the columns beneath the heading stay aligned.
const statusWidth = 4

// flatten turns the rows into the visible lines. A job is one line: there is
// nothing below it to open, because its record pane carries every producer.
// Completed terminal rows sit below a horizontal divider when both groups
// exist; the divider and the two group subtotal lines are not jobs and the
// cursor skips them.
func (m *Model) flatten(left int, now time.Time) []entry {
	if len(m.Rows) == 0 {
		return nil
	}
	openRows, closedRows := []Row{}, []Row{}
	for _, row := range m.Rows {
		if row.Completed() {
			closedRows = append(closedRows, row)
		} else {
			openRows = append(openRows, row)
		}
	}
	out := make([]entry, 0, len(m.Rows)+3)
	appendRows := func(rows []Row) {
		for _, row := range rows {
			status, tone := workflowLetter(row)
			out = append(out, entry{key: row.Key, status: status, tone: tone,
				text: columns(row, left-statusWidth, now)})
		}
	}
	appendRows(openRows)
	out = append(out, entry{summary: true, text: summaryColumns(left-statusWidth, "TOTAL open", openRows, now)})
	if len(openRows) > 0 && len(closedRows) > 0 {
		out = append(out, entry{divider: true})
	}
	appendRows(closedRows)
	out = append(out, entry{summary: true, text: summaryColumns(left-statusWidth, "TOTAL closed", closedRows, now)})
	return out
}

// summaryColumns renders one group subtotal aligned with the usage columns.
// Each subtotal sums the values available in its group; unavailable rows are
// skipped rather than blanking the whole total.
func summaryColumns(left int, label string, rows []Row, now time.Time) string {
	return line(label, verdictWidth) + " " + line("", idleWidth) + " " +
		line("", stepWidth) + " " + usageColumns(summaryUsage(rows, now), left, now) + " " +
		line("", keyWidth(left))
}

// summaryUsage sums the usage available in one group. A row without a usage
// record contributes nothing rather than suppressing the rows that do have
// data; when no row has measured usage the whole total is unknown (nil). Cost
// is summed over the rows that carry a recorded charge, leaving the cost cell
// unknown only when none do. A running row's wall time advances with the frame
// clock, matching its own row.
func summaryUsage(rows []Row, now time.Time) *JobUsage {
	total := &JobUsage{}
	measured := false
	costKnown := false
	cost := 0.0
	for _, row := range rows {
		if row.Usage == nil {
			continue
		}
		measured = true
		usage := row.Usage
		total.TotalTokens += usage.TotalTokens
		total.ToolCalls += usage.ToolCalls
		total.Agents += usage.Agents
		wall := usage.Wall
		if usage.Running && !usage.WallAt.IsZero() && now.After(usage.WallAt) {
			wall += now.Sub(usage.WallAt)
		}
		total.Wall += wall
		if usage.CostUSD != nil {
			costKnown = true
			cost += *usage.CostUSD
			if usage.CostEstimated {
				total.CostEstimated = true
			}
		}
	}
	if !measured {
		return nil
	}
	if costKnown {
		total.CostUSD = &cost
	}
	return total
}

// detailsHeading names what the pane is showing.
func (m *Model) detailsHeading() string {
	heading := "SELECTED DETAILS"
	if m.RecordPending {
		// The lines below are the previous read. Say that, and say whose they are when
		// they are another job's: a record that is a second old is fine, one that is
		// silently attributed to the wrong job is not.
		if m.RecordKey != "" && m.RecordKey != m.SelectedKey() {
			heading += " · " + m.RecordKey + " · reading…"
		} else {
			heading += " · reading…"
		}
	}
	return heading
}

// paneLines is the record the details pane shows for the selected line.
//
// Every line is a job, so the pane shows the whole record: the gateway's status
// block first, then the route's issue, the session's role and step, and the
// instance history. That is the information the job's former producer lines
// carried, in the row's own writers' words.
func (m *Model) paneLines() []string {
	if len(m.Rows) == 0 {
		return nil
	}
	lines := m.Records.Whole
	for _, line := range lines {
		if line == LogStripMarker {
			return lines
		}
	}
	// A record that carries no history section still needs its collection
	// selector. With no writer section to attach it to, it follows the record.
	return append(lines, LogStripMarker)
}

// logStripRow is the row of the collection selector, or -1 when the record has
// none.
func (m *Model) logStripRow() int {
	for at, row := range m.details {
		if row.strip {
			return at
		}
	}
	return -1
}

// detailIsStrip reports whether the details cursor is on the collection line.
func (m *Model) detailIsStrip() bool {
	return m.DetailCursor >= 0 && m.DetailCursor < len(m.details) && m.details[m.DetailCursor].strip
}

// descriptionAt renders one row of the description column: the wrapped
// description's line at that row, or a blank once the description has ended.
func descriptionAt(description []string, row, width int) string {
	if row < 0 || row >= len(description) {
		return line("", width)
	}
	return line(description[row], width)
}

// scrollThumb maps the record window over the pane: the first row and the height
// of the thumb within the record rows. It is only meaningful when the record is
// taller than the pane.
func scrollThumb(rows, total, offset int) (start, size int) {
	if rows <= 0 || total <= rows {
		return 0, 0
	}
	size = rows * rows / total
	if size < 1 {
		size = 1
	}
	maxStart := rows - size
	start = offset * maxStart / (total - rows)
	if start < 0 {
		start = 0
	}
	if start > maxStart {
		start = maxStart
	}
	return start, size
}

// scrollbarCell is the record pane's right-edge cell for one visible record row:
// the thumb where the window sits, the track elsewhere.
func scrollbarCell(row, start, size int) string {
	if row >= start && row < start+size {
		return "█"
	}
	return "│"
}

// detailsColumn renders the full right column: the records cursor's
// description, or the selected log line, its recorded fields and journal. The
// caller windows it to the body's rows, so the column can scroll without
// discarding the lines below the fold.
func (m *Model) detailsColumn(width int, now time.Time, colour bool) []string {
	if m.graphShown() {
		return m.graphColumn(width, colour)
	}
	if m.analysisShown() {
		return m.analysisColumn(width, colour)
	}
	if m.DetailLogs {
		lines := m.logDetailLines(width)
		if colour {
			lines = colourJSONDetails(lines)
		}
		return lines
	}
	return m.descriptionLines(m.details, width, now)
}

// graphShown reports whether the details column is showing the selected job's
// route graphic instead of its progress text. Moving the cursor into the right
// column keeps the graphic so it can be scrolled; the centre panes show their
// own selection details there instead.
func (m *Model) graphShown() bool {
	return m.Graphic && (m.Focus == FocusJobs || m.Focus == FocusSelection) && len(m.entries) > 0
}

// graphColumn wraps the selected job's route graphic into the right column.
func (m *Model) graphColumn(width int, colour bool) []string {
	source := m.graph
	if m.GraphFor == nil || m.graphKey != m.selectedKey() {
		source = []AnalysisLine{{Text: "ROUTE GRAPH"}, {Text: "no route graph available for this job."}}
	} else if len(m.graph) == 0 {
		source = []AnalysisLine{{Text: "ROUTE GRAPH"}, {Text: "no route graph recorded for this job."}}
	}
	lines := []string{}
	for _, line := range source {
		for _, row := range wrapAnalysis(line.Text, width) {
			if line.Adverse {
				row = style(row, adverseStyle, colour)
			}
			lines = append(lines, row)
		}
	}
	return lines
}

// analysisShown reports whether the details column is showing the analysis for
// the selected job.
func (m *Model) analysisShown() bool {
	return len(m.analysis) > 0 && m.analysisKey != "" && m.analysisKey == m.selectedKey() && m.Focus == FocusJobs
}

// analysisColumn wraps the progress analysis into the details column. The
// heading names it, because it replaces the selection's description and a reader
// must not mistake one for the other.
func (m *Model) analysisColumn(width int, colour bool) []string {
	lines := []string{"PROGRESS ANALYSIS", ""}
	for _, line := range m.analysis {
		for _, row := range wrapAnalysis(line.Text, width) {
			if line.Adverse {
				row = style(row, adverseStyle, colour)
			}
			lines = append(lines, row)
		}
	}
	return lines
}

// wrapAnalysis wraps one analysis line at word boundaries and keeps its
// indentation, so a long value stays under its heading instead of under the
// pane's edge. A line that already fits is returned untouched: the step table
// aligns with spaces, and collapsing runs of them would break the columns.
func wrapAnalysis(text string, width int) []string {
	if width <= 0 {
		return nil
	}
	if displayWidth(text) <= width {
		return []string{text}
	}
	trimmed := strings.TrimLeft(text, " ")
	indent := text[:len(text)-len(trimmed)]
	rows := wrapWords(trimmed, width-displayWidth(indent))
	if len(rows) == 0 {
		return []string{text}
	}
	for index := range rows {
		rows[index] = indent + rows[index]
	}
	return rows
}

// syncAnalysis keeps the details column showing the selected job's progress. It
// recomputes when the cursor lands on a job and the records have been read again
// since, so an analysis is never a stale reading shown against another job.
func (m *Model) syncAnalysis() {
	if len(m.entries) == 0 || m.Analyse == nil {
		m.analysis, m.analysisKey, m.analysisAt = nil, "", time.Time{}
		return
	}
	entry := m.entries[m.Selected]
	if entry.key == m.analysisKey && m.ReadAt.Equal(m.analysisAt) {
		return
	}
	moved := entry.key != m.analysisKey
	m.analysis = m.Analyse(entry.key)
	m.analysisKey, m.analysisAt = entry.key, m.ReadAt
	if moved {
		m.SelectionCursor, m.SelectionOffset = 0, 0
	}
}

// syncGraph keeps the route graphic showing the selected job while graphic mode
// is active. It recomputes when the cursor lands on another job, the records are
// read again, or a new redraw second arrives, so an active visit's wall time
// ticks and the diagram never lags the selection.
func (m *Model) syncGraph(width int, now time.Time) {
	if !m.Graphic || m.GraphFor == nil || len(m.entries) == 0 {
		if !m.Graphic {
			m.graph, m.graphKey, m.graphAt, m.graphNow, m.graphWidth = nil, "", time.Time{}, time.Time{}, 0
		}
		return
	}
	entry := m.entries[m.Selected]
	stamp := now.Truncate(time.Second)
	if entry.key == m.graphKey && m.ReadAt.Equal(m.graphAt) && m.graphWidth == width && stamp.Equal(m.graphNow) {
		return
	}
	moved := entry.key != m.graphKey
	m.graph = m.GraphFor(entry.key, width, now)
	m.graphKey, m.graphAt, m.graphNow, m.graphWidth = entry.key, m.ReadAt, stamp, width
	if moved {
		m.SelectionCursor, m.SelectionOffset = 0, 0
	}
}

// selectedLogIndex is the index in m.Log of the line under the log cursor. The
// pane draws newest-first unless the log is a markdown report.
func (m *Model) selectedLogIndex() int {
	if len(m.Log) == 0 {
		return -1
	}
	at := m.LogCursor
	if at < 0 {
		at = 0
	}
	if at >= len(m.Log) {
		at = len(m.Log) - 1
	}
	if m.logTopDown() {
		return at
	}
	return len(m.Log) - 1 - at
}

// historyInstance names the instance whose history log is being shown, or "".
func (m *Model) historyInstance() string {
	if !strings.HasPrefix(m.LogName, "history/") || !strings.HasSuffix(m.LogName, ".log") {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(m.LogName, "history/"), ".log")
}

// toolCallID finds the call a tool log line names.
func toolCallID(text string) string {
	for _, field := range strings.Fields(text) {
		if value, ok := strings.CutPrefix(field, "callId="); ok && value != "" {
			return value
		}
	}
	return ""
}

// journalID names the journal read the selected line needs. It matches the key
// the run loop caches by, so a late read for another line is never shown.
func (m *Model) journalID(callID string) string {
	return m.SelectedKey() + "\x00" + m.historyInstance() + "\x00" + callID
}

// selectedToolCallID names the call under the log cursor, or "" when the line is
// not a tool call in a history log.
func (m *Model) selectedToolCallID() string {
	if m.historyInstance() == "" {
		return ""
	}
	index := m.selectedLogIndex()
	if index < 0 {
		return ""
	}
	return toolCallID(m.Log[index])
}

// selectedToolPhase names the phase of the tool line under the log cursor. A
// call's entry is read again when the phase changes, so a call that finishes
// while selected shows its completed input without another cursor move.
func (m *Model) selectedToolPhase() string {
	index := m.selectedLogIndex()
	if index < 0 {
		return ""
	}
	for _, field := range strings.Fields(m.Log[index]) {
		if value, ok := strings.CutPrefix(field, "phase="); ok {
			return value
		}
	}
	return ""
}

// logDetailLines shows the complete selected log line, the fields the record
// carries for it, and — for a tool line named in a history log — the raw journal
// entry for the call.
func (m *Model) logDetailLines(width int) []string {
	index := m.selectedLogIndex()
	if index < 0 {
		if m.LogPending {
			return []string{"Reading the log…"}
		}
		return []string{"No log line selected."}
	}
	text := clean(m.Log[index])
	lines := []string{"SELECTED LINE", ""}
	lines = appendDetailText(lines, text, width)
	if fields := recordedFields(text); len(fields) > 0 {
		lines = append(lines, "", "RECORDED FIELDS")
		for _, field := range fields {
			lines = appendDetailText(lines, field, width)
		}
	}
	if callID := toolCallID(text); callID != "" && m.historyInstance() != "" {
		id := m.journalID(callID)
		if m.JournalFor == id {
			lines = append(lines, "", "JOURNAL ENTRY")
			switch {
			case m.JournalPending:
				lines = append(lines, "reading…")
			case len(m.Journal) == 0:
				lines = append(lines, "(no entry recorded for this call)")
			default:
				for _, entry := range m.Journal {
					lines = appendDetailText(lines, entry, width)
				}
			}
		}
	}
	return lines
}

// appendDetailText appends one source line to the details, expanding any
// embedded JSON document before wrapping. The expansion runs before wrapping
// so a pretty JSON block is not split as if it were one long string.
func appendDetailText(lines []string, text string, width int) []string {
	for _, line := range expandEmbeddedJSONText(text) {
		lines = append(lines, wrapHard(line, width)...)
	}
	return lines
}

// recordedFields turns a log line's key=value tokens into labelled rows. The
// leading clock or instant is kept as "at"; a line with no fields has none.
func recordedFields(text string) []string {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return nil
	}
	out := []string{}
	at := fields[0]
	if isClock(at) || isInstant(at) {
		out = append(out, "at: "+at)
		fields = fields[1:]
	}
	for _, field := range fields {
		name, value, ok := strings.Cut(field, "=")
		if !ok || name == "" {
			continue
		}
		out = append(out, name+": "+value)
	}
	return out
}

// isInstant recognises the RFC3339 stamps the history log writes.
func isInstant(field string) bool {
	_, err := time.Parse(time.RFC3339Nano, field)
	return err == nil
}

// descriptionLines is the static description of the line the details cursor is
// on, wrapped to the description column. It is reference text keyed by the
// line's label: the column says what the field is, never what this instance's
// value happens to be, so it cannot be read as a second conclusion.
func (m *Model) descriptionLines(details []wrappedLine, width int, now time.Time) []string {
	text := logStripDescription
	label := ""
	if !m.detailIsStrip() {
		label = m.detailLabel(details)
		text = detailDescription(label)
	}
	lines := []string{}
	if len(m.Records.Workflow) > 0 {
		lines = append(lines, m.Records.Workflow...)
		lines = append(lines, "")
	}
	lines = append(lines, wrapWords(text, width)...)
	// A suspended job is halted in its current state until a decision or a new
	// run resumes it. The reason belongs to the job, not to the line under the
	// cursor, so the pane states it whichever line is selected.
	if note := strings.TrimSpace(m.Records.Suspension); note != "" {
		lines = append(lines, "")
		lines = append(lines, wrapWords("Why this job is suspended: "+note, width)...)
	}
	// A selected history row carries the instance's measured metrics. The
	// block is keyed by instance, so moving to another line cannot attribute
	// one visit's numbers to another.
	if instance := m.selectedHistoryInstance(); instance != "" {
		switch {
		case m.HistoryStat != nil && m.HistoryStatInstance == instance:
			stat := *m.HistoryStat
			if !m.historyInstanceIsRunning(instance) {
				stat.Running = false
			}
			lines = append(lines, "")
			lines = append(lines, historyStatLines(stat, width, now)...)
		case m.HistoryStatPending && m.HistoryStatInstance == instance:
			lines = append(lines, "")
			lines = append(lines, wrapWords("Reading instance metrics…", width)...)
		}
	}
	// A selected history row names a step, and the route that planned it says
	// which MCP servers the step declared. The list is what the step launches,
	// so its absence is stated rather than left blank.
	if step := m.selectedHistoryStep(); step != "" && m.MCPFor != nil {
		servers := m.MCPFor(m.selectedKey(), step)
		lines = append(lines, "", "MCP SERVERS")
		if len(servers) == 0 {
			lines = append(lines, wrapWords("  none declared", width)...)
		} else {
			// The row is the selection: the arrows walk from the instance log to
			// each server, and the chosen node is marked here, beside the row the
			// reader is on.
			chosen := -1
			if m.historyMCPFor == m.selectedHistoryInstance() && m.HistoryMCP > 0 {
				chosen = m.HistoryMCP - 1
			}
			if chosen < 0 {
				lines = append(lines, wrapWords("  instance log", width)...)
			}
			for index, server := range servers {
				label := "  " + server
				if index == chosen {
					label = "  [" + server + "]"
				}
				lines = append(lines, wrapWords(label, width)...)
			}
			lines = append(lines, wrapWords("Left/right walks this row: its instance log, then each server. The log pane shows the choice.", width)...)
		}
	}
	// A line about a role carries the purpose the run's agents configuration
	// records for it, below the field's own gloss.
	if role := m.selectedRole(details, label); role != "" {
		if purpose := strings.TrimSpace(m.Records.RoleDescriptions[role]); purpose != "" {
			lines = append(lines, "")
			lines = append(lines, wrapWords(purpose, width)...)
		}
	}
	return lines
}

// historyStatLines renders the metric block for one instance. Labels are left
// aligned and values right aligned to a common cell, matching the log tables.
func historyStatLines(stat HistoryStat, width int, now time.Time) []string {
	if stat.Err != "" {
		return wrapWords("Instance metrics unavailable: "+stat.Err, width)
	}
	const labelWidth = 18
	valueWidth := width - labelWidth - 1
	if valueWidth < 12 {
		valueWidth = 12
	}
	if valueWidth > 20 {
		valueWidth = 20
	}
	start, end := "—", "—"
	if !stat.Start.IsZero() {
		start = stat.Start.UTC().Format("20060102T15:04:05Z")
	}
	switch {
	case stat.Running:
		end = "running"
	case !stat.End.IsZero():
		end = stat.End.UTC().Format("20060102T15:04:05Z")
	}
	cost := "—"
	if stat.CostUSD != nil {
		cost = fmt.Sprintf("$%.2f", *stat.CostUSD)
		if stat.CostEstimated {
			cost += " * estimated"
		}
	}
	cacheRate := "—"
	if stat.InputTokens > 0 {
		cacheRate = fmt.Sprintf("%d%%", (stat.CachedTokens*100+stat.InputTokens/2)/stat.InputTokens)
	}
	wall := stat.Wall
	if stat.Running && !stat.Start.IsZero() {
		wall = now.Sub(stat.Start)
		if wall < 0 {
			wall = 0
		}
	}
	rows := []struct{ label, value string }{
		{"Start time", start},
		{"End time", end},
		{"Wall time", historyWall(wall)},
		{"Cost", cost},
		{"Input tokens", commas(stat.InputTokens)},
		{"Cached tokens", commas(stat.CachedTokens)},
		{"Cache rate", cacheRate},
		{"Output tokens", commas(stat.OutputTokens)},
		{"Reasoning tokens", commas(stat.ReasoningTokens)},
		{"Tool calls", commas(int64(stat.ToolCalls))},
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, textwidth.PadRight(row.label+":", labelWidth)+textwidth.PadLeft(row.value, valueWidth))
	}
	return out
}

// historyWall renders a wall time in the metric block's unit form.
func historyWall(d time.Duration) string {
	total := int64(d / time.Second)
	if total < 0 {
		total = 0
	}
	days := total / 86400
	hours := (total % 86400) / 3600
	minutes := (total % 3600) / 60
	seconds := total % 60
	parts := []string{}
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%dd", days))
	}
	if hours > 0 || days > 0 {
		parts = append(parts, fmt.Sprintf("%dh", hours))
	}
	parts = append(parts, fmt.Sprintf("%dm", minutes), fmt.Sprintf("%ds", seconds))
	return strings.Join(parts, " ")
}

// commas groups a non-negative count in threes.
func commas(value int64) string {
	text := strconv.FormatInt(value, 10)
	negative := strings.HasPrefix(text, "-")
	if negative {
		text = text[1:]
	}
	var out strings.Builder
	for index, digit := range text {
		if index > 0 && (len(text)-index)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteRune(digit)
	}
	if negative {
		return "-" + out.String()
	}
	return out.String()
}

// selectedHistoryInstance names the instance a selected history span records.
// The row itself shows only step, agent and outcome: the instance id is long,
// and the log pane's title already names it. The row's position selects the
// matching History entry, so two runs that repeat a step id stay distinct.
func (m *Model) selectedHistoryInstance() string {
	index := m.selectedHistoryIndex()
	if index < 0 || index >= len(m.Records.History) {
		return ""
	}
	return m.Records.History[index].Instance
}

// selectedHistoryIndex is the selected history row's position in the record's
// History entries, newest first, or -1 when the cursor is not on one.
func (m *Model) selectedHistoryIndex() int {
	at := m.DetailCursor
	if at < 0 || at >= len(m.details) || m.details[at].strip {
		return -1
	}
	if !strings.HasPrefix(m.details[at].source, " ") || m.detailLabel(m.details) != "history" {
		return -1
	}
	selected := m.details[at].line
	header := -1
	for _, line := range m.details {
		if line.label == "history" && strings.HasPrefix(line.source, "history ") {
			header = line.line
			break
		}
	}
	if header < 0 || selected <= header {
		return -1
	}
	index, seen := 0, map[int]bool{}
	for _, line := range m.details {
		if line.line <= header || !strings.HasPrefix(line.source, " ") {
			continue
		}
		if line.line == selected {
			return index
		}
		if !seen[line.line] {
			seen[line.line] = true
			index++
		}
	}
	return -1
}

// selectedHistoryStep is the step a selected history row records, or "".
func (m *Model) selectedHistoryStep() string {
	at := m.DetailCursor
	if at < 0 || at >= len(m.details) || m.details[at].strip {
		return ""
	}
	line := m.details[at]
	if !strings.HasPrefix(line.source, " ") || m.detailLabel(m.details) != "history" {
		return ""
	}
	fields := strings.Fields(line.source)
	if len(fields) < 2 {
		return ""
	}
	return fields[0]
}

// selectedHistoryServers lists the MCP servers the selected history row names,
// or nil when the cursor is not on a row that names any.
func (m *Model) selectedHistoryServers() []string {
	at := m.DetailCursor
	if at < 0 || at >= len(m.details) || m.details[at].strip {
		return nil
	}
	line := m.details[at].source
	if !strings.HasPrefix(line, " ") || m.detailLabel(m.details) != "history" {
		return nil
	}
	cut := strings.Index(line, "  mcp ")
	if cut < 0 {
		return nil
	}
	names := strings.Fields(line[cut+len("  mcp "):])
	if len(names) == 0 {
		return nil
	}
	return names
}

// moveHistoryMCP moves the node the selected history row exposes — the instance
// itself, then each MCP server it names — and points the log pane at the chosen
// one. The arrows act only on a row that names servers; it reports whether it
// handled the move.
func (m *Model) moveHistoryMCP(delta int) bool {
	instance := m.selectedHistoryInstance()
	if instance == "" {
		return false
	}
	servers := m.selectedHistoryServers()
	if len(servers) == 0 {
		return false
	}
	if m.historyMCPFor != instance {
		m.HistoryMCP, m.historyMCPFor = 0, instance
	}
	m.HistoryMCP += delta
	if m.HistoryMCP < 0 {
		m.HistoryMCP = 0
	}
	if m.HistoryMCP > len(servers) {
		m.HistoryMCP = len(servers)
	}
	if m.HistoryMCP == 0 {
		m.adoptHistoryLog()
	} else {
		m.LogName = "mcp/" + instance + "/" + servers[m.HistoryMCP-1]
	}
	m.LogCursor, m.LogOffset = 0, 0
	return true
}

// historyInstanceIsRunning reports whether the selected history row is the
// job's current instance and that instance is still live. Only that row's wall
// ticks; an older row, even one with no stop row, is history.
func (m *Model) historyInstanceIsRunning(instance string) bool {
	if instance == "" {
		return false
	}
	row, ok := m.selectedRow()
	if !ok {
		return false
	}
	return row.Instance == instance && (row.Verdict == "working" || row.Verdict == "stalled")
}

// adoptHistoryLog points the log pane at the selected history instance's log.
// It reports whether the chosen log changed, so the caller can request it. A
// leaf that did not publish that instance's log keeps its current choice.
func (m *Model) adoptHistoryLog() bool {
	instance := m.selectedHistoryInstance()
	if instance == "" {
		return false
	}
	// The row is several nodes: its log is the first, and a server the reader
	// walked to is a choice of its own. Adopting the log again here would undo
	// the walk on the next keystroke or refresh.
	if m.historyMCPFor == instance && m.HistoryMCP > 0 {
		return false
	}
	name := "history/" + instance + ".log"
	if m.hasHistoryLog("history/" + instance + ".md") {
		name = "history/" + instance + ".md"
	}
	if name == m.LogName {
		return false
	}
	if m.hasHistoryLog(name) {
		m.LogName = name
		return true
	}
	return false
}

// selectedRole names the role the selected line is about: the value of a `role`
// line, or the agent a history span records. Any other line names none.
func (m *Model) selectedRole(details []wrappedLine, label string) string {
	at := m.DetailCursor
	if at < 0 || at >= len(details) || details[at].strip {
		return ""
	}
	source := details[at].source
	switch {
	case label == "role":
		if !strings.HasPrefix(source, "role ") {
			return ""
		}
		return strings.TrimSpace(strings.TrimPrefix(source, "role"))
	case label == "history" && strings.HasPrefix(source, " "):
		// A span is step, agent and outcome. The columns are padded, so the gap
		// between two fields is often more than the two spaces the writer placed
		// there; split on any run of whitespace rather than a fixed pair. An
		// indented line that names no span has one field and therefore no role.
		fields := strings.Fields(source)
		if len(fields) >= 2 {
			return fields[1]
		}
	}
	return ""
}

// detailLabel names the field the details cursor is on. An indented continuation
// has no label of its own, so it keeps the label of the section it continues.
func (m *Model) detailLabel(details []wrappedLine) string {
	if m.DetailCursor >= 0 && m.DetailCursor < len(details) && details[m.DetailCursor].strip {
		return ""
	}
	for index := m.DetailCursor; index >= 0 && index < len(details); index-- {
		if label := details[index].label; label != "" {
			return label
		}
	}
	return ""
}

// detailDescription answers what a field is. A label this reader does not know
// is reported as having no description, never given a plausible one.
func detailDescription(label string) string {
	if text, known := detailDescriptions[label]; known {
		return text
	}
	return "No description is recorded for this line."
}

// logStripDescription describes the collection strip above the history
// section, which chooses the log below rather than naming a record field.
const logStripDescription = "The leaf's collections. With this pane focused, Left and Right choose the collection the log pane below shows; the chosen one is marked."

// detailDescriptions is the static gloss for each record field: what the writer
// recorded under that label. The text describes the field, never the value on
// screen, so the column is a reference and not a reinterpretation.
var detailDescriptions = map[string]string{
	"issue":       "The canonical owner/repository#number this job serves, as the row recorded it.",
	"leaf":        "The registry leaf this job's rows live in, relative to the root.",
	"route":       "The newest @state row: its run, the states it moved between, the outcome and the row's sequence.",
	"result":      "The decision and reason the newest @state row recorded.",
	"cycle":       "The number of feature-review rounds in the current run, with the newest decision; two or more means the work was reviewed again, whether that review accepted it or sent it to disposition.",
	"terminal":    "Whether the newest @state row marks the route's terminal state.",
	"role":        "The agent role the Klipspringer session served.",
	"step":        "The route step the Klipspringer session served.",
	"process":     "The process record the supervisor published, or the absence of a @supervision row.",
	"instance":    "The instance name the writer recorded for this session.",
	"pid":         "The process identity and the measurements recorded with it: alive, RSS, CPU and open files.",
	"journal":     "The newest journal sequence and how long ago it was written.",
	"opencode":    "The OpenCode session the gateway is speaking to.",
	"evidence":    "The supervisor's run key, which names Klipspringer's raw evidence directory.",
	"history":     "The instances that have worked this issue, newest first.",
	"verdict":     "The verdict the writer recorded, with the reason it recorded.",
	"state":       "The recorded state phrase, and the instance state and idle time the writer recorded.",
	"control":     "The newest Sassaby @control state for this instance, or why it could not be read.",
	"refusal":     "The reason the writer recorded for refusing this instance.",
	"model":       "The model identity the writer recorded, kept as provenance.",
	"progress":    "The progress counters the writer recorded for the current instance.",
	"message":     "The message shape the writer recorded; it describes a message, not a measurement.",
	"session":     "The session row: its kind, the collections and issues it covers, and the live key it published.",
	"ended":       "How the session ended: reason, exit code, wall time, tree kill and lost writes.",
	"tools":       "The tool call the telemetry recorded, with its phase and input size.",
	"lease":       "The route's lease: held, pending behind another holder, none, or not recorded by the writer.",
	"turn":        "The turn classification and the basis the reader derived it from.",
	"summary":     "The telemetry summary counters for the instance's turns and calls.",
	"telemetry":   "A failure reading the leaf's telemetry; the reason follows the field.",
	"tried":       "The newest help attempt in the leaf's @interventions collection.",
	"lost":        "Writes this instance could not keep; a non-zero count means the record is incomplete.",
	"unreadable:": "The reader could not read this record; the reason follows the field.",
	"reading…":    "The record has not been read yet.",
}

// setFocus moves the cursor between the panes. The details column follows the
// centre pane that last held it: the records cursor or the log cursor.
func (m *Model) setFocus(focus int) {
	m.Focus = focus
	switch focus {
	case FocusDetails:
		m.DetailLogs = false
	case FocusLogs:
		m.DetailLogs = true
	}
	m.ensureLogChoice()
}

// focusName is the pane the cursor is in.
func (m *Model) focusName() string {
	switch m.Focus {
	case FocusDetails:
		return "details"
	case FocusLogs:
		return "logs"
	case FocusSelection:
		return "selection"
	case FocusTabs:
		return "tabs"
	case FocusQuestionList:
		return "questions"
	case FocusQuestionHistory:
		return "history"
	case FocusQuestionDetail:
		return "detail"
	}
	return "jobs"
}

// jq's palette, so a log line reads the way `jq -C` colours the same fields:
// keys bold blue, strings green, numbers and booleans in the terminal's default
// colour, and null bright black. The punctuation escapes jq uses around them are
// not needed here: the pane prints fields, not braces.
const (
	jqKey    = "\x1b[1;34m"
	jqString = "\x1b[0;32m"
	jqNull   = "\x1b[0;90m"
)

// bracketRow marks one physical row of a selected logical line without moving
// its text: the opening bracket takes the last indent cell, the closing one the
// first pad after the content. A wrapped line opens on its first row and closes
// on its last, so the brackets span the whole line and the columns still line
// up. A row with no indent is left alone: there is no cell to spend on a
// bracket without shifting the text under it.
// historyNodeLabel is the node the history row under the cursor exposes: the
// instance the row records, or the server the arrows walked to. It is "" when
// the cursor is not on such a row.
func (m *Model) historyNodeLabel() string {
	instance := m.selectedHistoryInstance()
	if instance == "" {
		return ""
	}
	if m.historyMCPFor != instance || m.HistoryMCP == 0 {
		// The instance node is marked on the step, its first column: the instance
		// id is longer than the pane and would be split across rows, and the step
		// names the same row.
		return m.selectedHistoryStep()
	}
	servers := m.selectedHistoryServers()
	if m.HistoryMCP > len(servers) {
		return m.selectedHistoryStep()
	}
	return servers[m.HistoryMCP-1]
}

// markHistoryNode brackets the node's own text in one rendered row, the way the
// strip brackets the chosen entry. A row that does not carry the node is left
// alone, so a wrapped line shows the mark on the row the node falls in.
func markHistoryNode(fitted, label string) string {
	if label == "" {
		return fitted
	}
	at := strings.Index(fitted, label)
	if at == 0 || at < 0 {
		return fitted
	}
	// The brackets take the cells the field already sits between, so the mark
	// costs nothing and the row keeps its width. A label with no space beside it
	// — the middle of a list, or a truncated row — is left unmarked rather than
	// drawn short.
	end := at + len(label)
	if fitted[at-1] != ' ' || end >= len(fitted) || fitted[end] != ' ' {
		return fitted
	}
	return fitted[:at-1] + "[" + label + "]" + fitted[end+1:]
}

func bracketRow(fitted string, open, close bool) string {
	runes := []rune(fitted)
	if len(runes) < 2 {
		return fitted
	}
	first := 0
	for first < len(runes) && runes[first] == ' ' {
		first++
	}
	// The opening bracket spends an indent cell, so a row with no indent cannot
	// carry one. The closing bracket spends a pad after the content, which every
	// row has: a continuation row closes the selection its first row opened.
	if open && first > 0 && first < len(runes) {
		runes[first-1] = '['
	}
	if close {
		last := len(runes) - 1
		for last > first && runes[last] == ' ' {
			last--
		}
		if last+1 < len(runes) {
			last++
		}
		if last <= first-1 {
			last = len(runes) - 1
		}
		runes[last] = ']'
	}
	return string(runes)
}

// detailSpan is the first and last physical row of the logical line that owns
// row at. A wrapped record line is several rows; the cursor belongs to the
// line, so the selection must cover all of them.
func detailSpan(details []wrappedLine, at int) (int, int) {
	if at < 0 || at >= len(details) {
		return at, at
	}
	start := at
	for start > 0 && details[start-1].line == details[at].line {
		start--
	}
	end := at
	for end+1 < len(details) && details[end+1].line == details[at].line {
		end++
	}
	return start, end
}

// logLine renders one log row in the log pane.
//
// The text is fitted first and coloured after, because line() sanitises control
// characters and would strip an escape sequence applied before it.
func logLine(text string, width int, colour bool) string {
	fitted := line(text, width)
	if !colour {
		return fitted
	}
	if strings.Contains(fitted, " unreadable: ") {
		// A message about a row, not the row: jq has no colour for this, and
		// green would read as a value that was recorded.
		return yellowStyle + fitted + resetStyle
	}
	return logColour(fitted)
}

// logColour styles a log line's fields: the collection and every name before an
// '=' are keys, and each value is coloured by its shape. The leading clock is
// left plain — it is the pane's own gutter, not a field of the row.
func logColour(text string) string {
	fields := strings.Split(text, " ")
	var out strings.Builder
	seen := 0
	for index, field := range fields {
		if index > 0 {
			out.WriteByte(' ')
		}
		if field == "" {
			continue
		}
		switch {
		case seen == 0 && isClock(field):
			out.WriteString(field)
		case seen == 0, seen == 1 && isClock(fields[0]):
			out.WriteString(jqKey + field + resetStyle)
		default:
			if name, value, named := strings.Cut(field, "="); named {
				out.WriteString(jqKey + name + "=" + resetStyle)
				out.WriteString(jqValue(value))
				break
			}
			out.WriteString(jqValue(field))
		}
		seen++
	}
	return out.String()
}

// jqValue colours a value the way jq colours the JSON it came from.
func jqValue(value string) string {
	switch {
	case value == "":
		return ""
	case value == "null" || value == "-":
		// The pane's own marker for an absent field stands where jq's null would.
		return jqNull + value + resetStyle
	case isNumber(value), value == "true", value == "false":
		// jq leaves numbers and booleans in the default colour.
		return value
	default:
		return jqString + value + resetStyle
	}
}

// recordColour styles one record row with jq's palette: the row's label is a key
// (blue), every name before an '=' is a key, and the values are coloured by
// shape — strings green, numbers and booleans in the terminal's default colour,
// an absent field bright black.
//
// label is false for an indented section row and for the continuation of a line
// that wrapped. Those rows have no label of their own, so painting their first
// token blue would make a split value look like a new field.
func recordColour(text string, label bool) string {
	fields := strings.Split(text, " ")
	var out strings.Builder
	seen := 0
	for index, field := range fields {
		if index > 0 {
			out.WriteByte(' ')
		}
		if field == "" {
			continue
		}
		if label && seen == 0 && !strings.Contains(field, "=") {
			out.WriteString(jqKey + field + resetStyle)
			seen++
			continue
		}
		if name, value, named := strings.Cut(field, "="); named {
			out.WriteString(jqKey + name + "=" + resetStyle)
			out.WriteString(jqValue(value))
		} else {
			out.WriteString(jqValue(field))
		}
		seen++
	}
	return out.String()
}

// looksJSONDetail reports whether a details line is, or contains, a JSON
// segment. The test is shallow on purpose: a line is JSON when it opens with a
// JSON token or carries a quoted key ("name":), while prose that merely quotes
// a word stays plain.
func looksJSONDetail(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	switch trimmed[0] {
	case '{', '[', '}', ']', '"':
		return true
	}
	return strings.HasPrefix(trimmed, "null") || strings.Contains(trimmed, `":`)
}

// jsonColourState carries an open string across the wrapped lines of one JSON
// value, so the tail of a long value keeps the string colour.
type jsonColourState struct {
	inString bool
	escaped  bool
}

// colourJSONDetails applies jq's palette to the JSON segments of the details
// lines. A line that carries no JSON is returned cleaned and plain.
func colourJSONDetails(lines []string) []string {
	out := make([]string, len(lines))
	state := jsonColourState{}
	for index, line := range lines {
		plain := clean(line)
		if strings.TrimSpace(plain) == "" {
			// A blank separates detail sections, so an unmatched quote in one
			// line cannot paint the next section as a string.
			state = jsonColourState{}
			out[index] = plain
			continue
		}
		if state.inString || looksJSONDetail(plain) {
			out[index] = colourJSONDetail(plain, &state)
			continue
		}
		out[index] = plain
	}
	return out
}

// colourJSONDetail colours one line with jq's rules: quoted names before a
// colon are keys, the other quoted values are strings, null is bright black,
// and numbers and booleans keep the terminal's default colour.
func colourJSONDetail(line string, state *jsonColourState) string {
	var out strings.Builder
	for index := 0; index < len(line); {
		if state.inString {
			start := index
			for index < len(line) {
				if state.escaped {
					state.escaped = false
					index++
					continue
				}
				switch line[index] {
				case '\\':
					state.escaped = true
				case '"':
					state.inString = false
				}
				index++
				if !state.inString {
					break
				}
			}
			out.WriteString(jqString + line[start:index] + resetStyle)
			continue
		}
		switch {
		case line[index] == '"':
			start := index
			state.inString = true
			index++
			for index < len(line) {
				if state.escaped {
					state.escaped = false
					index++
					continue
				}
				switch line[index] {
				case '\\':
					state.escaped = true
				case '"':
					state.inString = false
				}
				index++
				if !state.inString {
					break
				}
			}
			token := line[start:index]
			if !state.inString && jsonNameFollows(line, index) {
				out.WriteString(jqKey + token + resetStyle)
			} else {
				out.WriteString(jqString + token + resetStyle)
			}
		case strings.HasPrefix(line[index:], "null") && jsonBoundary(line, index+4):
			out.WriteString(jqNull + "null" + resetStyle)
			index += 4
		default:
			out.WriteByte(line[index])
			index++
		}
	}
	return out.String()
}

// jsonNameFollows reports whether the next non-space character is the colon
// that makes the quoted token a key.
func jsonNameFollows(line string, at int) bool {
	for at < len(line) && (line[at] == ' ' || line[at] == '\t') {
		at++
	}
	return at < len(line) && line[at] == ':'
}

// jsonBoundary reports whether at is a token boundary, so "nullable" is not
// read as the null token.
func jsonBoundary(line string, at int) bool {
	if at >= len(line) {
		return true
	}
	switch line[at] {
	case ' ', ',', '}', ']':
		return true
	}
	return false
}

// isNumber reports whether a value is a bare integer.
func isNumber(value string) bool {
	if value == "" {
		return false
	}
	if value[0] == '-' {
		value = value[1:]
	}
	if value == "" {
		return false
	}
	for index := 0; index < len(value); index++ {
		if value[index] < '0' || value[index] > '9' {
			return false
		}
	}
	return true
}

// isClock reports whether a field is the pane's own "15:04:05" gutter.
func isClock(field string) bool {
	if len(field) != 8 || field[2] != ':' || field[5] != ':' {
		return false
	}
	for _, at := range []int{0, 1, 3, 4, 6, 7} {
		if field[at] < '0' || field[at] > '9' {
			return false
		}
	}
	return true
}

// bar renders a line as a pane title bar: black on cyan, the same band the column
// headings use, so a title reads as a title and not as coloured text.
func bar(text string, width int, colour bool) string {
	fitted := line(text, width)
	if !colour {
		return fitted
	}
	return titleBarStyle + fitted + resetStyle
}

// logStrip is the collection strip above the history section: the leaf's
// collections, with the one being shown marked. Moving the cursor along this row changes the log, so the log
// is chosen here rather than below, and does not follow the selected job.
func (m *Model) logStrip(width int, colour bool) string {
	const label = "logs      "
	names := m.LogNames
	chosen := m.logNameIndex()
	entries := make([]string, len(names))
	for index, name := range names {
		if index == chosen {
			entries[index] = "[" + name + "]  "
		} else {
			entries[index] = name + "  "
		}
	}
	// Window the strip so the chosen name stays on screen: a leaf with many
	// collections must not push the selection out of view, and the window must not
	// move while the cursor stays on one name.
	// The ellipsis that marks the hidden names costs two cells, and the chosen one
	// must fit after it, or windowing would hide the very entry it exists to show.
	const ellipsis = "… "
	first := 0
	if chosen >= 0 {
		for first < chosen && displayWidth(label)+displayWidth(ellipsis)+displayWidth(strings.Join(entries[first:chosen+1], "")) > width {
			first++
		}
	}
	var out strings.Builder
	used := displayWidth(label)
	out.WriteString(label)
	if len(entries) == 0 {
		// A leaf that publishes nothing still takes the cursor here: a pane with
		// focus must always show where the cursor is, or a reader cannot tell the
		// empty strip from an unfocused one.
		out.WriteString("(none)")
		used += displayWidth("(none)")
		if used < width {
			out.WriteString(strings.Repeat(" ", width-used))
		}
		if m.Focus == FocusDetails && m.detailIsStrip() {
			return style(out.String(), selectStyle, colour)
		}
		return style(out.String(), selectionStyle, colour)
	}
	hidden := first > 0
	if hidden {
		out.WriteString(ellipsis)
		used += displayWidth(ellipsis)
	}
	for index := first; index < len(entries); index++ {
		text := entries[index]
		textWidth := displayWidth(text)
		if used+textWidth > width {
			break
		}
		// Inverse is the cursor, and only the focused pane shows one. The brackets
		// carry the selection when the cursor is elsewhere, and without colour.
		switch {
		case index == chosen && m.Focus == FocusDetails && m.detailIsStrip():
			out.WriteString(style(text, selectStyle, colour))
		case index == chosen:
			out.WriteString(style(text, selectionStyle, colour))
		default:
			out.WriteString(text)
		}
		used += textWidth
	}
	if used < width {
		out.WriteString(strings.Repeat(" ", width-used))
	}
	return out.String()
}

// logHeading is the log pane's title bar: the pane and the collection it shows,
// drawn in the same band as every other pane heading.
func (m *Model) logHeading(width int) string {
	label := " logs · nothing published "
	if m.LogName != "" {
		label = " logs · " + m.LogName + " "
	}
	if m.LogPending && len(m.Log) == 0 {
		label += "reading… "
	}
	fill := width - displayWidth(label) - 2
	if fill < 0 {
		fill = 0
	}
	return "──" + label + strings.Repeat("─", fill)
}

// moveDetailCursor moves the pane's cursor by delta logical lines and scrolls to
// keep it visible, so the highlight never leaves the screen while the pane has
// focus. A wrapped line is one step however many rows it occupies.
func (m *Model) moveDetailCursor(delta int) {
	total := len(m.details)
	if total == 0 {
		m.DetailCursor, m.DetailOffset = 0, 0
		return
	}
	position := m.DetailCursor
	if position < 0 || position >= total {
		position = 0
	}
	target := position + delta
	if target < 0 {
		target = 0
	}
	if target >= total {
		target = total - 1
	}
	start, end := detailSpan(m.details, position)
	if target >= start && target <= end {
		if delta > 0 {
			target = end + 1
		} else {
			target = start - 1
		}
	}
	if target < 0 {
		target = 0
	}
	if target >= total {
		target = total - 1
	}
	target, _ = detailSpan(m.details, target)
	m.DetailCursor = target
	m.scrollDetailLineIntoView(target)
}

// scrollDetailLineIntoView scrolls the records pane so the whole logical line
// that starts at row is visible. A line taller than the pane shows from its
// first row: the alternative is a window that hides where the line begins.
func (m *Model) scrollDetailLineIntoView(row int) {
	rows := m.paneRows
	if rows <= 0 {
		rows = 1
	}
	start, end := detailSpan(m.details, row)
	switch {
	case end-start+1 >= rows:
		// The line is taller than the window. Showing its end would hide where
		// it begins, so the window starts at the line's first row.
		m.DetailOffset = start
	default:
		if start < m.DetailOffset {
			m.DetailOffset = start
		}
		if end >= m.DetailOffset+rows {
			m.DetailOffset = end - rows + 1
		}
	}
	maxOffset := len(m.details) - rows
	if maxOffset < 0 {
		maxOffset = 0
	}
	if m.DetailOffset > maxOffset {
		m.DetailOffset = maxOffset
	}
	if m.DetailOffset < 0 {
		m.DetailOffset = 0
	}
}

func (m *Model) moveDetailPage(delta int) {
	rows := m.paneRows
	if rows <= 0 {
		rows = 1
	}
	m.moveDetailCursor(delta * rows)
}

// setDetailCursor places the pane's cursor and scrolls to keep it visible.
func (m *Model) setDetailCursor(at int) { m.moveDetailCursor(at - m.DetailCursor) }

// detailNewestRow is the row of the records pane that new content lands on.
//
// A record's own fields grow at the end, so its newest row is the last line. A
// history does not: it is written newest first, so a new instance appears at the
// TOP of its table, and the newest entry is the first row under the heading. The
// heading carries the `history` label and its rows are indented, which is how the
// render tells them apart.
func (m *Model) detailNewestRow() int {
	if len(m.details) == 0 {
		return -1
	}
	for at, row := range m.details {
		if row.strip {
			continue
		}
		if row.label != "history" {
			continue
		}
		if at+1 < len(m.details) && strings.HasPrefix(m.details[at+1].source, " ") {
			return at + 1
		}
		return at
	}
	for at := len(m.details) - 1; at >= 0; at-- {
		if !m.details[at].strip {
			return at
		}
	}
	return -1
}

// detailAtNewest reports whether the cursor is on the row new content lands on.
func (m *Model) detailAtNewest() bool {
	newest := m.detailNewestRow()
	if newest < 0 || m.DetailCursor < 0 || m.DetailCursor >= len(m.details) || m.details[m.DetailCursor].strip {
		return false
	}
	start, end := detailSpan(m.details, m.DetailCursor)
	return newest >= start && newest <= end
}

// setDetailLineCursor puts the cursor at the start of the logical line that
// contains row, scrolled into view. A wrapped line is one step however many rows
// it occupies, so the cursor always lands on a line's first row.
func (m *Model) setDetailLineCursor(row int) {
	if len(m.details) == 0 {
		m.DetailCursor, m.DetailOffset = 0, 0
		return
	}
	if row < 0 {
		row = 0
	}
	if row >= len(m.details) {
		row = len(m.details) - 1
	}
	start, _ := detailSpan(m.details, row)
	if want := start; want != m.DetailCursor {
		m.setDetailCursor(want)
	}
	m.scrollDetailLineIntoView(start)
}

// adoptRecords replaces the pane's record, remembering the line the cursor is on
// so the next frame can put the cursor back on it. The wrapped rows do not exist
// until Render rebuilds them, so the anchor is the source line and Render
// resolves it.
func (m *Model) adoptRecords(record Record, key string) {
	m.Records, m.RecordKey = record, key
	m.followDetailNewest = m.FollowDetails && m.detailAtNewest()
	m.detailAnchor, m.detailAnchorLabel = "", ""
	if m.followDetailNewest || m.DetailCursor < 0 || m.DetailCursor >= len(m.details) || m.details[m.DetailCursor].strip {
		return
	}
	row := m.details[m.DetailCursor]
	m.detailAnchor, m.detailAnchorLabel = row.source, row.label
}

// resolveDetailAnchor puts the cursor back on the anchored records line once
// Render has rebuilt the wrapped rows, or moves it to the newest line a following
// pane asked for. An anchor the new record no longer carries leaves the cursor to
// the ordinary clamp.
func (m *Model) resolveDetailAnchor() {
	following := m.followDetailNewest
	m.followDetailNewest = false
	anchor, label := m.detailAnchor, m.detailAnchorLabel
	m.detailAnchor, m.detailAnchorLabel = "", ""
	switch {
	case len(m.details) == 0:
		m.DetailCursor, m.DetailOffset = 0, 0
	case following:
		m.setDetailLineCursor(m.detailNewestRow())
	case anchor != "":
		for at, row := range m.details {
			if row.source != anchor {
				continue
			}
			if label != "" && row.label != label {
				continue
			}
			m.setDetailLineCursor(at)
			return
		}
	}
}

// selectionPage is how many lines a page key moves the selection details pane.
func (m *Model) selectionPage() int {
	if m.selectionRows <= 0 {
		return 1
	}
	return m.selectionRows
}

// moveSelection moves the selection details cursor by delta lines and scrolls
// it into view.
func (m *Model) moveSelection(delta int) {
	m.setSelectionCursor(m.SelectionCursor + delta)
}

// setSelectionCursor places the selection details cursor, clamped to the text the
// last frame measured, and keeps it visible.
func (m *Model) setSelectionCursor(at int) {
	if m.selectionLines <= 0 {
		m.SelectionCursor, m.SelectionOffset = 0, 0
		return
	}
	if at < 0 {
		at = 0
	}
	if at >= m.selectionLines {
		at = m.selectionLines - 1
	}
	m.SelectionCursor = at
	m.ensureSelectionCursor()
}

// ensureSelectionCursor scrolls the selection details pane so its cursor is in
// the visible window.
func (m *Model) ensureSelectionCursor() {
	rows := m.selectionRows
	if rows <= 0 {
		rows = 1
	}
	if m.SelectionCursor < m.SelectionOffset {
		m.SelectionOffset = m.SelectionCursor
	}
	if m.SelectionCursor >= m.SelectionOffset+rows {
		m.SelectionOffset = m.SelectionCursor - rows + 1
	}
	m.setSelectionOffset(m.SelectionOffset)
}

// setSelectionOffset places the selection details pane's first visible line,
// clamped to the content the last frame measured.
func (m *Model) setSelectionOffset(at int) {
	maxOffset := m.selectionLines - m.selectionRows
	if maxOffset < 0 {
		maxOffset = 0
	}
	if at < 0 {
		at = 0
	}
	if at > maxOffset {
		at = maxOffset
	}
	m.SelectionOffset = at
}

// selectionIdentity names the content the selection details pane is showing.
// A change means a new selection, so the pane starts at the top rather than
// keeping a scroll position from text that is no longer on screen.
func (m *Model) selectionIdentity() string {
	if m.DetailLogs {
		return fmt.Sprintf("logs\x00%s\x00%s\x00%d", m.SelectedKey(), m.LogName, m.LogCursor)
	}
	return fmt.Sprintf("records\x00%s\x00%d", m.SelectedKey(), m.DetailCursor)
}

// moveLogCursor moves the log pane's line cursor and scrolls to keep it visible.
//
// For a history the coordinate is counted back from the newest row; for a
// markdown report it is the file's own line order, header first. In both, down
// moves toward older or later lines and up toward newer or earlier ones.
func (m *Model) moveLogCursor(delta int) {
	if len(m.Log) == 0 {
		m.LogCursor, m.LogOffset = 0, 0
		return
	}
	m.LogCursor += delta
	if m.LogCursor < 0 {
		m.LogCursor = 0
	}
	if m.LogCursor >= len(m.Log) {
		m.LogCursor = len(m.Log) - 1
	}
	rows := m.logBody
	if rows <= 0 {
		rows = 1
	}
	if m.LogCursor < m.LogOffset {
		m.LogOffset = m.LogCursor
	}
	if m.LogCursor >= m.LogOffset+rows {
		m.LogOffset = m.LogCursor - rows + 1
	}
}

// setLogCursor places the log cursor and scrolls to keep it visible.
func (m *Model) setLogCursor(at int) { m.moveLogCursor(at - m.LogCursor) }

// logDataIndex is the row of Log the cursor is on.
func (m *Model) logDataIndex() int {
	if m.logTopDown() {
		return m.LogCursor
	}
	return len(m.Log) - 1 - m.LogCursor
}

// setLogDataIndex places the cursor on a row of Log and keeps it visible.
func (m *Model) setLogDataIndex(at int) {
	if len(m.Log) == 0 {
		m.LogCursor, m.LogOffset = 0, 0
		return
	}
	if at < 0 {
		at = 0
	}
	if at >= len(m.Log) {
		at = len(m.Log) - 1
	}
	target := at
	if !m.logTopDown() {
		target = len(m.Log) - 1 - at
	}
	if target != m.LogCursor {
		m.moveLogCursor(target - m.LogCursor)
		return
	}
	m.moveLogCursor(0)
}

// logBannerRows is how many rows at the top of the log pane are the instance's
// identity banner rather than its activity.
//
// A synthesised history log appends that banner LAST in its slice, deliberately,
// so that it reads first above the newest activity once the pane reverses the
// log. The banner is therefore the trailing run of the slice: the
// `=== instance … ===` marker, its `<field>: <value>` rows, and the blank line
// that separates them from the activity.
func (m *Model) logBannerRows() int {
	rows := 0
	for index := len(m.Log) - 1; index >= 0; index-- {
		text := m.Log[index]
		if isIdentityBannerLine(text) {
			rows++
			continue
		}
		if text == "" && rows > 0 {
			rows++ // the blank between the banner and the activity
		}
		break
	}
	if rows >= len(m.Log) {
		rows = len(m.Log) - 1
	}
	if rows < 0 {
		rows = 0
	}
	return rows
}

// isIdentityBannerLine reports one line of an instance banner: the
// `=== instance … ===` marker, or a `<field>: <value>` row. An activity row
// carries a timestamp and a payload, so it never matches.
func isIdentityBannerLine(text string) bool {
	if strings.HasPrefix(text, "=== instance ") && strings.HasSuffix(text, " ===") {
		return true
	}
	name, _, found := strings.Cut(text, ": ")
	if !found || name == "" {
		return false
	}
	for _, r := range name {
		if (r < 'a' || r > 'z') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

// logNewestCursor is the cursor coordinate of the line new rows arrive on: the
// newest activity row for a history, and the last row for a report read in file
// order.
//
// A history whose top rows are an identity banner keeps those rows out of it: the
// banner states who the instance was, and a new line is activity, so it lands
// below the banner rather than on it.
func (m *Model) logNewestCursor() int {
	if m.logTopDown() {
		return len(m.Log) - 1
	}
	return m.logBannerRows()
}

// logOffersFollow reports whether the cursor is at the top of the log's activity:
// on the newest row, or on the identity banner above it. Being on the banner is
// being as close to the newest line as the log allows, so the key is offered
// there and takes the newest row.
func (m *Model) logOffersFollow() bool {
	return len(m.Log) > 0 && m.LogCursor <= m.logNewestCursor()
}

// logAtNewest reports whether the cursor is on the line new rows arrive on.
func (m *Model) logAtNewest() bool {
	return len(m.Log) > 0 && m.LogCursor == m.logNewestCursor()
}

// adoptLog replaces the pane's rows without moving the cursor off the line it is
// reading. A following pane whose cursor was on the newest line takes the new
// newest line instead; a line the new rows no longer carry leaves the cursor on
// the clamp, because inventing a neighbour would be a second opinion about what
// the reader was reading.
func (m *Model) adoptLog(lines []string) {
	anchor, hadAnchor, oldIndex := "", false, 0
	if len(m.Log) > 0 && m.LogCursor >= 0 && m.LogCursor < len(m.Log) {
		oldIndex = m.logDataIndex()
		anchor, hadAnchor = m.Log[oldIndex], true
	}
	following := m.FollowLogs && m.logAtNewest()
	m.Log = lines
	switch {
	case len(m.Log) == 0:
		m.LogCursor, m.LogOffset = 0, 0
	case following:
		m.moveLogCursor(m.logNewestCursor() - m.LogCursor)
	case hadAnchor:
		if at := indexOfLineNear(m.Log, anchor, oldIndex); at >= 0 {
			m.setLogDataIndex(at)
			return
		}
		m.setLogDataIndex(m.logDataIndex())
	default:
		m.setLogDataIndex(m.logDataIndex())
	}
}

// indexOfLineNear finds want in lines, preferring the occurrence closest to near.
// A collection may repeat a line, so the nearest match keeps the cursor on the row
// it was reading instead of on an identical one further away.
func indexOfLineNear(lines []string, want string, near int) int {
	best, bestDistance := -1, 0
	for at, text := range lines {
		if text != want {
			continue
		}
		distance := at - near
		if distance < 0 {
			distance = -distance
		}
		if best < 0 || distance < bestDistance {
			best, bestDistance = at, distance
		}
	}
	return best
}

func style(text, escape string, enabled bool) string {
	if !enabled || escape == "" {
		return text
	}
	return escape + text + resetStyle
}

// usageStyle colours a percentage. It is a visual usage cue, not an alert.
func usageStyle(v *float64) string {
	switch {
	case v == nil:
		return ""
	case *v >= AlertPercent:
		return redStyle
	case *v >= WarnPercent:
		return yellowStyle
	default:
		return greenStyle
	}
}

// rowWorkflow is the workflow string a row displays. A caller that has not set
// one (a synthetic test row) falls back to its verdict; a real board row always
// carries the writer-read workflow record, including "not recorded".
func rowWorkflow(row Row) string {
	if strings.TrimSpace(row.Workflow) != "" {
		return row.Workflow
	}
	return verdictLabel(row.Verdict)
}

// workflowLabel fits the execution status into the fixed column. A suspended
// display carries the status and the first elapsed unit; the full elapsed time
// and a holding state stay in the record pane. A terminal display that cannot
// fit keeps its state and as much of the outcome as the column allows.
func workflowLabel(state string) string {
	if len(state) <= verdictWidth {
		return state
	}
	if strings.HasPrefix(state, "suspended ") {
		if fields := strings.Fields(state); len(fields) >= 2 {
			return fields[0] + " " + fields[1]
		}
		return "suspended"
	}
	if cut := strings.Index(state, " · "); cut > 0 {
		state = state[:cut]
		if len(state) <= verdictWidth {
			return state
		}
	}
	return state[:verdictWidth-1] + "…"
}

// workflowStyle is retained for the palette tests: the workflow column is
// coloured from the recorded execution status, not a liveness verdict.
func workflowStyle(status, outcome string) string {
	switch status {
	case "queued", "":
		return cyanStyle
	case "running":
		return greenStyle
	case "suspended":
		return yellowStyle
	case "terminal":
		// A terminal route is not actively running, so it is yellow even when
		// the outcome is delivered.
		return yellowStyle
	}
	return ""
}

// rowRequiresHuman reports whether a job row is waiting on a human: a recorded
// suspension for a decision, or a readable human escalation (usually an sq
// question suspension). Ordinary question/arbiter waits and other suspensions
// do not qualify.
func rowRequiresHuman(row Row) bool {
	if row.Completed() {
		return false
	}
	if row.SuspensionReason == "decision" {
		return true
	}
	return row.Escalation != nil
}

// verdictStyle colours a row by the verdict it reports. Only a working verdict
// is green; stalled is a measurement, not a fault, so it is yellow. A succeeded
// or closed task is finished, not running, so it is yellow too.
func verdictStyle(verdict string) string {
	switch verdict {
	case "working":
		return greenStyle
	case "stalled":
		return yellowStyle
	case "suspended":
		return yellowStyle
	case "succeeded":
		return yellowStyle
	case "closed":
		return yellowStyle
	case "queued":
		return cyanStyle
	case "failed":
		return redStyle
	case "dead":
		return redStyle
	case "unmeasured":
		return cyanStyle
	case "lease-pending":
		return cyanStyle
	default:
		return ""
	}
}

// verdictLabel renders a verdict or route status for the column. The writer's
// vocabulary is `lease-pending`; the display states `lease pending`.
func verdictLabel(verdict string) string {
	if verdict == "lease-pending" {
		return "lease pending"
	}
	return verdict
}

// workflowLetter is the ST cell and its colour. The writer's execution status
// is the authority; the queue row supplies the admission phase when no workflow
// exists. An active Sassaby @control state marks a running execution as
// pause-requested (pr), paused (p) or resume-requested (rr). One letter is
// chosen in this order: queued, suspended, terminal, active control state,
// running authoring, running holding, running work, unknown.
func workflowLetter(row Row) (string, string) {
	status := row.WorkflowStatus
	if status == "" {
		status = row.QueueStatus
	}
	switch status {
	case "queued":
		return "q", cyanStyle
	case "suspended":
		return render.SuspensionCode(row.SuspensionReason), yellowStyle
	case "terminal":
		return "t", yellowStyle
	case "running":
		// A paused instance stops making progress, so its liveness verdict may
		// say stalled; the recorded control state is still the execution mode
		// the operator set. Dead or failed still wins because there is no
		// running execution to pause or resume.
		if row.Verdict != "dead" && row.Verdict != "failed" {
			if code := render.ControlCode(row.ControlState); code != "" {
				return code, yellowStyle
			}
		}
		// A running workflow record is not proof of execution: the graph treats
		// only liveness verdict working as actively running, so the status cell
		// must not claim executing when the liveness row says dead, stalled,
		// suspended or unmeasured.
		if row.Verdict != "" && row.Verdict != "working" {
			return "?", nonRunningTone(row.Verdict)
		}
		if row.Kind == "author" {
			return "r", greenStyle
		}
		if row.StateKind == "holding" {
			return "h", cyanStyle
		}
		return "x", ""
	}
	// A leaf with no workflow still carries a verdict. Use it only for the
	// statuses it can classify; an unreadable or unmeasured row stays unknown.
	switch row.Verdict {
	case "queued":
		return "q", cyanStyle
	case "suspended":
		return render.SuspensionCode(row.SuspensionReason), yellowStyle
	case "lease-pending":
		return render.SuspensionCode("lease"), yellowStyle
	case "succeeded":
		return "t", yellowStyle
	case "closed":
		return "t", yellowStyle
	case "working":
		if code := render.ControlCode(row.ControlState); code != "" {
			return code, yellowStyle
		}
		return "x", ""
	case "stalled":
		if code := render.ControlCode(row.ControlState); code != "" {
			return code, yellowStyle
		}
		return "?", nonRunningTone(row.Verdict)
	case "dead":
		return "?", nonRunningTone(row.Verdict)
	}
	return "?", yellowStyle
}

// nonRunningTone keeps the liveness verdict's colour when a stale running
// workflow cannot be shown as executing: dead/failed is red, stalled/suspended
// yellow, and unmeasured or queued informational cyan.
func nonRunningTone(verdict string) string {
	if tone := verdictStyle(verdict); tone != "" {
		return tone
	}
	return yellowStyle
}

// headerRow joins the three column cells of the header band. Each cell is
// already exactly its column width; colour is applied per cell so a gauge keeps
// its own usage colour independently of its neighbours.
func headerRow(first, second, third, firstStyle, secondStyle, thirdStyle string, colour bool) string {
	return style(first, firstStyle, colour) + paneDivider(" | ", colour) +
		style(second, secondStyle, colour) + paneDivider(" | ", colour) +
		style(third, thirdStyle, colour)
}

// paneDivider renders a vertical pane separator in the title bar's black-on-cyan
// style so the column boundaries read continuously from the headings through
// the body. Without colour it is the plain separator.
func paneDivider(text string, colour bool) string {
	return style(text, titleBarStyle, colour)
}

// titleBarRow renders one header row as a single continuous title bar: black
// text on a cyan background across every cell and divider.
//
// One style covers the whole row, so no two cells can come out different
// colours. Focus is not marked on the bar — an attribute that changes the text
// colour would break the one thing the bar is for — and is reported by the
// control legend instead.
func titleBarRow(cells []string, colour bool) string {
	row := strings.Join(cells, " | ")
	if !colour {
		return row
	}
	return titleBarStyle + row + resetStyle
}

// columnWidths splits the screen into its three columns. At a width that fits
// them, each is a third; below that the job list keeps its minimum and the centre
// and details share the rest. Two " | " dividers separate the columns.
func columnWidths(width int) (left, center, right int) {
	usable := width - 6
	left = usable / 3
	if left < minJobsWidth {
		left = minJobsWidth
	}
	center = (width - left - 6) / 2
	right = width - left - 6 - center
	return left, center, right
}

// titleText renders the view title, plus the style that marks stale data.
func (m *Model) titleText() (string, string) {
	state := "loading"
	if !m.ReadAt.IsZero() {
		state = "read " + m.ReadAt.UTC().Format("15:04:05 UTC")
	}
	if m.Err != "" {
		if !m.ReadAt.IsZero() {
			state = "STALE read " + m.ReadAt.UTC().Format("15:04:05 UTC") + "; refresh failed: " + clean(m.Err)
		} else {
			state = "registry unavailable: " + clean(m.Err)
		}
	}
	escape := boldStyle + cyanStyle
	if m.Err != "" {
		escape = boldStyle + yellowStyle
	}
	return "ORIBI · root: " + value(m.Root) + " · " + state, escape
}

// tally counts the verdicts, so the band states the shape of the fleet without
// the reader counting rows.
func (m *Model) tally() string {
	if len(m.Rows) == 0 {
		return "no live instances"
	}
	counts := map[string]int{}
	for _, row := range m.Rows {
		counts[row.Verdict]++
	}
	// A finished or suspended route — succeeded, closed, suspended — is not live;
	// it stays on the board until the operator acknowledges it.
	live := len(m.Rows) - counts["suspended"] - counts["succeeded"] - counts["closed"] - counts["queued"] - counts["failed"]
	parts := []string{fmt.Sprintf("%d live", live)}
	if counts["succeeded"] > 0 {
		parts = append(parts, fmt.Sprintf("%d succeeded", counts["succeeded"]))
	}
	if counts["closed"] > 0 {
		parts = append(parts, fmt.Sprintf("%d closed", counts["closed"]))
	}
	if counts["suspended"] > 0 {
		parts = append(parts, fmt.Sprintf("%d suspended", counts["suspended"]))
	}
	for _, verdict := range []string{"working", "stalled", "dead", "unmeasured", "lease-pending", "queued", "failed"} {
		if counts[verdict] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[verdict], verdictLabel(verdict)))
		}
	}
	return strings.Join(parts, " · ")
}

// showAgentTotals reports whether the pane can carry AGENTS and WALL while
// keeping at least keyFloor columns for the key. At 160 columns it cannot; from
// about 273 columns it can.
func showAgentTotals(left int) bool {
	fixed := verdictWidth + idleWidth + stepWidth + ttokWidth + toolWidth + costWidth + agentsWidth + wallWidth + 8
	return left-fixed >= keyFloor
}

// keyWidth is the room left for the instance key once the fixed columns are
// placed.
func keyWidth(left int) int {
	width := left - verdictWidth - idleWidth - stepWidth - ttokWidth - toolWidth - costWidth - 6
	if showAgentTotals(left) {
		width -= agentsWidth + wallWidth + 2
	}
	if width < 8 {
		return 8
	}
	return width
}

// columnHeading is the job list's heading row, aligned with the body columns.
func columnHeading(left int) string {
	heading := line("WORKFLOW", verdictWidth) + " " + line("IDLE", idleWidth) + " " +
		line("STEP", stepWidth) + " " + line(textwidth.PadLeft("TTOK", ttokWidth), ttokWidth) + " " +
		line(textwidth.PadLeft("TOOL", toolWidth), toolWidth) + " " +
		line(textwidth.PadLeft("COST", costWidth), costWidth) + " "
	if showAgentTotals(left) {
		heading += line(textwidth.PadLeft("AGENTS", agentsWidth), agentsWidth) + " " +
			line(textwidth.PadLeft("WALL", wallWidth), wallWidth) + " "
	}
	return heading + line("KEY", keyWidth(left))
}

// columns renders one job line.
//
// An absent idle or step reads as a dash, exactly as the console view prints
// it, so the two views never describe the same instance differently. The step
// keeps its tail when it must be elided, so `…-check-blue` still says which
// gate ran. The measured-use cells are right aligned so a shorter count never
// shifts its neighbours, and an unreadable log reads as a dash rather than a
// zero.
func columns(row Row, left int, now time.Time) string {
	return line(orDash(workflowLabel(rowWorkflow(row))), verdictWidth) + " " + line(orDash(row.Idle), idleWidth) + " " +
		padEllipsisTail(orDash(row.Step), stepWidth) + " " + usageColumns(row.Usage, left, now) + " " +
		keyCell(row.Key, keyWidth(left))
}

// usageColumns renders the measured-use cells: total tokens, tool calls and
// cost. A cost priced from the catalog rather than reported by the provider
// carries a star, so an estimate is never read as a measured charge.
func usageColumns(usage *JobUsage, left int, now time.Time) string {
	tokens, tools, cost, agents, wall := "-", "-", "-", "-", "-"
	if usage != nil {
		tokens = tokenCount(usage.TotalTokens)
		tools = strconv.Itoa(usage.ToolCalls)
		agents = strconv.Itoa(usage.Agents)
		elapsed := usage.Wall
		if usage.Running && !usage.WallAt.IsZero() && now.After(usage.WallAt) {
			elapsed += now.Sub(usage.WallAt)
		}
		wall = compactWall(elapsed)
		if usage.CostUSD != nil {
			cost = fmt.Sprintf("$%.2f", *usage.CostUSD)
			if usage.CostEstimated {
				cost += "*"
			}
		}
	}
	out := line(textwidth.PadLeft(tokens, ttokWidth), ttokWidth) + " " +
		line(textwidth.PadLeft(tools, toolWidth), toolWidth) + " " +
		line(textwidth.PadLeft(cost, costWidth), costWidth)
	if showAgentTotals(left) {
		out += " " + line(textwidth.PadLeft(agents, agentsWidth), agentsWidth) + " " +
			line(textwidth.PadLeft(wall, wallWidth), wallWidth)
	}
	return out
}

// compactWall renders a summed wall time in one fixed-width cell.
func compactWall(d time.Duration) string {
	if d <= 0 {
		return "0"
	}
	total := int64(d / time.Second)
	hours := total / 3600
	minutes := (total % 3600) / 60
	seconds := total % 60
	switch {
	case total < 60:
		return fmt.Sprintf("%ds", total)
	case total < 3600:
		return fmt.Sprintf("%dm%02ds", minutes, seconds)
	case total < 100*3600:
		return fmt.Sprintf("%dh%02dm%02ds", hours, minutes, seconds)
	case total < 100*24*3600:
		return fmt.Sprintf("%dd%02dh%02dm", hours/24, hours%24, minutes)
	default:
		return fmt.Sprintf("%dd", hours/24)
	}
}

// tokenCount renders a token total compactly: the column has a fixed width, and
// a raw count would push every column after it out of line.
func tokenCount(n int64) string {
	switch {
	case n < 0:
		return "-"
	case n < 1_000:
		return strconv.FormatInt(n, 10)
	case n < 1_000_000:
		return decimalUnit(float64(n)/1_000, "K")
	case n < 1_000_000_000:
		return decimalUnit(float64(n)/1_000_000, "M")
	default:
		return decimalUnit(float64(n)/1_000_000_000, "G")
	}
}

// decimalUnit prints one decimal place and drops a trailing zero, so 12.0K reads
// 12K.
func decimalUnit(value float64, unit string) string {
	return strings.TrimSuffix(strconv.FormatFloat(value, 'f', 1, 64), ".0") + unit
}

// keyCell fits the instance key, keeping its tail: the issue number is the part
// that tells two keys apart, so a narrow pane must not cut it off.
func keyCell(key string, width int) string {
	return padEllipsisTail(clean(key), width)
}

// orDash renders an absent field as a dash.
func orDash(text string) string {
	if strings.TrimSpace(text) == "" {
		return "-"
	}
	return text
}

// headerBand renders exactly HeaderBandRows lines. Row 1 is the title, rows 2-7
// are split into the three columns, row 8 is the Workflows/Escalations tab
// layer, and row 9 is the panes' title bar.
func (m *Model) headerBand(width, left, center, right int, stats hostStats, sampler *hostSampler, now time.Time, colour bool) []string {
	title, titleStyle := m.titleText()
	cpu, swap := "", ""
	if stats.CPUWarming {
		cpu = "warming up"
	}
	if stats.SwapKnown && stats.SwapTotal == 0 {
		swap = "no swap configured"
	}
	// Each chart states its scale in its label, so a height can be read as a value.
	process := "Processes unavailable"
	if stats.Processes != nil {
		process = fmt.Sprintf("Processes %d/%d (5s)", *stats.Processes, int(processCeiling))
	}
	load := "Load unavailable"
	if stats.Load != nil {
		load = fmt.Sprintf("Load %.1f/%.1f/%.1f /%d (5s)", stats.Load[0], stats.Load[1], stats.Load[2], cpuCount())
	}
	disk := "Disk unavailable"
	if stats.Disk != nil {
		disk = fmt.Sprintf("Disk %.1f avgq (5s)", math.Floor(*stats.Disk*10)/10)
	}
	// "Net", not "TCP": /proc/net/dev counts every byte on the interface, so the
	// band is a link total and naming a protocol would claim more than the source
	// says. The label carries its unit and the scale it is drawn against, like
	// every other chart.
	network := "Net KB/s unavailable"
	if kbs, ok := sampler.lastNetwork(); ok {
		network = fmt.Sprintf("Net %d/%d KB/s (10s)", int(kbs), networkCeilingKB)
	}
	// Each pane's shared label column is only as wide as that pane's longest
	// label, so every graph starts as far left as the text allows.
	leftLabels := []string{"CPU", "Memory", "Swap", process, load, network}
	centerLabels := []string{"Disk /" + strconv.Itoa(int(diskQueueCeiling)), disk}
	for _, label := range filesystemLabels {
		centerLabels = append(centerLabels, label)
	}
	leftStart := chartLabelWidthFor(left, leftLabels)
	centerStart := chartLabelWidthFor(center, centerLabels)
	// Row 7 is the panes' title bar: one continuous inverse bar across the whole
	// screen, with each pane's heading inside it. The records pane is itself split,
	// so its heading and the description column's heading sit in their own cells.
	// The bar is an SGR attribute, so it is gated on colour exactly as the
	// selection marker is.
	blank := func(width int) string { return line("", width) }
	titleBar := []string{
		line("ST", statusWidth) + columnHeading(left-statusWidth),
		line(m.detailsHeading(), center),
		line("SELECTION DETAILS", right),
	}
	if m.Assistant != nil {
		titleBar = []string{line("AI ASSISTANT", width)}
	} else if m.DecisionActions != nil || m.DecisionPrompt != nil {
		titleBar = []string{line("DECISION ACTIONS", width)}
	} else if m.QuestionsOpen {
		titleBar = []string{line("ESCALATIONS / QUESTIONS", width)}
	}
	questionTally := m.questionTallyCell(right, colour)
	return []string{
		style(line(title, width), titleStyle, colour),
		headerRow(metricAt("CPU", stats.CPU, cpu, left, leftStart), metricAt(filesystemLabels[0], stats.Filesystems[0], "", center, centerStart), questionTally, usageStyle(stats.CPU), usageStyle(stats.Filesystems[0]), "", colour),
		headerRow(metricAt("Memory", stats.Memory, "", left, leftStart), metricAt(filesystemLabels[1], stats.Filesystems[1], "", center, centerStart), blank(right), usageStyle(stats.Memory), usageStyle(stats.Filesystems[1]), "", colour),
		headerRow(metricAt("Swap", stats.Swap, swap, left, leftStart), metricAt(filesystemLabels[2], stats.Filesystems[2], "", center, centerStart), blank(right), usageStyle(stats.Swap), usageStyle(stats.Filesystems[2]), "", colour),
		headerRow(historyLineAt(process, sampler.processes, now, left, leftStart, processCeiling, historyInterval), diskQueueMetricAt("Disk", stats.Disk, center, centerStart), blank(right), cyanStyle, cyanStyle, "", colour),
		headerRow(historyLineAt(load, sampler.loads, now, left, leftStart, float64(cpuCount()), historyInterval), historyLineAt(disk, sampler.disks, now, center, centerStart, 0, historyInterval), blank(right), cyanStyle, cyanStyle, "", colour),
		// The machine-total byte band: full left third, its own ten-second cadence
		// and fixed scale, so a column's height is a rate. The third column carries
		// the live tally and nothing else, so the fleet's size is read at the edge
		// of the band rather than under the filesystem gauges.
		headerRow(historyLineAt(network, sampler.nets, now, left, leftStart, networkCeilingKB, networkInterval), blank(center), line(m.tally(), right), cyanStyle, "", cyanStyle, colour),
		m.tabsRow(width, colour),
		titleBarRow(titleBar, colour),
	}
}

// Frame renders one frame from a fresh host sample.
//
// It exists so a caller outside an interactive session — a review, a CI check —
// can see and diff the real layout rather than a hand-built approximation of it.
func (m *Model) Frame(width, height int, colour bool) string {
	sampler := &hostSampler{}
	now := time.Now()
	stats := sampler.sample()
	sampler.recordHistory(stats, now)
	return m.Render(width, height, stats, sampler, now, colour)
}

// Render draws the whole screen.
func (m *Model) Render(width, height int, stats hostStats, sampler *hostSampler, now time.Time, colour bool) string {
	if width < MinimumWidth {
		return line(WidthNotice, width)
	}
	if height < MinimumHeight {
		return line(fmt.Sprintf("oribi TUI requires at least %d rows (current %d)", MinimumHeight, height), width)
	}
	left, center, right := columnWidths(width)
	lines := m.headerBand(width, left, center, right, stats, sampler, now, colour)

	rows := height - HeaderBandRows - 1
	// Build the entries before either body: Enter in the questions view selects a
	// row by index, and the runner must see the same key the board last drew.
	selectedKey := m.selectedEntryKey()
	m.entries = m.flatten(left, now)
	m.restoreSelected(selectedKey)
	if m.Assistant != nil {
		lines = append(lines, m.assistantBody(width, rows, colour)...)
		lines = append(lines, line(m.hintBar(), width))
		return strings.Join(lines, "\r\n")
	}
	if m.DecisionActions != nil {
		lines = append(lines, m.decisionActionsBody(width, rows, colour)...)
		lines = append(lines, line(m.hintBar(), width))
		return strings.Join(lines, "\r\n")
	}
	if m.DecisionPrompt != nil {
		lines = append(lines, m.decisionPromptBody(width, rows, colour)...)
		lines = append(lines, line(m.hintBar(), width))
		return strings.Join(lines, "\r\n")
	}
	if m.QuestionsOpen {
		lines = append(lines, m.questionsBody(width, rows, now, colour)...)
		lines = append(lines, line(m.hintBar(), width))
		return strings.Join(lines, "\r\n")
	}
	// The right side is split: the records on top, the log below it. The log gets a
	// third of the body, never fewer than its heading and one line, and leaves the
	// records enough for their own rows plus a line.
	logRows := rows / 3
	if logRows < 2 {
		logRows = 2
	}
	if logRows > rows-3 {
		logRows = rows - 3
	}
	if logRows < 0 {
		logRows = 0
	}
	detailRows := rows - logRows
	if logRows > 0 {
		detailRows--
	}
	if detailRows < 1 {
		detailRows = 1
	}
	// Keep the cursor on the job it is on. The rows are rebuilt every frame, and a
	// job that appeared above the selection would otherwise take the index and
	// move the cursor to a different line.
	m.paneRows = detailRows
	if m.paneRows < 1 {
		m.paneRows = 1
	}
	m.reconcile(rows)
	// The graphic lays out to one column less than the right column so a
	// scrollbar cell can be appended without wrapping the diagram.
	graphWidth := right - 1
	if graphWidth < 1 {
		graphWidth = 1
	}
	m.syncGraph(graphWidth, now)

	// The scrollbar is the record column's last cell when the record outgrows the
	// pane. Measure at the full width first; when the bar is needed, re-wrap one
	// column narrower. The narrower width can only add lines, so the decision
	// stands.
	recordWidth := center
	details := wrapLabelled(m.paneLines(), recordWidth)
	scrollbar := len(details) > m.paneRows
	if scrollbar {
		recordWidth = center - 1
		details = wrapLabelled(m.paneLines(), recordWidth)
	}
	m.details = details
	m.detailLines = len(details)
	m.resolveDetailAnchor()
	maxDetail := len(details) - m.paneRows
	if maxDetail < 0 {
		maxDetail = 0
	}
	if m.DetailOffset > maxDetail {
		m.DetailOffset = maxDetail
	}

	// A log that shrank under the scroll position leaves the pane on the last row
	// rather than on blank space.
	if m.LogOffset >= len(m.Log) {
		m.LogOffset = len(m.Log) - 1
	}
	if m.LogOffset < 0 {
		m.LogOffset = 0
	}
	// The log's cursor lives in the same coordinate as its scroll, so the pane's
	// last frame states how many lines it may move within.
	m.logBody = logRows - 1
	if m.logBody < 1 {
		m.logBody = 1
	}
	if m.LogCursor >= len(m.Log) {
		m.LogCursor = len(m.Log) - 1
	}
	if m.LogCursor < 0 {
		m.LogCursor = 0
	}
	if m.DetailCursor >= len(details) {
		m.DetailCursor = len(details) - 1
	}
	if m.DetailCursor < 0 {
		m.DetailCursor = 0
	}
	// The details column follows the centre pane's last selection: the records
	// cursor's description, or the selected log line and its recorded fields.
	// When it outgrows the body it gets a scrollbar in its last cell, so the
	// content is wrapped one narrower to make room for the bar.
	selectionWidth := right
	// The column describes the centre selection, and a read can add lines to that
	// description. While the centre selection itself has not changed, hold the
	// cursor on its own line: anchoring on an index would carry the reader to a
	// different field when a line appears above it.
	identity := m.selectionIdentity()
	selectionAnchor := ""
	if identity == m.selectionTextFor && m.SelectionCursor >= 0 && m.SelectionCursor < len(m.selectionText) {
		selectionAnchor = m.selectionText[m.SelectionCursor]
	}
	selection := m.detailsColumn(selectionWidth, now, colour)
	selectionScrollbar := len(selection) > rows
	if selectionScrollbar {
		selectionWidth = right - 1
		selection = m.detailsColumn(selectionWidth, now, colour)
	}
	m.selectionRows = rows
	m.selectionLines = len(selection)
	if m.SelectionCursor >= m.selectionLines {
		m.SelectionCursor = m.selectionLines - 1
	}
	if m.SelectionCursor < 0 {
		m.SelectionCursor = 0
	}
	if selectionAnchor != "" {
		if at := indexInStripped(selection, selectionAnchor, m.SelectionCursor); at >= 0 {
			m.setSelectionCursor(at)
		}
	}
	m.selectionText, m.selectionTextFor = strippedLines(selection), identity
	m.ensureSelectionCursor()
	selectionBarStart, selectionBarSize := 0, 0
	if selectionScrollbar {
		selectionBarStart, selectionBarSize = scrollThumb(rows, len(selection), m.SelectionOffset)
	}
	barStart, barSize := 0, 0
	if scrollbar {
		barStart, barSize = scrollThumb(m.paneRows, m.detailLines, m.DetailOffset)
	}
	for index := 0; index < rows; index++ {
		// The job list spans the whole left column, whatever the right side is
		// doing: the log pane's rows must not blank it beside them.
		position := m.ListOffset + index
		jobLine := line("", left)
		extraRow := false
		if position < len(m.entries) {
			visible := m.entries[position]
			if visible.divider {
				jobLine = line(strings.Repeat("─", left), left)
			} else if visible.summary {
				jobLine = style(line(strings.Repeat(" ", statusWidth)+visible.text, left), visible.tone, colour)
			} else {
				prefix := line(visible.status, statusWidth)
				rest := line(visible.text, left-statusWidth)
				if position == m.Selected {
					// Brackets mark the selection whether or not this pane holds the
					// cursor; inverse is only the cursor. The opening bracket takes
					// the status pad, so the text keeps its column. The closing one
					// follows the last non-space character, so a wide pane does not
					// leave it stranded at the far edge. A row that fills the column
					// takes the divider's leading space for the bracket: the full
					// key stays readable and the row keeps its width.
					prefix = line(visible.status, statusWidth-1) + "["
					available := left - statusWidth
					content := strings.TrimRight(visible.text, " ")
					if displayWidth(content) >= available {
						content = line(content, available)
						rest = content + "]"
						extraRow = true
					} else {
						rest = line(content+"]", available)
					}
				}
				switch {
				// A row waiting on a human is one alert bar across the whole line,
				// with the same white-on-red style as the Escalations/Decisions
				// tally counters. While the job-list cursor is on it, fg and bg
				// are reversed so the cursor is visible inside the highlight.
				case rowRequiresHuman(m.Rows[rowOf(m, visible.key)]):
					if position == m.Selected && m.Focus == FocusJobs {
						jobLine = style(prefix+rest, alertCursorStyle, colour)
					} else {
						jobLine = style(prefix+rest, alertStyle, colour)
					}
				// Exactly one pane shows the cursor: the one with focus.
				case position == m.Selected && m.Focus == FocusJobs:
					// One surface: the status cell is inside the cursor row too.
					jobLine = style(prefix+rest, selectStyle, colour)
				case position == m.Selected:
					// The bracketed selection stays bright white while the cursor is
					// in another pane.
					jobLine = style(prefix+rest, selectionStyle, colour)
				default:
					// Colour belongs to the row, not to the cursor's location: moving
					// the cursor to another pane leaves every unselected job's status
					// and verdict colours intact.
					escape := verdictStyle(m.Rows[rowOf(m, visible.key)].Verdict)
					jobLine = style(prefix, visible.tone, colour) + style(rest, escape, colour)
				}
			}
		}

		var centerText string
		switch {
		case logRows > 0 && index == detailRows:
			// The log pane's title bar, in the same black-on-cyan band as every
			// other pane heading.
			centerText = bar(m.logHeading(center), center, colour)
		case logRows > 0 && index > detailRows:
			// A markdown log is a report: it reads top-to-bottom, header first.
			// Every other log is a history: the newest row is the top of the pane.
			logIndex := len(m.Log) - 1 - m.LogOffset - (index - detailRows - 1)
			if m.logTopDown() {
				logIndex = m.LogOffset + (index - detailRows - 1)
			}
			text := ""
			if logIndex >= 0 && logIndex < len(m.Log) {
				text = m.Log[logIndex]
			} else if index == detailRows+1 && len(m.Log) == 0 && !m.LogPending && m.LogName != "" {
				text = noRowsText
			}
			switch {
			case len(m.Log) > 0 && m.Focus == FocusLogs &&
				m.LogOffset+(index-detailRows-1) == m.LogCursor:
				// The cursor is one surface: the line drops the jq palette, because
				// colours inside an inverse line made the highlight look ragged
				// rather than selected.
				centerText = style(line(text, center), m.logCursorStyle(), colour)
			case text == noRowsText:
				centerText = line(text, center)
			default:
				centerText = logLine(text, center, colour)
			}
		default:
			// Fit first, then style: line() sanitises control characters, which
			// would strip an escape sequence applied before it.
			record := line("", recordWidth)
			at := m.DetailOffset + index
			if at < len(details) {
				if details[at].strip {
					record = m.logStrip(recordWidth, colour)
				} else {
					record = line(details[at].text, recordWidth)
					// A row carries its own label only when it is the first
					// physical row of a non-indented source line. An indented
					// section row and the continuation of a wrapped value have no
					// label, so their first token is a value rather than a key.
					first := at == 0 || details[at-1].line != details[at].line
					label := first && details[at].text != "" && details[at].text[0] != ' '
					historyMark := strings.HasPrefix(details[at].source, " ") && m.detailLabel(m.details) == "history"
					// The cursor belongs to the logical line, not to one of its
					// rows: a wrapped line is selected in full, bracketed from its
					// first row's indent to its last row's end. The bracket stays
					// when the cursor moves to another pane; inverse is only the
					// cursor.
					start, end := detailSpan(details, at)
					selected := m.DetailCursor >= start && m.DetailCursor <= end
					// The history cursor marks the node, the way the strip marks a
					// chosen collection: the row's own instance when the row is the
					// node, or the server the arrows walked to. Marking the whole line
					// would say a line is one choice when it is several.
					if selected && historyMark {
						record = markHistoryNode(record, m.historyNodeLabel())
					}
					switch {
					case selected && m.Focus == FocusDetails:
						// The cursor is one surface: the line drops the jq palette,
						// because colours inside an inverse line made the highlight
						// look ragged rather than selected.
						record = style(record, m.detailCursorStyle(), colour)
					case selected && historyMark:
						record = style(record, selectionStyle, colour)
					case colour:
						record = recordColour(record, label)
					}
				}
			}
			if scrollbar {
				record += scrollbarCell(index, barStart, barSize)
			}
			centerText = padVisible(record, center)
		}
		rightText := ""
		at := m.SelectionOffset + index
		if at < len(selection) {
			rightText = selection[at]
		}
		divider := paneDivider(" | ", colour)
		if extraRow {
			divider = paneDivider("| ", colour)
		}
		rightCell := line(rightText, selectionWidth)
		if (m.DetailLogs || m.analysisShown() || m.graphShown()) && colour {
			// The details and the analysis are already styled; line() sanitises
			// control characters and would strip the escapes, leaving their text
			// behind. fit them first, then pad the visible cells.
			rightCell = padVisible(rightText, selectionWidth)
		}
		if m.Focus == FocusSelection && at == m.SelectionCursor && at < len(selection) {
			// The cursor is one surface: drop the JSON palette and invert the
			// whole line, the way the log pane does.
			rightCell = style(line(textwidth.StripANSI(rightText), selectionWidth), selectStyle, colour)
		}
		if selectionScrollbar {
			rightCell += scrollbarCell(index, selectionBarStart, selectionBarSize)
		}
		lines = append(lines, jobLine+divider+centerText+paneDivider(" | ", colour)+rightCell)
	}

	lines = append(lines, line(m.hintBar(), width))
	return strings.Join(lines, "\r\n")
}

// hintBar says what the keys do where the cursor is. Every pane moves and pages;
// only the collection strip chooses a collection, and the details cursor must
// be on that row. The two legends are not keys, so they stay wherever the cursor is.
func (m *Model) hintBar() string {
	if m.Assistant != nil {
		return m.assistantHintBar()
	}
	if m.DecisionPrompt != nil {
		return m.decisionPromptHintBar()
	}
	if m.DecisionActions != nil {
		return m.decisionActionsHintBar()
	}
	if m.Focus == FocusTabs {
		if m.QuestionsOpen {
			return "tabs | ←/→ switch · ^W workflows · ^E escalations · Tab→current · ⇧Tab→detail · q quit"
		}
		return "tabs | ←/→ switch · ^W workflows · ^E escalations · Tab→jobs · ⇧Tab→selection · q quit"
	}
	if m.QuestionsOpen {
		return m.questionHintBar()
	}
	if m.AnswerPrompt != nil {
		return fmt.Sprintf("answer ticket %d: %s▌ · Enter submit · Esc cancel", m.AnswerPrompt.Ticket, m.AnswerPrompt.Text)
	}
	if m.RemovePrompt != "" {
		return "remove " + m.RemoveLink + "/" + m.RemovePrompt + "? y/n · q quit"
	}
	const legends = "·=no sample · [brackets]=selection"
	// `r` is remove only on a completed job line and resume only on an open
	// paused job line; `R` is always refresh.
	refresh := " · R refresh · q quit"
	if m.CanRemove() {
		refresh = " · r)emove · R refresh · q quit"
	}
	control := ""
	if m.CanPause() {
		control += " · p)ause"
	}
	if m.CanResume() {
		control += " · r)esume"
	}
	escalations := " · e)questions"
	answer := ""
	if m.CanAnswer() {
		answer = " · a)nswer"
	}
	notice := ""
	if m.RemoveNotice != "" {
		notice = " · " + m.RemoveNotice
	} else if m.AnswerNotice != "" {
		notice = " · " + m.AnswerNotice
	} else if m.ControlNotice != "" {
		notice = " · " + m.ControlNotice
	}
	// Follow is named only where it works: the newest line of the pane holding the
	// cursor. A key that would do nothing is not offered, so its absence is the
	// signal that the cursor is not on the newest entry.
	follow := ""
	switch {
	case m.Focus == FocusDetails && m.detailAtNewest():
		follow = " · f)ollow"
		if m.FollowDetails {
			follow = " · f)ollow=on"
		}
	case m.Focus == FocusLogs && m.logOffersFollow():
		follow = " · f)ollow"
		if m.FollowLogs {
			follow = " · f)ollow=on"
		}
	}
	switch m.Focus {
	case FocusTabs:
		return "tabs | ←/→ switch · ^W workflows · ^E escalations · Tab→jobs · ⇧Tab→selection · q quit"
	case FocusDetails:
		return legends + " | ↑/↓ · PgUp/Dn page · Home/End · ←/→ log" + follow + " · Tab→selection" + escalations + refresh + answer + notice
	case FocusLogs:
		return legends + " | ↑/↓ · PgUp/Dn page · ←/→ log · Home/End" + follow + " · Tab→details" + escalations + refresh + answer + notice
	case FocusSelection:
		return legends + " | ↑/↓ · PgUp/Dn page · Home/End · ⇧Tab→details" + escalations + refresh + answer + notice
	}
	return legends + " | ↑/↓ · PgUp/Dn page · Home/End · Tab→logs · t)ext · g)raphic" + escalations + refresh + answer + control + notice
}

// reconcile keeps the selection and the job list scroll inside the visible window.
// strippedLines is lines with every escape sequence removed, so the selection
// column can be anchored on what it says rather than on how it is coloured.
func strippedLines(lines []string) []string {
	out := make([]string, len(lines))
	for at, text := range lines {
		out[at] = textwidth.StripANSI(text)
	}
	return out
}

// indexInStripped finds want in lines ignoring their styling, preferring the
// occurrence closest to near.
func indexInStripped(lines []string, want string, near int) int {
	best, bestDistance := -1, 0
	for at, text := range lines {
		if textwidth.StripANSI(text) != want {
			continue
		}
		distance := at - near
		if distance < 0 {
			distance = -distance
		}
		if best < 0 || distance < bestDistance {
			best, bestDistance = at, distance
		}
	}
	return best
}

// moveJobSelection moves the job-list cursor by delta selectable rows, skipping
// the group divider. Fewer than delta rows remaining stops on the last job.
func (m *Model) moveJobSelection(delta int) {
	if len(m.entries) == 0 || delta == 0 {
		return
	}
	step := 1
	if delta < 0 {
		step = -1
		delta = -delta
	}
	index := m.Selected
	if index < 0 || index >= len(m.entries) || !m.entries[index].selectable() {
		m.setJobSelectionEdge(delta < 0)
		index = m.Selected
	}
	for delta > 0 {
		next := index + step
		for next >= 0 && next < len(m.entries) && !m.entries[next].selectable() {
			next += step
		}
		if next < 0 || next >= len(m.entries) {
			break
		}
		index = next
		delta--
	}
	m.Selected = index
}

// setJobSelectionEdge puts the job-list cursor on the first or last selectable
// row, skipping the group divider and subtotal lines.
func (m *Model) setJobSelectionEdge(last bool) {
	if len(m.entries) == 0 {
		m.Selected = 0
		return
	}
	if last {
		for index := len(m.entries) - 1; index >= 0; index-- {
			if m.entries[index].selectable() {
				m.Selected = index
				return
			}
		}
	}
	for index := 0; index < len(m.entries); index++ {
		if m.entries[index].selectable() {
			m.Selected = index
			return
		}
	}
}

// selectableEntryNear returns the nearest selectable job entry from index,
// preferring later rows before earlier ones.
func (m *Model) selectableEntryNear(index int) int {
	if len(m.entries) == 0 {
		return 0
	}
	if index < 0 {
		index = 0
	}
	if index >= len(m.entries) {
		index = len(m.entries) - 1
	}
	for at := index; at < len(m.entries); at++ {
		if m.entries[at].selectable() {
			return at
		}
	}
	for at := index - 1; at >= 0; at-- {
		if m.entries[at].selectable() {
			return at
		}
	}
	return index
}

// restoreSelected puts the cursor back on key after the rows were rebuilt. A job
// the new rows no longer carry leaves the cursor to reconcile's clamp.
func (m *Model) restoreSelected(key string) {
	if key == "" {
		return
	}
	for at := range m.entries {
		if m.entries[at].key == key {
			m.Selected = at
			return
		}
	}
}

// detailCursorStyle is the cursor escape for the records pane: bright yellow while
// the pane follows its newest line, and the ordinary white cursor otherwise.
func (m *Model) detailCursorStyle() string {
	if m.FollowDetails && m.detailAtNewest() {
		return followStyle
	}
	return selectStyle
}

// logCursorStyle is the same for the log pane.
func (m *Model) logCursorStyle() string {
	if m.FollowLogs && m.logAtNewest() {
		return followStyle
	}
	return selectStyle
}

func (m *Model) reconcile(rows int) {
	if len(m.entries) == 0 {
		m.Selected, m.ListOffset = 0, 0
		return
	}
	if m.Selected >= len(m.entries) {
		m.Selected = len(m.entries) - 1
	}
	if m.Selected < 0 {
		m.Selected = 0
	}
	if !m.entries[m.Selected].selectable() {
		m.Selected = m.selectableEntryNear(m.Selected)
	}
	if m.Selected < m.ListOffset {
		m.ListOffset = m.Selected
	}
	if m.Selected >= m.ListOffset+rows {
		m.ListOffset = m.Selected - rows + 1
	}
	if m.ListOffset < 0 {
		m.ListOffset = 0
	}
	m.syncAnalysis()
}

// SelectedKey returns the live instance the selected line belongs to, or "".
func (m *Model) SelectedKey() string { return m.selectedKey() }

// CanRemove reports whether the job-list cursor is on a completed terminal job.
// Removal is an acknowledgement of a completed issue, so it is offered nowhere
// else: not in another pane, and not on a live or parked issue.
func (m *Model) CanRemove() bool {
	if m.Focus != FocusJobs || m.Selected < 0 || m.Selected >= len(m.entries) {
		return false
	}
	key := m.entries[m.Selected].key
	for _, row := range m.Rows {
		if row.Key == key {
			return row.Completed()
		}
	}
	return false
}

// CanAnswer reports whether the job-list cursor is on a row with a recorded
// human escalation the queue can resume. It is offered only where the answer
// callback is configured and the row carries a ticket and correlation.
func (m *Model) CanAnswer() bool {
	if m.Answer == nil || m.Focus != FocusJobs || m.Selected < 0 || m.Selected >= len(m.entries) {
		return false
	}
	row, ok := m.selectedRow()
	return ok && row.Escalation != nil && row.Escalation.Ticket > 0 && row.Escalation.CorrelationID != ""
}

// selectedRow returns the row the job-list cursor is on. The key comes from the
// last frame's entries, so a key acts on exactly what is on screen.
func (m *Model) selectedRow() (Row, bool) {
	if m.Selected < 0 || m.Selected >= len(m.entries) {
		return Row{}, false
	}
	key := m.entries[m.Selected].key
	for _, row := range m.Rows {
		if row.Key == key {
			return row, true
		}
	}
	return Row{}, false
}

// selectedEntryKey is the key of the selected line in the last frame, or "" when
// there is no frame yet. The cursor is restored by it; selectedKey adds the
// first-row fallback a record read needs before the first frame.
func (m *Model) selectedEntryKey() string {
	if m.Selected >= 0 && m.Selected < len(m.entries) {
		return m.entries[m.Selected].key
	}
	return ""
}

// selectedKey resolves the selection against the last frame's rows, falling back
// to the first row when there is no frame yet.
//
// The fallback matters on the first frame: the rows have not been laid out, so
// the record read for the selection has nowhere to attach without it.
func (m *Model) selectedKey() string {
	if m.Selected >= 0 && m.Selected < len(m.entries) {
		return m.entries[m.Selected].key
	}
	if len(m.Rows) > 0 {
		return m.Rows[0].Key
	}
	return ""
}

// rowOf returns the row for a key, or a zero row when it is not found.
func rowOf(m *Model, key string) int {
	for index := range m.Rows {
		if m.Rows[index].Key == key {
			return index
		}
	}
	return 0
}

// gaugeValueWidth is the fixed value column before every gauge bar. Every gauge
// carries the same width so the 80% and 90% scale marks fall on the same cells
// on every row.
const gaugeValueWidth = 7

// metric renders one percentage gauge with the default label column.
func metric(label string, percentage *float64, note string, width int) string {
	return metricAt(label, percentage, note, width, chartLabelWidth(width))
}

// metricAt renders one percentage gauge: a label column of labelWidth
// columns, the truncated percentage, and a bar carrying the shared 80% and 90%
// marks.
func metricAt(label string, percentage *float64, note string, width, labelWidth int) string {
	prefix := line(label, labelWidth) + "["
	inner := width - displayWidth(prefix) - 1
	if inner < 1 {
		return line(prefix, width)
	}
	if percentage == nil {
		if note == "" {
			note = unavailableText
		}
		return prefix + line(note, inner) + "]"
	}
	// Truncate the displayed tenth so 79.999% cannot display as green 80.0%, and
	// 89.999% cannot display as yellow 90.0%.
	valueText := fmt.Sprintf("%5.1f%% ", math.Floor(*percentage*10)/10)
	barWidth := inner - gaugeValueWidth
	if barWidth < 0 {
		return prefix + line(valueText, inner) + "]"
	}
	filled := int(*percentage*float64(barWidth)/100 + 0.5)
	if filled < 0 {
		filled = 0
	}
	if filled > barWidth {
		filled = barWidth
	}
	cells := make([]rune, barWidth)
	for index := range cells {
		if index < filled {
			cells[index] = '█'
		} else {
			cells[index] = '░'
		}
	}
	for _, tick := range gaugeTicks(barWidth) {
		cells[tick] = '|'
	}
	return prefix + valueText + string(cells) + "]"
}

// tickPosition is one threshold's cell inside a bar of barWidth cells:
// clamp(round(percent*barWidth/100), 0, barWidth-1).
func tickPosition(percent float64, barWidth int) int {
	position := int(math.Round(percent * float64(barWidth) / 100))
	if position < 0 {
		position = 0
	}
	if position > barWidth-1 {
		position = barWidth - 1
	}
	return position
}

// gaugeTicks returns the 80% and 90% mark positions. The marks are omitted when
// the two thresholds cannot occupy distinct cells, so a narrow bar never
// pretends to show a scale it cannot draw.
func gaugeTicks(barWidth int) []int {
	if barWidth < 1 {
		return nil
	}
	warn := tickPosition(WarnPercent, barWidth)
	alert := tickPosition(AlertPercent, barWidth)
	if warn == alert {
		return nil
	}
	return []int{warn, alert}
}

// diskQueueMetric renders the current average I/O queue depth as a value and a
// bar graph on the fixed diskQueueCeiling scale. The ceiling is stated in the
// label (`Disk /64`) rather than inside the bar, so the value column and bar
// width match every percentage gauge and their 80%/90% marks align. A queue
// deeper than the ceiling fills the bar while the value prints the actual depth.
// The 80%/90% marks are scale references as on the percentage gauges; queue
// depth is not a percentage of a natural capacity, so its row stays cyan.
func diskQueueMetric(label string, queue *float64, width int) string {
	return diskQueueMetricAt(label, queue, width, chartLabelWidth(width))
}

// diskQueueMetricAt is diskQueueMetric with an explicit shared label width.
func diskQueueMetricAt(label string, queue *float64, width, labelWidth int) string {
	label += " /" + strconv.Itoa(int(diskQueueCeiling))
	prefix := line(label, labelWidth) + "["
	inner := width - displayWidth(prefix) - 1
	if inner < 1 {
		return line(prefix, width)
	}
	if queue == nil {
		return prefix + line(unavailableText, inner) + "]"
	}
	valueText := fmt.Sprintf("%5.1f  ", math.Floor(*queue*10)/10)
	barWidth := inner - gaugeValueWidth
	if barWidth < 0 {
		return prefix + line(valueText, inner) + "]"
	}
	filled := int(*queue/diskQueueCeiling*float64(barWidth) + 0.5)
	if filled < 0 {
		filled = 0
	}
	if filled == 0 && *queue > 0 && barWidth > 0 {
		filled = 1
	}
	if filled > barWidth {
		filled = barWidth
	}
	cells := make([]rune, barWidth)
	for index := range cells {
		if index < filled {
			cells[index] = '█'
		} else {
			cells[index] = '░'
		}
	}
	for _, tick := range gaugeTicks(barWidth) {
		cells[tick] = '|'
	}
	return prefix + valueText + string(cells) + "]"
}

// historyLine renders a labelled history graph.
//
// maximum is the chart's fixed scale, or zero for a window-relative one, and
// slot is the bucket the history was recorded in.
func historyLine(label string, history []historySample, now time.Time, width int, maximum float64, slot time.Duration) string {
	return historyLineAt(label, history, now, width, chartLabelWidth(width), maximum, slot)
}

// historyLineAt is historyLine with an explicit shared label width.
func historyLineAt(label string, history []historySample, now time.Time, width, labelWidth int, maximum float64, slot time.Duration) string {
	prefix := line(label, labelWidth)
	inner := width - labelWidth - 2
	if inner < 0 {
		return line(prefix, width)
	}
	return prefix + "[" + historyGraph(history, inner, now, maximum, slot) + "]"
}
