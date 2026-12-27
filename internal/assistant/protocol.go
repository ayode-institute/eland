// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package assistant

import (
	"encoding/json"
	"strings"
)

// Option is one answer the assistant proposes. Answer is the text Oribi submits
// to the requesting instance; Label and Rationale are for the operator.
type Option struct {
	Label     string `json:"label"`
	Answer    string `json:"answer"`
	Rationale string `json:"rationale,omitempty"`
}

// Turn is one completed assistant message.
type Turn struct {
	Message string   `json:"message"`
	Options []Option `json:"options,omitempty"`
}

// ParseTurn extracts the one JSON object the assistant was asked to return. If
// the text is not that object, it remains prose and no options are invented.
func ParseTurn(text string) Turn {
	text = strings.TrimSpace(text)
	if text == "" {
		return Turn{}
	}
	for _, object := range jsonObjects(text) {
		var turn Turn
		if json.Unmarshal(object, &turn) != nil {
			continue
		}
		if strings.TrimSpace(turn.Message) == "" && len(turn.Options) == 0 {
			continue
		}
		options := turn.Options[:0]
		for _, option := range turn.Options {
			option.Label = strings.TrimSpace(option.Label)
			option.Answer = strings.TrimSpace(option.Answer)
			option.Rationale = strings.TrimSpace(option.Rationale)
			if option.Label == "" || option.Answer == "" {
				continue
			}
			options = append(options, option)
			if len(options) == 9 {
				break
			}
		}
		turn.Message = strings.TrimSpace(turn.Message)
		turn.Options = options
		return turn
	}
	return Turn{Message: text}
}

// jsonObjects returns the balanced top-level objects in text, in order.
func jsonObjects(text string) [][]byte {
	var objects [][]byte
	for index := 0; index < len(text); index++ {
		if text[index] != '{' {
			continue
		}
		depth := 0
		inString := false
		escaped := false
		for end := index; end < len(text); end++ {
			character := text[end]
			if inString {
				switch {
				case escaped:
					escaped = false
				case character == '\\':
					escaped = true
				case character == '"':
					inString = false
				}
				continue
			}
			switch character {
			case '"':
				inString = true
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					objects = append(objects, []byte(text[index:end+1]))
					index = end
					end = len(text)
				}
			}
		}
	}
	return objects
}
