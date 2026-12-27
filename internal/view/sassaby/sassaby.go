// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package sassaby reads collections through a mounted registry, using only the
// addressing the store itself documents.
//
// Two rules of the store's path grammar decide every read here:
//
//   - The dot helpers are terminal. `@table._last` yields the last data-record
//     *position*, and `@table._last.field` is EINVAL. The composable form is the
//     bracket form, `@table[_last].field`, so this package addresses rows with
//     brackets and fields with dots, never the other way round.
//   - An absent table and an empty table both answer ENOENT for `[_last]`, so a
//     missing row is a definite "no row", never an ambiguous zero.
//
// Every read ends with the store's metadata trailer. A data file without that
// trailer is not a file this package will interpret: the store publishes
// atomically, so a trailing metadata line is exactly what distinguishes a
// complete snapshot from a torn or foreign file. The token itself is treated as
// opaque, as the store instructs, and is never compared across reads.
//
// # Selector first, collection second
//
// A selector such as `@table[_last]` is a transfer optimization: it asks the
// store for one row instead of a file. Where the selector is not served — a
// plain directory holding the same bytes, which is how a conformance tree or a
// producer's fixture is written — this package reads the collection and takes
// the same row itself. The two paths return the same answer by construction, so
// this is not a semantic fallback: there is only one meaning of "the last row".
package sassaby

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// ErrNoRecord reports a table that is missing or empty. It is a definite
// answer, not a failure to read.
var ErrNoRecord = errors.New("no record")

// ErrMalformed reports bytes this package will not interpret: a file with no
// metadata trailer, or a line that is not a JSON object.
var ErrMalformed = errors.New("malformed collection")

// ErrTooLarge reports a whole-collection read past the caller's bound. The
// package refuses rather than truncates, because a truncated history read as a
// complete one is how a gap becomes a green.
var ErrTooLarge = errors.New("collection exceeds bound")

// boundedRead is the largest single read this package will perform when a whole
// collection is requested. Callers that need more must ask the store for a
// selector instead.
const boundedRead = 64 << 20

// Row is one data record: the raw canonical JSON of a single line, without the
// store's metadata trailer.
type Row struct {
	Bytes []byte
}

// Count returns the number of data records in the collection, or ErrNoRecord.
func Count(virtual string) (int64, error) {
	if data, err := readFile(virtual + "._count"); err == nil {
		body, err := stripTrailer(data)
		if err != nil {
			return 0, err
		}
		field := strings.TrimSpace(string(body))
		if field == "" {
			return 0, fmt.Errorf("%w: %s has no count", ErrMalformed, virtual)
		}
		var n int64
		if _, err := fmt.Sscanf(field, "%d", &n); err != nil {
			return 0, fmt.Errorf("%w: %s count %q is not an integer", ErrMalformed, virtual, field)
		}
		return n, nil
	} else if !errors.Is(err, ErrNoRecord) {
		return 0, err
	}
	rows, err := All(virtual)
	if err != nil {
		return 0, err
	}
	return int64(len(rows)), nil
}

// Last returns the last data record of the collection, or ErrNoRecord.
//
// This is the cheap path: one selector read, one record transferred, no history.
func Last(virtual string) (Row, error) {
	if row, err := selector(virtual + "[_last]"); err == nil {
		return row, nil
	} else if !errors.Is(err, ErrNoRecord) {
		return Row{}, err
	}
	rows, err := All(virtual)
	if err != nil {
		return Row{}, err
	}
	if len(rows) == 0 {
		return Row{}, fmt.Errorf("%w: %s is empty", ErrNoRecord, virtual)
	}
	return rows[len(rows)-1], nil
}

