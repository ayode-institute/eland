// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package view

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/eland/internal/view/registry"
	"github.com/ayode-institute/eland/internal/view/render"
	"github.com/ayode-institute/eland/internal/view/tui"
)

// recentStepsLimit is how much of the path the analysis shows. It is a trail,
// not a history: where the run is now and how it got to this step.
const recentStepsLimit = 3

const (
	// blockedReasonLimit keeps the open blocker's prose readable in a narrow
	// pane. The full verdict is always on disk; this is a summary, not the
	// record.
	blockedReasonLimit = 240
	// stopReasonLimit keeps an exhausted state's explanation, which names the
	// budget it spent, on one line of the analysis.
	stopReasonLimit = 200
)

// journalRow is one line of a run's journal: the step that started, finished or
// stopped, and the router's decision.
type journalRow struct {
	At      string `json:"at"`
	StepID  string `json:"stepId"`
	Outcome string `json:"outcome"`
	Reason  string `json:"reason"`
}

// reviewRecord is the part of a review verdict the analysis reads: what it
// decided, which findings it recorded, and — when it blocked — why.
type reviewRecord struct {
	Step     string `json:"step"`
	Verdict  string `json:"verdict"`
	Summary  string `json:"summary"`
	Findings []struct {
		ID      string `json:"id"`
		Failure string `json:"failure"`
	} `json:"findings"`
	// Blockers is where a blocked verdict states why. Summary is the review's
	// narrative and can read like an approval, so it is only a fallback.
	Blockers []struct {
		ID      string `json:"id"`
		Class   string `json:"class"`
		Failure string `json:"failure"`
	} `json:"blockers"`
	// At is when the verdict was written. Reviews are newest-last by time, not
	// by path: sorting paths puts feature-reviewed before plan-reviewed.
	At time.Time `json:"-"`
}

// analyseIssue states where an issue is now, as facts read from its run record:
// the step it is in, the decision that put it there, the plan's standing, how
// many rounds it has taken, and — only while it is still open — the blocker.
// Nothing here is inferred, and nothing that is over is reported.
func analyseIssue(leaf *registry.Leaf, key, issue string, instance render.Instance) []tui.AnalysisLine {
	if leaf == nil {
		if instance.Queue != nil {
			return append([]tui.AnalysisLine{plain("QUEUE")}, queueAnalysis(instance.Queue)...)
		}
		return nil
	}
	issueDir, ok := leaf.DerivedIssueDir()
	if !ok {
		if instance.Queue != nil {
			return append([]tui.AnalysisLine{plain("QUEUE")}, queueAnalysis(instance.Queue)...)
		}
		return nil
	}
	lines, runDir := analyseRunIn(issueDir, issue)
	// The run record says which step it is in; only the liveness rows say whether
	// the instance is working, stalled or dead. A step can be "running" in the
	// journal while the agent behind it has stopped, and that is the difference a
	// reader needs.
	if live := liveLines(instance); len(live) > 0 {
		// The journal says which step it is in; the liveness row says what the
		// instance behind it is doing. When both are known, the now line carries
		// the live verdict, because "running" beside "stalled" is a contradiction
		// the reader has to resolve themselves.
		if at := nowLine(lines); at >= 0 {
			head := lines[at].Text
			if cut := strings.Index(head, " · "); cut > 0 {
				head = head[:cut]
			}
			head += " · " + instance.Verdict
			lines[at] = marked(head, instance.Verdict != "working")
		}
		at := 2
		if at > len(lines) {
			at = len(lines)
		}
		lines = append(lines[:at], append(live, lines[at:]...)...)

		// The call and the server are the two halves of "is it working or is it
		// broken": the call states what the model asked for, the server states
		// whether anything is doing it.
		at += len(live)
		if runDir != "" {
			if step, _, _ := lastStep(readJournal(filepath.Join(runDir, "journal.jsonl"))); step != "" {
				extra := append(callLines(leaf, instance), turnLines(leaf)...)
				extra = append(extra, serverLines(runDir, step)...)
				lines = append(lines[:at], append(extra, lines[at:]...)...)
			}
		}
	}
	if measured, err := leaf.UsageStat(); err == nil {
		cost := "-"
		if measured.CostUSD != nil {
			cost = fmt.Sprintf("$%.2f", *measured.CostUSD)
			if measured.CostEstimated {
				cost += "*"
			}
		}
		lines = append(lines, plain(""), plain(fmt.Sprintf("usage     %s tokens · %s calls · %d agents · %s",
			compactTokens(measured.InputTokens+measured.OutputTokens), thousands(measured.ToolCalls), measured.Agents, cost)))
	}
	lines = append(lines, plain(""), plain("LEASES"))
	if instance.LeaseError != "" {
		lines = append(lines, leaseAnalysisError(instance.LeaseError)...)
	} else {
		lines = append(lines, leaseAnalysis(instance.Lease)...)
	}
	if instance.Queue != nil {
		lines = append(lines, plain(""), plain("QUEUE"))
		lines = append(lines, queueAnalysis(instance.Queue)...)
	}
	if instance.AttemptError != "" {
		lines = append(lines, plain(""), plain("ATTEMPT"), plain("refused: "+instance.AttemptError))
	} else if instance.Attempt != nil {
		lines = append(lines, plain(""), plain("ATTEMPT"), plain(render.AttemptSummary(instance.Attempt, time.Now())))
	}
	return lines
}

