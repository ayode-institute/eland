// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package tui

import (
	"strings"

	"github.com/clipperhouse/uax29/v2/graphemes"

	"github.com/ayode-institute/eland/internal/view/textwidth"
)

// displayWidth is the number of columns the text occupies.
func displayWidth(text string) int { return textwidth.DisplayWidth(text) }

// padEllipsis pads text to exactly width columns, truncating with an ellipsis
// when it does not fit. A cell is never left short: a short cell would shift
// every column after it.
func padEllipsis(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if displayWidth(text) <= width {
		return text + strings.Repeat(" ", width-displayWidth(text))
	}
	if width == 1 {
		return "…"
	}
	var out strings.Builder
	used := 0
	clusters := graphemes.FromString(text)
	for clusters.Next() {
		cluster := clusters.Value()
		clusterWidth := displayWidth(cluster)
		if used+clusterWidth > width-1 {
			break
		}
		out.WriteString(cluster)
		used += clusterWidth
	}
	return out.String() + "…" + strings.Repeat(" ", width-1-used)
}

// line sanitises control characters and fits the result to width.
func line(value string, width int) string {
	return padEllipsis(clean(value), width)
}

// padVisible fits text that already carries style escapes to width without
// sanitising it: clean() would strip the escapes. The text must already be
// sanitised and measured; only the padding is added here.
func padVisible(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if used := displayWidth(text); used < width {
		return text + strings.Repeat(" ", width-used)
	}
	return text
}

// clean replaces control characters, which would otherwise move the cursor.
func clean(value string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, value)
}

// value renders a field that may be absent. An empty field reads "unavailable",
// never as a blank that could be mistaken for a real empty value.
func value(text string) string {
	text = strings.TrimSpace(clean(text))
	if text == "" {
		return "unavailable"
	}
	return text
}

// wrapWords breaks prose at word boundaries, so a description never splits a
// word across two rows. A single word wider than the column is the one exception:
// it is broken by the same cluster rule the record uses rather than truncated.
func wrapWords(text string, width int) []string {
	if width <= 0 {
		return nil
	}
	var lines []string
	var current strings.Builder
	flush := func() {
		if current.Len() > 0 {
			lines = append(lines, current.String())
			current.Reset()
		}
	}
	for _, word := range strings.Fields(text) {
		if displayWidth(word) > width {
			flush()
			for _, row := range wrapLabelled([]string{word}, width) {
				lines = append(lines, row.text)
			}
			continue
		}
		if current.Len() > 0 && displayWidth(current.String())+1+displayWidth(word) > width {
			flush()
		}
		if current.Len() > 0 {
			current.WriteByte(' ')
		}
		current.WriteString(word)
	}
	flush()
	return lines
}

// LogStripMarker is the source line the TUI replaces with the collection strip.
// It is a display marker, never a writer row; the record builder inserts it
// immediately before the history section.
const LogStripMarker = "\x00oribi-log-strip\x00"

// wrappedLine is one rendered line of the details pane, with the label of the
// source line it came from and the source line itself, so a change is attributed
// to a section rather than to a screen row and a wrapped line can still be read
// as the line it belongs to.
type wrappedLine struct {
	text   string
	label  string
	source string
	// strip marks the collection line rendered by the model rather than stored
	// as record text. It occupies one logical row.
	strip bool
	// line is the index of the source line this row came from. Rows of one
	// logical line share it; the text cannot be compared instead, because two
	// adjacent lines may be identical (two blank lines, two equal records).
	line int
}

// labelOf is the section a detail line belongs to: its first word. An indented
// line has no label of its own; it is a continuation.
func labelOf(text string) string {
	trimmed := strings.TrimLeft(text, " ")
	if len(trimmed) != len(text) {
		return ""
	}
	if index := strings.IndexAny(trimmed, " \t"); index > 0 {
		return trimmed[:index]
	}
	return trimmed
}

// wrapLabelled breaks detail lines at the pane width, preferring a whitespace
// boundary. A continuation is indented past the source line's label column; a
// token that cannot break at whitespace is split and suffixed with ⤶.
func wrapLabelled(details []string, width int) []wrappedLine {
	if width <= 0 {
		return nil
	}
	var lines []wrappedLine
	for index, text := range details {
		if text == LogStripMarker {
			lines = append(lines, wrappedLine{strip: true, source: text, line: index})
			continue
		}
		for _, row := range wrapDetailLine(clean(text), width) {
			lines = append(lines, wrappedLine{text: row, label: labelOf(text), source: text, line: index})
		}
	}
	return lines
}

// detailIndent is the column reserved for a detail line's label. A line that
// starts with a label uses the whitespace after that label; an already-indented
// continuation keeps its leading indent.
func detailIndent(text string) int {
	trimmed := strings.TrimLeft(text, " \t")
	if len(trimmed) != len(text) {
		return len(text) - len(trimmed)
	}
	if index := strings.IndexAny(text, " \t"); index > 0 {
		at := index
		for at < len(text) && (text[at] == ' ' || text[at] == '\t') {
			at++
		}
		return at
	}
	return 0
}