// Field returns one field of the last data record, or ErrNoRecord.
//
// field must be a dot-addressable key ([A-Za-z][A-Za-z0-9_]*). Any other key
// needs a quoted bracket selector, which this package will not synthesize: a
// guessed selector is a read the store did not authorize.
func Field(virtual, field string) ([]byte, error) {
	if !dotKey(field) {
		return nil, fmt.Errorf("%w: %q is not a dot-addressable key", ErrMalformed, field)
	}
	row, err := Last(virtual)
	if err != nil {
		return nil, err
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(row.Bytes, &object); err != nil {
		return nil, fmt.Errorf("%w: %s last row is not a JSON object: %v", ErrMalformed, virtual, err)
	}
	value, present := object[field]
	if !present {
		return nil, fmt.Errorf("%w: %s last row has no field %q", ErrNoRecord, virtual, field)
	}
	return value, nil
}

// At returns the data record at index, or ErrNoRecord.
func At(virtual string, index int64) (Row, error) {
	if index < 0 {
		return Row{}, fmt.Errorf("%w: negative index %d", ErrNoRecord, index)
	}
	if row, err := selector(fmt.Sprintf("%s[%d]", virtual, index)); err == nil {
		return row, nil
	} else if !errors.Is(err, ErrNoRecord) {
		return Row{}, err
	}
	rows, err := All(virtual)
	if err != nil {
		return Row{}, err
	}
	if index >= int64(len(rows)) {
		return Row{}, fmt.Errorf("%w: %s has %d row(s), index %d does not exist", ErrNoRecord, virtual, len(rows), index)
	}
	return rows[index], nil
}

// All returns every data record. It refuses a collection larger than the bound
// rather than returning a prefix of it.
func All(virtual string) ([]Row, error) {
	data, err := readFile(virtual)
	if err != nil {
		return nil, err
	}
	if len(data) > boundedRead {
		return nil, fmt.Errorf("%w: %s is %d bytes", ErrTooLarge, virtual, len(data))
	}
	body, err := stripTrailer(data)
	if err != nil {
		return nil, err
	}
	var rows []Row
	for _, line := range bytes.Split(body, []byte{'\n'}) {
		line = bytes.TrimRight(line, "\r")
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		rows = append(rows, Row{Bytes: append([]byte(nil), line...)})
	}
	return rows, nil
}

// SelectorsServed reports whether the store serves selector paths for a
// collection, which is what distinguishes a mount from a plain directory holding
// the same bytes.
//
// A caller uses it to choose a bounded selector scan over a whole-file read.
// Choosing the scan on a directory would read the whole file once per step, and
// that is worse than the read it was meant to replace.
func SelectorsServed(virtual string) bool {
	for _, probe := range []string{"[_last]", "._count"} {
		if _, err := os.Lstat(virtual + probe); err == nil {
			return true
		}
	}
	return false
}

// Exists reports whether a collection is present at all, without reading it.
func Exists(virtual string) (bool, error) {
	_, err := os.Lstat(virtual)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	default:
		return false, err
	}
}

func selector(virtual string) (Row, error) {
	body, err := raw(virtual)
	if err != nil {
		return Row{}, err
	}
	if len(body) == 0 {
		return Row{}, fmt.Errorf("%w: %s returned no data", ErrMalformed, virtual)
	}
	return Row{Bytes: body}, nil
}

// raw returns the payload bytes of a read, with the metadata trailer removed.
func raw(virtual string) ([]byte, error) {
	data, err := readFile(virtual)
	if err != nil {
		return nil, err
	}
	return stripTrailer(data)
}

func readFile(virtual string) ([]byte, error) {
	data, err := os.ReadFile(virtual)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrNoRecord, virtual)
		}
		// EINVAL is the store saying the path is not addressable at all: most
		// often a chunk directory where a collection file was expected.
		if strings.Contains(err.Error(), "invalid argument") {
			return nil, fmt.Errorf("%w: %s is not addressable (a chunk directory where a collection file was expected?)", ErrMalformed, virtual)
		}
		return nil, fmt.Errorf("read %s: %w", virtual, err)
	}
	return data, nil
}

// stripTrailer removes the store's trailing metadata record.
//
// The trailer is required. Its absence means the bytes are not a complete
// snapshot, so they are refused rather than parsed as if the last data line
// were the whole file.
func stripTrailer(data []byte) ([]byte, error) {
	trimmed := bytes.TrimRight(data, "\n")
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("%w: empty file with no metadata trailer", ErrMalformed)
	}
	cut := bytes.LastIndexByte(trimmed, '\n')
	last := trimmed
	if cut >= 0 {
		last = trimmed[cut+1:]
	}
	if !isTrailer(last) {
		return nil, fmt.Errorf("%w: no trailing metadata record", ErrMalformed)
	}
	if cut < 0 {
		return nil, nil
	}
	return trimmed[:cut], nil
}

func isTrailer(line []byte) bool {
	const prefix = `{"_metadata":{"fileVersion":"`
	const suffix = `"}}`
	line = bytes.TrimRight(line, "\r")
	if !bytes.HasPrefix(line, []byte(prefix)) || !bytes.HasSuffix(line, []byte(suffix)) {
		return false
	}
	inner := line[len(prefix) : len(line)-len(suffix)]
	if len(inner) != 64 {
		return false
	}
	for _, c := range inner {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func dotKey(field string) bool {
	if field == "" {
		return false
	}
	for i, c := range field {
		letter := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
		digit := c >= '0' && c <= '9'
		if i == 0 && !letter {
			return false
		}
		if i > 0 && !letter && !digit && c != '_' {
			return false
		}
	}
	return true
}