// queueAnalysis states Eland's recorded admission row: ticket, status, state,
// the suspension or terminal attributes, resources and blockers. It never
// computes a position the writer did not record.
func queueAnalysis(entry *records.PendingLease) []tui.AnalysisLine {
	if entry == nil {
		return nil
	}
	lines := []tui.AnalysisLine{plain(render.QueueSummary(entry, time.Now()))}
	if entry.State != "" {
		lines = append(lines, plain("  state "+entry.State+" · kind "+string(entry.StateKind)))
	}
	if entry.Suspension != nil {
		suspension := entry.Suspension
		lines = append(lines, plain("  since "+suspension.Since))
		if suspension.Question != "" {
			lines = append(lines, adverse("  question "+suspension.Question))
		}
		if suspension.Finding != "" {
			lines = append(lines, plain("  finding "+suspension.Finding))
		}
		if suspension.DecisionRef != "" {
			lines = append(lines, plain("  decision "+suspension.DecisionRef))
		}
		if suspension.Dependency != nil {
			lines = append(lines, plain("  parked on "+suspension.Dependency.DependsOn))
			lines = append(lines, plain("  wake when "+suspension.Dependency.WakeWhen))
		}
		if suspension.Lease != nil {
			if len(suspension.Lease.Pending) > 0 {
				lines = append(lines, plain("  pending lease "+strings.Join(suspension.Lease.Pending, ", ")))
			}
			if suspension.Lease.HeldBy != "" {
				lines = append(lines, plain("  held by "+suspension.Lease.HeldBy))
			}
			if suspension.Lease.ExpiresAt != "" {
				lines = append(lines, plain("  expires "+suspension.Lease.ExpiresAt))
			}
			if suspension.Lease.RetryCount > 0 {
				lines = append(lines, plain(fmt.Sprintf("  retry count %d", suspension.Lease.RetryCount)))
			}
		}
	}
	if entry.Terminal != nil {
		terminal := entry.Terminal
		lines = append(lines, plain("  outcome "+string(terminal.Outcome)))
		lines = append(lines, plain(fmt.Sprintf("  delivered %t", terminal.Delivered)))
		if terminal.AuthorizedBy != "" {
			lines = append(lines, plain("  authorized by "+terminal.AuthorizedBy))
		}
		if terminal.Reason != "" {
			lines = append(lines, plain("  reason "+terminal.Reason))
		}
		if terminal.DecidedAt != "" {
			lines = append(lines, plain("  decided at "+terminal.DecidedAt))
		}
	}
	if len(entry.RequiredResources) > 0 {
		lines = append(lines, plain("  resources "+strings.Join(entry.RequiredResources, ", ")))
	}
	if len(entry.Blockers) > 0 {
		lines = append(lines, adverse("  blocked by "+strings.Join(entry.Blockers, ", ")))
	}
	if entry.Attempts > 0 {
		lines = append(lines, plain(fmt.Sprintf("  attempt %d", entry.Attempts)))
	}
	if entry.LastError != "" {
		lines = append(lines, adverse("  error "+entry.LastError))
	}
	return lines
}

// leaseAnalysis states the writer's lease snapshot. A missing record says so;
// it is not "no lease held". A pending state names every key and blocker the
// writer recorded, and reports a missing key rather than inferring one.
func leaseAnalysisError(text string) []tui.AnalysisLine {
	return []tui.AnalysisLine{adverse("refused: " + text)}
}

func leaseAnalysis(lease *records.Lease) []tui.AnalysisLine {
	if lease == nil {
		return []tui.AnalysisLine{plain("not recorded")}
	}
	switch lease.State {
	case records.LeaseNone:
		return []tui.AnalysisLine{plain("no lease held")}
	case records.LeaseHeld:
		head := "held"
		if lease.LeaseID != "" {
			head = lease.LeaseID + "   held"
		}
		lines := []tui.AnalysisLine{plain(head)}
		for _, key := range lease.Keys {
			lines = append(lines, plain("  "+key))
		}
		if lease.AcquiredAt != "" || lease.ExpiresAt != "" {
			text := ""
			if lease.AcquiredAt != "" {
				text = "acquired " + lease.AcquiredAt
			}
			if lease.ExpiresAt != "" {
				if text != "" {
					text += " · "
				}
				text += "expires " + lease.ExpiresAt
			}
			lines = append(lines, plain("  "+text))
		}
		return lines
	case records.LeasePending:
		lines := []tui.AnalysisLine{plain("lease pending")}
		if lease.Pending == nil {
			return append(lines, adverse("  the writer recorded no pending detail"))
		}
		if len(lease.Pending.Keys) == 0 {
			lines = append(lines, adverse("  no pending key recorded"))
		}
		for _, key := range lease.Pending.Keys {
			lines = append(lines, plain("  "+key))
		}
		var ticketID string
		var position, waitersAhead int
		var ticketExpires string
		if lease.Pending != nil {
			ticketID = lease.Pending.TicketID
			position = lease.Pending.Position
			waitersAhead = lease.Pending.WaitersAhead
			ticketExpires = lease.Pending.TicketExpiresAt
			if ticketID == "" && len(lease.Pending.Tickets) > 0 {
				ticket := lease.Pending.Tickets[0]
				ticketID = ticket.TicketID
				position = ticket.Position
				waitersAhead = ticket.WaitersAhead
				ticketExpires = ticket.ExpiresAt
			}
		}
		hasQueue := ticketID != "" || position > 0 || waitersAhead > 0 || ticketExpires != ""
		if len(lease.Pending.Blockers) == 0 && !hasQueue {
			lines = append(lines, plain("  held by another instance; no holder recorded"))
		}
		for _, blocker := range lease.Pending.Blockers {
			who := blocker.Producer
			if who == "" {
				who = "another instance"
			}
			text := "  " + blocker.Resource + " held by " + who
			if blocker.LeaseID != "" {
				text += " (lease " + blocker.LeaseID
				if blocker.ExpiresAt != "" {
					text += ", expires " + blocker.ExpiresAt
				}
				text += ")"
			}
			lines = append(lines, plain(text))
		}
		if hasQueue {
			parts := make([]string, 0, 4)
			if ticketID != "" {
				parts = append(parts, "ticket "+ticketID)
			} else {
				parts = append(parts, "queue ticket not recorded")
			}
			if position > 0 {
				parts = append(parts, fmt.Sprintf("position %d", position))
			}
			if waitersAhead > 0 {
				parts = append(parts, fmt.Sprintf("waiters ahead %d", waitersAhead))
			}
			if ticketExpires != "" {
				parts = append(parts, "expires "+ticketExpires)
			}
			lines = append(lines, plain("  queued "+strings.Join(parts, ", ")))
		}
		if lease.Pending.Attempt > 0 {
			text := fmt.Sprintf("  attempt %d", lease.Pending.Attempt)
			if lease.Pending.Deadline != "" {
				text += " · deadline " + lease.Pending.Deadline
			}
			lines = append(lines, plain(text))
		}
		return lines
	default:
		return []tui.AnalysisLine{adverse("  refused: state " + string(lease.State) + " is not recognized")}
	}
}

