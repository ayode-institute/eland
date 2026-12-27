// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package tui

import (
	"bytes"
	"encoding/json"
	"strings"
)

// jsonSegment is one JSON object or array found inside a longer line or string.
type jsonSegment struct {
	start int
	end   int
}

// expandEmbeddedJSONText lays out JSON objects and arrays carried inside a
// line: a value encoded as a JSON string, or a JSON document embedded in a
// shell command. The surrounding text is kept. A line with no JSON segment is
// returned unchanged as one string.
func expandEmbeddedJSONText(text string) []string {
	if prefix, value, suffix, ok := jsonStringValue(text); ok {
		if expanded := expandJSONInText(value); expanded != nil {
			expanded[0] = prefix + expanded[0]
			expanded[len(expanded)-1] += suffix
			return expanded
		}
		// A JSON string value with no embedded document is already best shown
		// as it is; do not rescan its escaped contents as raw JSON.
		return []string{text}
	}
	if expanded := expandJSONInText(text); expanded != nil {
		return expanded
	}
	return []string{text}
}

// jsonStringValue recognises a JSON key whose value is a string. It returns the
// text before the opening quote, the decoded value, and the text after the
// closing quote. The __key__ itself is not decoded: its quotes stay so the jq
// colouriser can still read it as a key.
func jsonStringValue(line string) (prefix, value, suffix string, ok bool) {
	index := 0
	for index < len(line) && line[index] == ' ' {
		index++
	}
	if index >= len(line) || line[index] != '"' {
		return "", "", "", false
	}
	keyEnd, ok := scanJSONString(line, index)
	if !ok {
		return "", "", "", false
	}
	at := keyEnd
	for at < len(line) && line[at] == ' ' {
		at++
	}
	if at >= len(line) || line[at] != ':' {
		return "", "", "", false
	}
	at++
	for at < len(line) && line[at] == ' ' {
		at++
	}
	if at >= len(line) || line[at] != '"' {
		return "", "", "", false
	}
	valueEnd, ok := scanJSONString(line, at)
	if !ok {
		return "", "", "", false
	}
	var decoded string
	if json.Unmarshal([]byte(line[at:valueEnd]), &decoded) != nil {
		return "", "", "", false
	}
	return line[:at], decoded, line[valueEnd:], true
}

// scanJSONString returns the index just after the quoted string that starts at
// start, handling escaped characters. It returns false for an unterminated
// string.
func scanJSONString(text string, start int) (int, bool) {
	if start >= len(text) || text[start] != '"' {
		return start, false
	}
	escaped := false
	for index := start + 1; index < len(text); index++ {
		if escaped {
			escaped = false
			continue
		}
		switch text[index] {
		case '\\':
			escaped = true
		case '"':
			return index + 1, true
		}
	}
	return start, false
}

// expandJSONInText replaces every top-level JSON object or array in text with
// an indented form, preserving the text around it. It returns nil when the text
// contains no valid JSON segment.
func expandJSONInText(text string) []string {
	segments := findJSONSegments(text)
	if len(segments) == 0 {
		return nil
	}
	var out strings.Builder
	last := 0
	for _, segment := range segments {
		out.WriteString(text[last:segment.start])
		pretty := prettyJSONSegment(text[segment.start:segment.end])
		if pretty == "" {
			out.WriteString(text[segment.start:segment.end])
			last = segment.end
			continue
		}
		base := lineIndent(text[:segment.start])
		lines := strings.Split(pretty, "\n")
		out.WriteString(lines[0])
		for _, line := range lines[1:] {
			out.WriteString("\n")
			out.WriteString(base)
			out.WriteString(line)
		}
		last = segment.end
	}
	out.WriteString(text[last:])
	return strings.Split(out.String(), "\n")
}

// lineIndent is the leading whitespace of the line that ends at the given
// prefix. A segment that starts after code on the line keeps the line's own
// indentation.
func lineIndent(prefix string) string {
	if at := strings.LastIndexByte(prefix, '\n'); at >= 0 {
		prefix = prefix[at+1:]
	}
	var indent strings.Builder
	for _, r := range prefix {
		if r != ' ' && r != '\t' {
			break
		}
		indent.WriteRune(r)
	}
	return indent.String()
}

// findJSONSegments returns the outermost balanced JSON objects and arrays in
// text that decode as JSON. A segment that only looks like JSON is ignored.
func findJSONSegments(text string) []jsonSegment {
	var segments []jsonSegment
	for index := 0; index < len(text); {
		if text[index] != '{' && text[index] != '[' {
			index++
			continue
		}
		end, ok := scanBalancedJSON(text, index)
		if !ok {
			index++
			continue
		}
		var value any
		if json.Unmarshal([]byte(text[index:end]), &value) == nil {
			switch value.(type) {
			case map[string]any, []any:
				segments = append(segments, jsonSegment{start: index, end: end})
				index = end
				continue
			}
		}
		index++
	}
	return segments
}

// scanBalancedJSON returns the index just after the JSON value that starts at
// start, respecting strings and escapes. It only balances braces and brackets;
// the caller validates the result as JSON.
func scanBalancedJSON(text string, start int) (int, bool) {
	var stack []byte
	inString := false
	escaped := false
	for index := start; index < len(text); index++ {
		ch := text[index]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			switch ch {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{':
			stack = append(stack, '}')
		case '[':
			stack = append(stack, ']')
		case '}', ']':
			if len(stack) == 0 || stack[len(stack)-1] != ch {
				return 0, false
			}
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				return index + 1, true
			}
		}
	}
	return 0, false
}

// prettyJSONSegment indents one valid JSON object or array. It returns "" when
// the segment does not decode, so the caller can keep the original bytes.
// json.Indent preserves the document's key order; a map round-trip would sort
// it and make the display differ from what the tool wrote.
func prettyJSONSegment(segment string) string {
	if !json.Valid([]byte(segment)) {
		return ""
	}
	var pretty bytes.Buffer
	if json.Indent(&pretty, []byte(segment), "", "  ") != nil {
		return ""
	}
	return pretty.String()
}
