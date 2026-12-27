// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package assistant

import (
	"strings"
	"testing"
)

func TestParseTurnReadsOptions(t *testing.T) {
	turn := ParseTurn("```json\n{\"message\":\"Two choices.\",\"options\":[{\"label\":\"One\",\"answer\":\"Answer one\",\"rationale\":\"Simplest\"},{\"label\":\"Two\",\"answer\":\"Answer two\"}]}\n```")
	if turn.Message != "Two choices." || len(turn.Options) != 2 ||
		turn.Options[0].Label != "One" || turn.Options[0].Answer != "Answer one" ||
		turn.Options[0].Rationale != "Simplest" || turn.Options[1].Answer != "Answer two" {
		t.Fatalf("turn = %+v", turn)
	}
}

func TestParseTurnKeepsProseWithoutInventingOptions(t *testing.T) {
	turn := ParseTurn("I need the build log before I can responsibly choose.")
	if turn.Message != "I need the build log before I can responsibly choose." || len(turn.Options) != 0 {
		t.Fatalf("turn = %+v", turn)
	}
}

func TestParseTurnDropsUnusableOptions(t *testing.T) {
	turn := ParseTurn(`{"message":"One usable.","options":[{"label":"","answer":"x"},{"label":"Good","answer":"yes"},{"label":"No answer","answer":""}]}`)
	if len(turn.Options) != 1 || turn.Options[0].Label != "Good" || turn.Options[0].Answer != "yes" {
		t.Fatalf("turn = %+v", turn)
	}
}

func TestParseTurnCapsOptionsAtNine(t *testing.T) {
	var options []string
	for index := 0; index < 12; index++ {
		options = append(options, `{"label":"L","answer":"A"}`)
	}
	turn := ParseTurn(`{"message":"many","options":[` + strings.Join(options, ",") + `]}`)
	if len(turn.Options) != 9 {
		t.Fatalf("options = %d, want 9", len(turn.Options))
	}
}