// analyseRun reads one issue's run record and states what is true of it now. It
// takes the issue directory rather than a leaf so the reading can be exercised
// against a fixture.
func analyseRun(issueDir, issue string) []tui.AnalysisLine {
	lines, _ := analyseRunIn(issueDir, issue)
	return lines
}

// analyseRunIn is analyseRun and the run directory it read, so a caller that
// states more about the same run — the live call and its server — reads the
// same run rather than whichever is newest a moment later.
func analyseRunIn(issueDir, issue string) ([]tui.AnalysisLine, string) {
	runDir := newestRunDir(issueDir)
	if runDir == "" {
		return []tui.AnalysisLine{plain(valueOr(issue)), plain(""), plain("no run record"), plain("  " + issueDir)}, ""
	}
	rows := readJournal(filepath.Join(runDir, "journal.jsonl"))
	reviews := readReviews(runDir)
	routed := lastRouted(rows)

	lines := []tui.AnalysisLine{plain(valueOr(issue)), plain("run       " + filepath.Base(runDir))}

	// NOW, first: the step the run is in, how it ended, and the decision that
	// chose it. A step that stopped is the fact that explains a run going
	// nowhere, so it and its reason are said in the adverse colour.
	step, outcome, stopReason := lastStep(rows)
	now := "now       " + valueOr(step)
	if outcome != "" {
		now += " · " + outcome
	}
	lines = append(lines, lineFor(now, outcome == "stopped"))
	if stopReason != "" {
		lines = append(lines, adverse("          "+trim(stopReason, stopReasonLimit)))
	}
	if routed != "" {
		lines = append(lines, plain("          routed by "+routed))
	}

	// What the run could reach and what it used: the difference between "the tool
	// was missing" and "the tool was there and the work was blocked elsewhere".
	if tools, ok := toolsLine(runDir, step); ok {
		lines = append(lines, plain("tools     "+tools))
	}

	// A blocker is reported only while it is the open question: it is the reason
	// the route is in the disposition that is deciding it now.
	if blocked, reachable := openBlock(reviews, routed); reachable {
		lines = append(lines, adverse("blocked   "+blocked.Step+" · "+blockedHeadline(blocked)))
		for _, reason := range blockedReasons(blocked, blockedReasonLimit) {
			lines = append(lines, adverse("          "+reason))
		}
	}

	if plan := planOutcome(reviews); plan != "" {
		lines = append(lines, plain("plan      "+plan))
	}
	if cycle := cycleCounts(rows); cycle != "" {
		lines = append(lines, plain("cycle     "+cycle))
	}
	// A loop is current only if the same finding is still in the last two
	// reviews; one that stopped appearing has been answered, not repeated.
	if loop := currentLoop(reviews); loop != "" {
		lines = append(lines, adverse("loop      "+loop))
	}
	if start, end, ok := journalSpan(rows); ok {
		lines = append(lines, plain(fmt.Sprintf("elapsed   %s · %d completed · %d stopped",
			shortDuration(end.Sub(start)), countOutcome(rows, "completed"), countOutcome(rows, "stopped"))))
	}
	for index, row := range recentSteps(rows, recentStepsLimit) {
		prefix := "recent    "
		if index > 0 {
			prefix = "          "
		}
		lines = append(lines, plain(fmt.Sprintf("%s%s  %-22s %s", prefix, clockOf(row.At), row.StepID, row.Outcome)))
	}
	return lines, runDir
}

// routeDeclarations reads the MCP servers each state declared, from the run's
// accepted route. The second value says the route was read: a route that cannot
// be read cannot be used to say a step declares nothing.
func routeDeclarations(runDir string) (map[string][]string, bool) {
	body, err := os.ReadFile(filepath.Join(runDir, "route.accepted.json"))
	if err != nil {
		return nil, false
	}
	var document struct {
		Steps map[string]struct {
			MCP []string `json:"mcp"`
		} `json:"steps"`
	}
	if json.Unmarshal(body, &document) != nil {
		return nil, false
	}
	steps := make(map[string][]string, len(document.Steps))
	for state, step := range document.Steps {
		steps[state] = append([]string(nil), step.MCP...)
	}
	return steps, true
}

// routeSteps reads the declarations that name at least one server, for the
// history rows that state what a step launched.
func routeSteps(runDir string) map[string][]string {
	declarations, _ := routeDeclarations(runDir)
	steps := make(map[string][]string, len(declarations))
	for state, servers := range declarations {
		if len(servers) > 0 {
			steps[state] = servers
		}
	}
	return steps
}

// declaredServers reads the servers one step declared. known says the route
// names the step: an absent step is not the same as a step that declares none.
func declaredServers(runDir, step string) (servers []string, known bool) {
	declarations, ok := routeDeclarations(runDir)
	if !ok {
		return nil, false
	}
	servers, known = declarations[stateOf(step)]
	return servers, known
}

// stateOf is the state a step id belongs to: the id carries the visit number.
func stateOf(step string) string {
	if dash := strings.LastIndexByte(step, '-'); dash > 0 {
		return step[:dash]
	}
	return step
}