// wrapDetailLine renders one source line as physical rows. The first row starts
// at column 0; every later row starts at the label column. Whitespace breaks are
// preferred; a token with no whitespace is hard-broken with ⤶.
func wrapDetailLine(text string, width int) []string {
	if width <= 0 {
		return nil
	}
	if displayWidth(text) <= width {
		return []string{text}
	}
	indent := detailIndent(text)
	blank := strings.Repeat(" ", indent)
	if indent >= width {
		// A label column wider than the pane cannot indent a continuation; fall
		// back to the full width rather than making every row unusable.
		indent, blank = 0, ""
	}
	rows := make([]string, 0, 2)
	remaining := text
	first := true
	for remaining != "" {
		available := width
		if !first {
			available = width - indent
		}
		if available <= 0 {
			available = width
		}
		if displayWidth(remaining) <= available {
			line := remaining
			if !first {
				line = blank + line
			}
			rows = append(rows, line)
			break
		}
		prefix, _ := fitPrefix(remaining, available)
		cut := lastWhitespace(prefix)
		if cut >= 0 {
			line := strings.TrimSpace(prefix[:cut])
			next := nextField(remaining[cut:])
			// Do not break at the label gap merely because it is whitespace: a
			// label with no value is not a wrapped line. The one exception is
			// the key=value optimisation: a whole token that fits on a
			// continuation line may move there intact.
			if line == "" || (cut < indent && !(strings.Contains(next, "=") && displayWidth(next) <= width-indent)) {
				cut = -1
			}
		}
		if cut > 0 {
			line := strings.TrimRight(prefix[:cut], " \t")
			if line != "" {
				if !first {
					line = blank + line
				}
				rows = append(rows, line)
			}
			remaining = strings.TrimLeft(remaining[cut:], " \t")
			first = false
			continue
		}
		// No usable whitespace boundary: hard-break and mark the continuation.
		breakWidth := available - 1
		if breakWidth < 1 {
			breakWidth = 1
		}
		hard, rest := fitPrefix(remaining, breakWidth)
		if hard == "" {
			hard, rest = fitPrefix(remaining, available)
		}
		if hard == "" {
			// A single cluster wider than the pane cannot be split without
			// corrupting it; the old reader's ellipsis is the only honest row.
			rows = append(rows, "…")
			break
		}
		line := strings.TrimRight(hard, " \t")
		if line == "" {
			line = hard
		}
		line += "⤶"
		if !first {
			line = blank + line
		}
		rows = append(rows, line)
		remaining = rest
		first = false
	}
	return rows
}

// fitPrefix returns the longest grapheme prefix that fits width columns.
func fitPrefix(text string, width int) (string, string) {
	if width <= 0 {
		return "", text
	}
	var builder strings.Builder
	used := 0
	clusters := graphemes.FromString(text)
	for clusters.Next() {
		cluster := clusters.Value()
		clusterWidth := displayWidth(cluster)
		if used+clusterWidth > width {
			break
		}
		builder.WriteString(cluster)
		used += clusterWidth
	}
	prefix := builder.String()
	return prefix, text[len(prefix):]
}

// nextField returns the first whitespace-delimited token of text.
func nextField(text string) string {
	text = strings.TrimLeft(text, " \t")
	if index := strings.IndexAny(text, " \t"); index >= 0 {
		return text[:index]
	}
	return text
}

// lastWhitespace returns the byte index of the last space or tab in text.
func lastWhitespace(text string) int {
	for at := len(text) - 1; at >= 0; at-- {
		if text[at] == ' ' || text[at] == '\t' {
			return at
		}
	}
	return -1
}

// padEllipsisTail fits text to exactly width columns, truncating at the HEAD and
// keeping the end. An instance key ends in the issue number, which is what tells
// two leaves apart, so a narrow pane must not hide the tail.
func padEllipsisTail(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if displayWidth(text) <= width {
		return text + strings.Repeat(" ", width-displayWidth(text))
	}
	if width == 1 {
		return "…"
	}
	var clusters []string
	iter := graphemes.FromString(text)
	for iter.Next() {
		clusters = append(clusters, iter.Value())
	}
	kept := make([]string, 0, len(clusters))
	used := 0
	for index := len(clusters) - 1; index >= 0; index-- {
		clusterWidth := displayWidth(clusters[index])
		if used+clusterWidth > width-1 {
			break
		}
		kept = append(kept, clusters[index])
		used += clusterWidth
	}
	for left, right := 0, len(kept)-1; left < right; left, right = left+1, right-1 {
		kept[left], kept[right] = kept[right], kept[left]
	}
	return "…" + strings.Join(kept, "") + strings.Repeat(" ", width-1-used)
}

// wrapHard preserves every character: it breaks a line at the column width even
// inside a long token, so a details column shows the complete value rather than
// truncating it. Breaks fall on grapheme clusters, so a combining sequence or an
// emoji is never split between rows.
func wrapHard(text string, width int) []string {
	if width <= 0 {
		return nil
	}
	var out []string
	var current strings.Builder
	used := 0
	clusters := graphemes.FromString(text)
	for clusters.Next() {
		cluster := clusters.Value()
		clusterWidth := displayWidth(cluster)
		if used+clusterWidth > width && current.Len() > 0 {
			out = append(out, current.String())
			current.Reset()
			used = 0
		}
		current.WriteString(cluster)
		used += clusterWidth
	}
	if current.Len() > 0 {
		out = append(out, current.String())
	}
	return out
}
