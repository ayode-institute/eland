// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package sassaby

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeCollection writes a collection file exactly as the store presents it:
// data lines, then the metadata trailer.
func writeCollection(t *testing.T, dir, name string, rows ...string) string {
	t.Helper()
	data := []byte(strings.Join(rows, "\n") + "\n")
	sum := sha256.Sum256(data)
	path := filepath.Join(dir, name)
	body := append(data, []byte(`{"_metadata":{"fileVersion":"`+hex.EncodeToString(sum[:])+`"}}`+"\n")...)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAllStripsTrailer(t *testing.T) {
	dir := t.TempDir()
	path := writeCollection(t, dir, "@rows", `{"a":1}`, `{"a":2}`)
	rows, err := All(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2", len(rows))
	}
	if string(rows[1].Bytes) != `{"a":2}` {
		t.Fatalf("second row = %s", rows[1].Bytes)
	}
}

func TestRefusesTornFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "@torn")
	if err := os.WriteFile(path, []byte(`{"a":1}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := All(path); !errors.Is(err, ErrMalformed) {
		t.Fatalf("All(torn) error = %v, want ErrMalformed", err)
	}
}

func TestMissingCollectionIsNoRecord(t *testing.T) {
	dir := t.TempDir()
	if _, err := All(filepath.Join(dir, "@absent")); !errors.Is(err, ErrNoRecord) {
		t.Fatalf("error = %v, want ErrNoRecord", err)
	}
	if _, err := Last(filepath.Join(dir, "@absent")); !errors.Is(err, ErrNoRecord) {
		t.Fatalf("Last error = %v, want ErrNoRecord", err)
	}
	if _, err := Count(filepath.Join(dir, "@absent")); !errors.Is(err, ErrNoRecord) {
		t.Fatalf("Count error = %v, want ErrNoRecord", err)
	}
}

// TestLastUsesBracketSelector pins the grammar: the dot helper is terminal, so a
// row is addressed `[_last]` and a field `[_last].name`, never `._last.name`.
func TestLastUsesBracketSelector(t *testing.T) {
	dir := t.TempDir()
	row := `{"verdict":"working"}`
	writeCollection(t, dir, "@liveness[_last]", row)
	got, err := Last(filepath.Join(dir, "@liveness"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Bytes) != row {
		t.Fatalf("Last = %s, want %s", got.Bytes, row)
	}
}

func TestFieldRefusesNonDotKey(t *testing.T) {
	dir := t.TempDir()
	if _, err := Field(filepath.Join(dir, "@x"), "a.b"); !errors.Is(err, ErrMalformed) {
		t.Fatalf("error = %v, want ErrMalformed", err)
	}
	if _, err := Field(filepath.Join(dir, "@x"), "1field"); !errors.Is(err, ErrMalformed) {
		t.Fatalf("error = %v, want ErrMalformed", err)
	}
}

func TestCountReadsIntegerWithTrailer(t *testing.T) {
	dir := t.TempDir()
	writeCollection(t, dir, "@rows._count", "4")
	count, err := Count(filepath.Join(dir, "@rows"))
	if err != nil {
		t.Fatal(err)
	}
	if count != 4 {
		t.Fatalf("count = %d, want 4", count)
	}
}

func TestExists(t *testing.T) {
	dir := t.TempDir()
	path := writeCollection(t, dir, "@present", `{}`)
	present, err := Exists(path)
	if err != nil || !present {
		t.Fatalf("Exists(present) = %v, %v", present, err)
	}
	absent, err := Exists(filepath.Join(dir, "@absent"))
	if err != nil || absent {
		t.Fatalf("Exists(absent) = %v, %v", absent, err)
	}
}
