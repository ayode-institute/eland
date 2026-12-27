// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package tui

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Screen keeps the previous frame so an ordinary sample or a cursor move
// repaints only the rows that changed. A resize invalidates every position and
// requires one clear. The caller sends the returned batch in a single write.
type Screen struct {
	width  int
	height int
	lines  []string
}

// Update returns the escape sequence that turns the previous frame into this
// one.
func (s *Screen) Update(frame string, width, height int) string {
	rows := strings.Split(frame, "\r\n")
	var out strings.Builder
	if s.lines == nil || s.width != width || s.height != height {
		out.WriteString("\x1b[2J")
		s.lines = nil
	}
	for index, row := range rows {
		if index >= len(s.lines) || row != s.lines[index] {
			fmt.Fprintf(&out, "\x1b[%d;1H%s", index+1, row)
			if index < len(s.lines) {
				// Erase what the previous, longer row left behind.
				if gap := displayWidth(s.lines[index]) - displayWidth(row); gap > 0 {
					out.WriteString(strings.Repeat(" ", gap))
				}
			}
		}
	}
	for index := len(rows); index < len(s.lines); index++ {
		fmt.Fprintf(&out, "\x1b[%d;1H\x1b[2K", index+1)
	}
	s.width, s.height, s.lines = width, height, rows
	return out.String()
}

// jsonText is the value a JSON field carries, rendered for a table cell. It
// exists so a numeric field is printed as the number it was, not as a float.
func jsonText(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	return trimmed
}