// declaredForStep names the MCP servers a step declared, found by the run whose
// journal recorded it: a history row may belong to a route older than the newest
// one, and each route declares its own.
func declaredForStep(issueDir, step string) []string {
	if step == "" {
		return nil
	}
	runs, err := os.ReadDir(filepath.Join(issueDir, "logs"))
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(runs))
	for _, run := range runs {
		if run.IsDir() {
			names = append(names, run.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for _, name := range names {
		runDir := filepath.Join(issueDir, "logs", name)
		if !journalNamesStep(filepath.Join(runDir, "journal.jsonl"), step) {
			continue
		}
		if servers := routeSteps(runDir)[stateOf(step)]; len(servers) > 0 {
			return servers
		}
	}
	return nil
}

// journalNamesStep reports whether one run recorded the step.
func journalNamesStep(path, step string) bool {
	body, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return strings.Contains(string(body), `"stepId":"`+step+`"`)
}

// toolsLine states what the step declared and what it actually called. A step
// that declared nothing and a step that declared a tool it never used look the
// same in a blocker's text; they are not the same problem.
func toolsLine(runDir, step string) (string, bool) {
	declared, known := declaredServers(runDir, step)
	if !known || len(declared) == 0 {
		// The server line states the declaration, including "none declared"; this
		// line only has something to add when a server was offered.
		return "", false
	}
	counts := map[string]int{}
	if body, err := os.ReadFile(filepath.Join(runDir, "telemetry", "tools.jsonl")); err == nil {
		for _, raw := range strings.Split(string(body), "\n") {
			if strings.TrimSpace(raw) == "" {
				continue
			}
			var row struct {
				Tool string `json:"tool"`
			}
			if json.Unmarshal([]byte(raw), &row) == nil && row.Tool != "" {
				counts[row.Tool]++
			}
		}
	}
	var used []string
	for _, server := range declared {
		for name, count := range counts {
			if strings.HasPrefix(name, server+"_") {
				used = append(used, fmt.Sprintf("%s×%d", name, count))
			}
		}
	}
	sort.Strings(used)
	switch {
	case len(used) > 0:
		return "declared [" + strings.Join(declared, ", ") + "] · used " + strings.Join(used, " · "), true
	}
	return "declared [" + strings.Join(declared, ", ") + "] · none used", true
}

// liveLines states what the running instance is doing now: its verdict, how long
// it has been idle, and — when it is not working — the refusal and whether help
// reached it. A stalled instance is the fact the run record cannot show.
func liveLines(instance render.Instance) []tui.AnalysisLine {
	if strings.TrimSpace(instance.Verdict) == "" {
		return nil
	}
	bad := instance.Verdict != "working"
	parts := make([]string, 0, 2)
	if state := strings.TrimSpace(instance.State); state != "" && state != "idle" {
		parts = append(parts, state)
	}
	if idle := strings.TrimSpace(instance.Idle); idle != "" {
		parts = append(parts, "idle "+idle)
	}
	if len(parts) == 0 {
		parts = append(parts, "no liveness detail")
	}
	headline := "live      " + strings.Join(parts, " · ")
	lines := []tui.AnalysisLine{lineFor(headline, bad)}
	if refusal := strings.TrimSpace(instance.Refusal); refusal != "" {
		lines = append(lines, marked("          "+trim(refusal, 220), bad))
	}
	if lines[0].Adverse && instance.InterventionVerdict != "" {
		note := "wake " + instance.InterventionVerdict
		if instance.Subject != "" {
			note += " · the refusal is about the " + instance.Subject
		}
		lines = append(lines, marked("          "+note, bad))
	}
	return lines
}

// nowLine is the index of the analysis line that names the current step, or -1.
func nowLine(lines []tui.AnalysisLine) int {
	for index, line := range lines {
		if strings.HasPrefix(line.Text, "now       ") {
			return index
		}
	}
	return -1
}

// marked is a line that is adverse only when the circumstance it reports is.
func marked(text string, bad bool) tui.AnalysisLine {
	if bad {
		return adverse(text)
	}
	return plain(text)
}

// plain is an ordinary analysis line.
func plain(text string) tui.AnalysisLine { return tui.AnalysisLine{Text: text} }

// adverse marks a line that reports a circumstance needing the reader.
func adverse(text string) tui.AnalysisLine { return tui.AnalysisLine{Text: text, Adverse: true} }

// lineFor marks a line adverse only when the circumstance it reports is adverse.
func lineFor(text string, bad bool) tui.AnalysisLine {
	if bad {
		return adverse(text)
	}
	return plain(text)
}

// newestRunDir picks the run the leaf is currently working in: the most
// recently written journal under the issue's logs.
func newestRunDir(issueDir string) string {
	entries, err := os.ReadDir(filepath.Join(issueDir, "logs"))
	if err != nil {
		return ""
	}
	type candidate struct {
		path string
		at   time.Time
	}
	var runs []candidate
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(issueDir, "logs", entry.Name())
		info, err := os.Stat(filepath.Join(path, "journal.jsonl"))
		if err != nil {
			continue
		}
		runs = append(runs, candidate{path, info.ModTime()})
	}
	if len(runs) == 0 {
		return ""
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].at.After(runs[j].at) })
	return runs[0].path
}

func readJournal(path string) []journalRow {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var rows []journalRow
	for _, line := range strings.Split(string(body), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var row journalRow
		if json.Unmarshal([]byte(line), &row) == nil {
			rows = append(rows, row)
		}
	}
	return rows
}

// readReviews collects every review verdict the run produced, in the order the
// steps recorded them.
func readReviews(runDir string) []reviewRecord {
	paths, err := filepath.Glob(filepath.Join(runDir, "steps", "*", "*review*verdict*"))
	if err != nil {
		return nil
	}
	sort.Strings(paths)
	var reviews []reviewRecord
	for _, path := range paths {
		// A review writes a draft beside its verdict; counting both would make
		// every finding look repeated and report a loop that never happened.
		if strings.Contains(filepath.Base(path), ".draft") {
			continue
		}
		body, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var record reviewRecord
		if json.Unmarshal(body, &record) != nil {
			continue
		}
		if record.Step == "" {
			record.Step = filepath.Base(filepath.Dir(path))
		}
		if info, err := os.Stat(path); err == nil {
			record.At = info.ModTime()
		}
		reviews = append(reviews, record)
	}
	sort.SliceStable(reviews, func(i, j int) bool { return reviews[i].At.Before(reviews[j].At) })
	return reviews
}

