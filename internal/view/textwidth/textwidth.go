// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package textwidth measures the printable width of terminal text.
//
// It counts grapheme clusters rather than bytes or runes, so a combining mark adds
// nothing and a wide character occupies the two columns a terminal draws it in. The
// renderer and the registry's log layout both measure with it, so a column computed
// in one cannot disagree with the line fitted in the other.
package textwidth

import (
	"strings"

	"github.com/clipperhouse/uax29/v2/graphemes"
	"github.com/mattn/go-runewidth"
)

// condition measures printable width with East Asian ambiguity resolved to one
// column and emoji neutral, which is what a terminal does for the fleet's own
// names.
var condition = &runewidth.Condition{EastAsianWidth: false, StrictEmojiNeutral: false}

// StripANSI removes escape sequences so width is measured on what is drawn.
func StripANSI(text string) string {
	var out strings.Builder
	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		if runes[i] == 0x1b && i+1 < len(runes) && runes[i+1] == '[' {
			i += 2
			for i < len(runes) && !(runes[i] >= '@' && runes[i] <= '~') {
				i++
			}
			continue
		}
		out.WriteRune(runes[i])
	}
	return out.String()
}

// DisplayWidth is the number of columns the text occupies.
func DisplayWidth(text string) int {
	width := 0
	clusters := graphemes.FromString(StripANSI(text))
	for clusters.Next() {
		width += condition.StringWidth(clusters.Value())
	}
	return width
}

// PadRight pads text on the right to width columns, leaving text that is already
// wider alone.
func PadRight(text string, width int) string {
	if used := DisplayWidth(text); used < width {
		return text + strings.Repeat(" ", width-used)
	}
	return text
}

// PadLeft pads text on the left to width columns, leaving text that is already
// wider alone.
func PadLeft(text string, width int) string {
	if used := DisplayWidth(text); used < width {
		return strings.Repeat(" ", width-used) + text
	}
	return text
}