// openBlock returns the review whose block the current step is handling. It
// answers only when the routing decision that chose this step was a blocked
// verdict: once the disposition has decided, the block is spent and is not
// reported.
func openBlock(reviews []reviewRecord, routed string) (reviewRecord, bool) {
	if !strings.Contains(routed, `equals "blocked"`) {
		return reviewRecord{}, false
	}
	for index := len(reviews) - 1; index >= 0; index-- {
		if reviews[index].Verdict == "blocked" {
			return reviews[index], true
		}
	}
	return reviewRecord{}, false
}

// blockedHeadline says how much the blocked verdict recorded: its blockers, or
// its findings when it recorded none.
func blockedHeadline(review reviewRecord) string {
	switch {
	case len(review.Blockers) > 0:
		return "blocked · " + plural(len(review.Blockers), "blocker")
	case len(review.Findings) > 0:
		return "blocked · " + plural(len(review.Findings), "finding")
	}
	return "blocked"
}

// blockedReasons states why the verdict blocked. A verdict may record explicit
// blockers, findings, or only a narrative; the narrative is the last resort
// because it can read like an approval.
func blockedReasons(review reviewRecord, limit int) []string {
	var reasons []string
	for _, blocker := range review.Blockers {
		reasons = append(reasons, trim(namedReason(blocker.ID, blocker.Failure), limit))
	}
	for _, finding := range review.Findings {
		if finding.Failure == "" {
			continue
		}
		reasons = append(reasons, trim(namedReason(finding.ID, finding.Failure), limit))
	}
	if len(reasons) == 0 && review.Summary != "" {
		reasons = append(reasons, trim(review.Summary, limit))
	}
	if len(reasons) > 2 {
		reasons = append(reasons[:2], fmt.Sprintf("(+%d more)", len(reasons)-2))
	}
	return reasons
}

// namedReason joins an id to its failure: an id alone says something objected,
// not to what.
func namedReason(id, failure string) string {
	failure = strings.TrimSpace(failure)
	switch {
	case id != "" && failure != "":
		return id + ": " + failure
	case id != "":
		return id
	}
	return failure
}

func journalSpan(rows []journalRow) (time.Time, time.Time, bool) {
	var start, end time.Time
	for _, row := range rows {
		at, err := time.Parse(time.RFC3339Nano, row.At)
		if err != nil {
			continue
		}
		if start.IsZero() {
			start = at
		}
		end = at
	}
	return start, end, !start.IsZero()
}

func countOutcome(rows []journalRow, outcome string) int {
	count := 0
	for _, row := range rows {
		if row.Outcome == outcome {
			count++
		}
	}
	return count
}

// cycleCounts states the phases this run has repeated. A phase that ran once is
// the plan working; a phase that ran four times is the plan being repaired.
func cycleCounts(rows []journalRow) string {
	order := []string{}
	counts := map[string]int{}
	for _, row := range rows {
		// Every attempt counts: a disposition that stopped still spent a visit,
		// and an exhausted state is exactly what the cycle line must show.
		if row.StepID == "" || (row.Outcome != "completed" && row.Outcome != "stopped") {
			continue
		}
		phase := row.StepID
		if dash := strings.LastIndexByte(phase, '-'); dash > 0 {
			phase = phase[:dash]
		}
		if _, ok := counts[phase]; !ok {
			order = append(order, phase)
		}
		counts[phase]++
	}
	parts := make([]string, 0, len(order))
	for _, phase := range order {
		if counts[phase] < 2 {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s×%d", phase, counts[phase]))
	}
	return strings.Join(parts, " · ")
}

// planOutcome states the plan's standing and how many revisions it took to get
// there, which is the difference between a plan that was right and a plan that
// was repaired into place.
func planOutcome(reviews []reviewRecord) string {
	revisions := 0
	last := ""
	for _, review := range reviews {
		if !strings.Contains(review.Step, "plan-reviewed") {
			continue
		}
		switch review.Verdict {
		case "request_changes":
			revisions++
			last = "rejected after " + plural(revisions, "review")
		default:
			last = fmt.Sprintf("%s at %s", verdictWord(review.Verdict), review.Step)
			if revisions > 0 {
				last += fmt.Sprintf(" after %s", plural(revisions, "revision"))
			}
		}
	}
	return last
}

// currentLoop names a finding recorded by both of the last two reviews. That is
// the deterministic signature of a cycle still running; an id that stopped
// appearing has been answered and is not reported.
func currentLoop(reviews []reviewRecord) string {
	if len(reviews) < 2 {
		return ""
	}
	last, prior := reviews[len(reviews)-1], reviews[len(reviews)-2]
	before := map[string]string{}
	for _, finding := range prior.Findings {
		if finding.ID != "" {
			before[finding.ID] = normalise(finding.Failure)
		}
	}
	for _, finding := range last.Findings {
		if finding.ID == "" {
			continue
		}
		was, seen := before[finding.ID]
		if !seen {
			continue
		}
		// The same id with different substance is a reused label, not a loop: a
		// reviewer that narrows a blocker keeps its id, and calling that a repeat
		// would deny the work that narrowed it.
		if was != normalise(finding.Failure) {
			continue
		}
		return fmt.Sprintf("%s · %s (%s, %s)", finding.ID, plural(2, "review"), prior.Step, last.Step)
	}
	return ""
}

// normalise compares finding substance, not its formatting.
func normalise(text string) string { return strings.Join(strings.Fields(text), " ") }

// lastStep is the step the record names last, with how it ended and why when it
// stopped. A step that stopped is the explanation a stalled run needs.
func lastStep(rows []journalRow) (string, string, string) {
	for index := len(rows) - 1; index >= 0; index-- {
		row := rows[index]
		if row.StepID == "" {
			continue
		}
		outcome := row.Outcome
		if outcome == "progress" || outcome == "steer" {
			outcome = "running"
		}
		reason := ""
		if outcome == "stopped" {
			reason = row.Reason
		}
		return row.StepID, outcome, reason
	}
	return "", "", ""
}

// lastRouted states the last decision the router recorded. "unconditional" is
// the absence of a condition, not a decision, so it is passed over for the last
// entry that actually names one.
func lastRouted(rows []journalRow) string {
	for index := len(rows) - 1; index >= 0; index-- {
		reason := rows[index].Reason
		if rows[index].Outcome != "routed" || reason == "" || reason == "unconditional" {
			continue
		}
		return trim(reason, 120)
	}
	return ""
}

// recentSteps is the tail of the run's path: the steps that led here.
func recentSteps(rows []journalRow, limit int) []journalRow {
	var steps []journalRow
	for _, row := range rows {
		if row.StepID == "" || row.Outcome == "" || row.Outcome == "progress" || row.Outcome == "steer" {
			continue
		}
		steps = append(steps, row)
	}
	if len(steps) > limit {
		steps = steps[len(steps)-limit:]
	}
	// The newest step leads. An operator opening this reads what just happened
	// first, and the rows under it are what led there; the other way round makes
	// them scroll to the bottom of a fixed list to find the present.
	for left, right := 0, len(steps)-1; left < right; left, right = left+1, right-1 {
		steps[left], steps[right] = steps[right], steps[left]
	}
	return steps
}

func clockOf(instant string) string {
	if len(instant) >= 19 {
		return instant[11:19]
	}
	return instant
}

func shortDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}

func compactTokens(tokens int64) string {
	switch {
	case tokens >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(tokens)/1_000_000)
	case tokens >= 1_000:
		return fmt.Sprintf("%.1fK", float64(tokens)/1_000)
	}
	return fmt.Sprintf("%d", tokens)
}

func plural(count int, word string) string {
	if count == 1 {
		return fmt.Sprintf("%d %s", count, word)
	}
	return fmt.Sprintf("%d %ss", count, word)
}

// trim cuts text at a word boundary, so a summary never ends mid-word.
func trim(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	cut := string(runes[:limit])
	if at := strings.LastIndexByte(cut, ' '); at > limit/2 {
		cut = cut[:at]
	}
	return strings.TrimRight(cut, " ,.;:—-") + "…"
}

// verdictWord states a schema verdict as prose.
func verdictWord(verdict string) string {
	switch verdict {
	case "approve":
		return "approved"
	case "request_changes":
		return "rejected"
	}
	return verdict
}

// thousands groups a count for reading: 4577 is a number, 4,577 is a quantity.
func thousands(value int) string {
	digits := fmt.Sprintf("%d", value)
	var out strings.Builder
	for index, digit := range digits {
		if index > 0 && (len(digits)-index)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteRune(digit)
	}
	return out.String()
}

// mcpCache remembers a step's declared servers: the board asks once per rendered
// frame, and a route does not change under a finished run.
var mcpCache = map[string][]string{}

// declaredForLeaf answers the MCP servers a step declared, for the job the step
// belongs to. The answer is cached by issue and step.
func declaredForLeaf(leaf *registry.Leaf, step string) []string {
	if leaf == nil || step == "" {
		return nil
	}
	issueDir, ok := leaf.DerivedIssueDir()
	if !ok {
		return nil
	}
	key := issueDir + "\x00" + step
	if servers, seen := mcpCache[key]; seen {
		return servers
	}
	servers := declaredForStep(issueDir, step)
	mcpCache[key] = servers
	return servers
}

// toolCallStallLimit is the point at which a call that has received no
// arguments stops being "slow" and starts being a broken stream. It matches the
// launcher's own watchdog.
const toolCallStallLimit = 3 * time.Minute

// callLines states the newest tool call the instance recorded: the tool, its
// phase, how long it has been open, and how many argument characters streamed.
// A call open for minutes with no arguments is the signature of a stream that
// broke: the tool never received it, and the agent cannot continue past it.
func callLines(leaf *registry.Leaf, instance render.Instance) []tui.AnalysisLine {
	if leaf == nil {
		return nil
	}
	telemetry, err := leaf.CurrentTelemetry()
	if err != nil || telemetry.Tools == nil {
		return nil
	}
	return callLinesFor(telemetry.Tools, time.Now(), instance.Idle)
}

// callLinesFor states one tool call as of now: the pure half, so the judgement
// can be exercised without a leaf. The idle time is the instance's own record,
// and it decides whether a quiet call is a broken stream or a command the model
// has not finished asking for: a call cannot be lost while anything streams.
func callLinesFor(call *records.Tools, now time.Time, idle string) []tui.AnalysisLine {
	if call == nil {
		return nil
	}
	at, parseErr := time.Parse(time.RFC3339Nano, firstNonEmpty(call.At, call.TS))
	if parseErr != nil {
		at = time.Time{}
	}
	open := call.Phase != records.ToolEnd
	age := time.Duration(0)
	if open && !at.IsZero() {
		age = now.Sub(at)
	}
	head := "call      " + valueOr(call.Tool) + " · " + valueOr(string(call.Phase))
	switch {
	case call.InputCharsSoFar > 0:
		head += " · " + thousands(int(call.InputCharsSoFar)) + " chars"
	case call.InputBytes > 0:
		head += " · " + thousands(int(call.InputBytes)) + " bytes"
	}
	if open && age > 0 {
		head += " · open " + shortDuration(age)
	}
	// A call whose arguments completed was handed to the tool: the row carries the
	// size and digest of the input. That call is executing, however long it runs.
	bad := open && call.InputCharsSoFar == 0 && call.InputBytes == 0 && age >= toolCallStallLimit && idleAtLeast(idle, toolCallStallLimit)
	lines := []tui.AnalysisLine{marked(head, bad)}
	if open && call.InputCharsSoFar == 0 && call.InputBytes == 0 {
		note := "no arguments have reached the tool"
		if bad {
			note = "no arguments in " + shortDuration(age) + ": the call never reached the tool"
		}
		lines = append(lines, marked("          "+note, bad))
	}
	return lines
}

// turnLines states what the newest turn ended as, and says when it ended with a
// tool call still open: a turn that is done cannot be waiting on a tool, so the
// open call is orphaned, not running. This is the contradiction that named the
// wedged call for what it was before the call's age said anything.
func turnLines(leaf *registry.Leaf) []tui.AnalysisLine {
	if leaf == nil {
		return nil
	}
	telemetry, err := leaf.CurrentTelemetry()
	if err != nil {
		return nil
	}
	return turnLinesFor(telemetry.Provider)
}

// turnLinesFor is the pure half, so the judgement can be exercised without a
// leaf. Only a turn that did not continue the work is stated: the newest
// finished turn lags the one in flight, and this gateway records an ordinary
// message end as `done` even when the message asked for a tool, so stating a
// healthy turn would say "final answer" beside a step that is editing files.
func turnLinesFor(provider *records.Provider) []tui.AnalysisLine {
	if provider == nil {
		return nil
	}
	outcome, basis, err := records.ClassifyTurn(*provider)
	if err != nil || !turnExplainsTrouble(outcome) {
		return nil
	}
	return []tui.AnalysisLine{adverse("turn      " + string(outcome) + " — " + basis)}
}

// turnExplainsTrouble reports the turn outcomes that do not continue the work.
func turnExplainsTrouble(outcome records.Outcome) bool {
	switch outcome {
	case records.OutcomeTruncated, records.OutcomeProviderFailure,
		records.OutcomeCallerCancellation, records.OutcomeUnrecognized:
		return true
	}
	return false
}

// serverLines states each MCP server the step launched: the commit it was built
// from, its process, and how much CPU it has used. A tool that is executing a
// suite burns CPU; one that is listening does not, and the difference is what
// tells a slow call from a lost one.
func serverLines(runDir, step string) []tui.AnalysisLine {
	declared, known := declaredServers(runDir, step)
	launched := launchedServers(runDir, step)
	var lines []tui.AnalysisLine
	named := make(map[string]bool, len(declared))
	for _, name := range declared {
		named[name] = true
		lines = append(lines, serverLine(name, launched[name]))
	}
	// A server that ran is stated even when the route does not name it: it was a
	// process of this step, and leaving it out would hide work the step did.
	extra := make([]string, 0, len(launched))
	for name := range launched {
		if !named[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)
	for _, name := range extra {
		lines = append(lines, serverLine(name, launched[name]))
	}
	if len(lines) == 0 && known {
		// The step declared nothing. Stating it is the point: an absent block is
		// indistinguishable from a block the reader failed to find.
		lines = append(lines, plain("server    none declared"))
	}
	return lines
}

// serverLine states one server: the commit it was built from and the process
// serving it, or that nothing was recorded for it.
func serverLine(name string, launched *launchedServer) tui.AnalysisLine {
	if launched == nil {
		return plain("server    " + name + " · declared, no process recorded")
	}
	label := name
	if launched.Commit != "" {
		label += "@" + launched.Commit[:min(8, len(launched.Commit))]
	}
	stats, ok := processUsage(launched.PID)
	if !ok {
		return adverse(fmt.Sprintf("server    %s · pid %d · gone", label, launched.PID))
	}
	return lineFor(serverLineText(label, launched.PID, stats), false)
}

// serverLineText states one server and the statistics that show whether it is
// doing anything: its process state, the CPU share it has averaged, the share it
// is using now, the bytes it is writing and the system calls it is making. A
// process that is alive but motionless is the case these numbers exist for — a
// submitted call whose tool never woke up looks exactly like an idle server until
// the movement is stated.
func serverLineText(label string, pid int, stats processStats) string {
	return "server    " + label + " · " + serverStatsText(pid, stats)
}

// serverStatsText is the part of the line after the name: the statistics that
// say whether the process is doing anything.
func serverStatsText(pid int, stats processStats) string {
	parts := []string{fmt.Sprintf("pid %d", pid), stats.State}
	cpu := fmt.Sprintf("cpu %.1f%%", stats.Percent)
	if stats.CPUNow >= 0 {
		cpu = fmt.Sprintf("cpu %.1f%% now · %.1f%% avg", stats.CPUNow, stats.Percent)
	}
	parts = append(parts, cpu)
	if stats.Written >= 0 {
		parts = append(parts, "io "+byteRate(stats.Written))
	}
	if stats.Calls >= 0 {
		parts = append(parts, fmt.Sprintf("sys %d/s", int(stats.Calls+0.5)))
	}
	return strings.Join(parts, " · ")
}

// byteRate states a byte rate in the unit a reader thinks in.
func byteRate(bytes float64) string {
	switch {
	case bytes >= 1<<20:
		return fmt.Sprintf("%.1f MiB/s", bytes/(1<<20))
	case bytes >= 1<<10:
		return fmt.Sprintf("%.0f KiB/s", bytes/(1<<10))
	}
	return fmt.Sprintf("%.0f B/s", bytes)
}

// launchedServer is one server the launcher recorded for a step: the commit it
// was built from and the process serving it.
type launchedServer struct {
	Name   string `json:"name"`
	Commit string `json:"commit"`
	PID    int    `json:"pid"`
}

// launchedServers reads the record the launcher wrote beside the declaration.
func launchedServers(runDir, step string) map[string]*launchedServer {
	body, err := os.ReadFile(filepath.Join(runDir, "steps", step, "mcp.json"))
	if err != nil {
		return nil
	}
	var document struct {
		Servers []launchedServer `json:"servers"`
	}
	if json.Unmarshal(body, &document) != nil {
		return nil
	}
	servers := make(map[string]*launchedServer, len(document.Servers))
	for index := range document.Servers {
		server := document.Servers[index]
		servers[server.Name] = &server
	}
	return servers
}

// processUsage reads one process's CPU share and state from /proc. The share is
// its lifetime average, which is enough to separate a working suite from a
// listener: a tool that is running scenarios averages over one percent, a
// listener under it.
// processStats is what a server is doing now: its state, the CPU share it has
// averaged, and the movement since the previous reading. The movement is what
// tells a process that is working from one that is merely alive, which is the
// question a submitted tool call raises.
type processStats struct {
	State   string
	Percent float64 // CPU share since the process started
	// CPUNow, Written and Calls are rates since the previous reading, and are
	// negative when there is no previous reading to compare with.
	CPUNow  float64
	Written float64
	Calls   float64
}

// usageSample is the raw counter set one reading keeps for the next.
type usageSample struct {
	at       time.Time
	ticks    float64
	written  float64
	switches float64
}

// usageSamples holds the previous reading of each process, so the analysis can
// state movement without sleeping inside the keystroke path.
var usageSamples = struct {
	sync.Mutex
	seen map[int]usageSample
}{seen: map[int]usageSample{}}

// processUsage reads one process. The lifetime share comes from the CPU time and
// the process age; the rates come from the counters of the previous reading,
// which the periodic re-read makes fresh on its own.
func processUsage(pid int) (processStats, bool) {
	stats := processStats{CPUNow: -1, Written: -1, Calls: -1}
	if pid <= 0 {
		return stats, false
	}
	body, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return stats, false
	}
	end := strings.LastIndexByte(string(body), ')')
	if end < 0 {
		return stats, false
	}
	fields := strings.Fields(string(body[end+1:]))
	if len(fields) < 20 {
		return stats, false
	}
	stats.State = stateWord(fields[0])
	ticks, err := strconv.ParseFloat(fields[11], 64)
	if err != nil {
		return stats, false
	}
	startTicks, err := strconv.ParseFloat(fields[19], 64)
	if err != nil {
		return stats, false
	}
	uptimeBody, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return stats, false
	}
	uptimeFields := strings.Fields(string(uptimeBody))
	if len(uptimeFields) == 0 {
		return stats, false
	}
	uptime, err := strconv.ParseFloat(uptimeFields[0], 64)
	if err != nil {
		return stats, false
	}
	// Linux reports both values in USER_HZ, which is 100 on every architecture
	// this runs on.
	const hz = 100.0
	elapsed := uptime - startTicks/hz
	if elapsed < 1 {
		// A process younger than the uptime resolution has no measurable share
		// yet; one second keeps the figure finite without inventing work.
		elapsed = 1
	}
	stats.Percent = ticks / hz / elapsed * 100

	written := readCounter("/proc/"+strconv.Itoa(pid)+"/io", "wchar")
	switches := readStatusCounter("/proc/"+strconv.Itoa(pid)+"/status", "voluntary_ctxt_switches")
	now := time.Now()
	usageSamples.Lock()
	previous, seen := usageSamples.seen[pid]
	usageSamples.seen[pid] = usageSample{at: now, ticks: ticks, written: written, switches: switches}
	usageSamples.Unlock()
	if seen {
		if window := now.Sub(previous.at).Seconds(); window >= 0.2 && window <= 120 {
			stats.CPUNow = (ticks - previous.ticks) / hz / window * 100
			if written >= 0 && previous.written >= 0 {
				stats.Written = (written - previous.written) / window
			}
			if switches >= 0 && previous.switches >= 0 {
				stats.Calls = (switches - previous.switches) / window
			}
		}
	}
	return stats, true
}

// readCounter reads one integer field from a /proc file of `key value` lines.
func readCounter(path, key string) float64 {
	body, err := os.ReadFile(path)
	if err != nil {
		return -1
	}
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		// The file writes `key: value`, as the status file does.
		if !strings.HasPrefix(line, key+":") {
			continue
		}
		value, err := strconv.ParseFloat(strings.TrimSpace(line[len(key)+1:]), 64)
		if err != nil {
			return -1
		}
		return value
	}
	return -1
}

// readStatusCounter reads a number that may be followed by a unit, as the
// /proc status file writes it.
func readStatusCounter(path, key string) float64 {
	body, err := os.ReadFile(path)
	if err != nil {
		return -1
	}
	for _, line := range strings.Split(string(body), "\n") {
		space := strings.IndexByte(line, ':')
		if space < 0 || strings.TrimSpace(line[:space]) != key {
			continue
		}
		fields := strings.Fields(line[space+1:])
		if len(fields) == 0 {
			return -1
		}
		value, err := strconv.ParseFloat(fields[0], 64)
		if err != nil {
			return -1
		}
		return value
	}
	return -1
}

// idleAtLeast reports that the stated idle time reaches the limit. An idle time
// that cannot be read is not evidence either way, and the record's own age
// already has to pass the limit on its own.
func idleAtLeast(idle string, limit time.Duration) bool {
	if strings.TrimSpace(idle) == "" {
		return true
	}
	observed, err := time.ParseDuration(idle)
	if err != nil {
		return true
	}
	return observed >= limit
}

// stateWord spells the one-letter process state, so an operator does not have to
// know that `S` means sleeping and `R` means running.
func stateWord(letter string) string {
	switch letter {
	case "R":
		return "running"
	case "S":
		return "sleeping"
	case "D":
		return "waiting"
	case "I":
		return "idle"
	case "Z":
		return "zombie"
	case "T", "t":
		return "stopped"
	case "X", "x":
		return "dead"
	}
	return letter
}

// firstNonEmpty returns the first value that is not blank.
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
