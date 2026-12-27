// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package registry

import (
	"os"
	"testing"
)

// TestMain keeps the cross-process usage cache out of the operator's real cache
// directory.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "oribi-usage-cache-")
	if err == nil {
		usageCacheRoot = dir
	}
	code := m.Run()
	if err == nil {
		os.RemoveAll(dir)
	}
	os.Exit(code)
}

// A cached total is used only for the exact journal segments it was measured
// from; a grown or replaced journal is a miss.
func TestDiskUsageCacheIsBoundToTheSegmentSignature(t *testing.T) {
	dir := t.TempDir()
	recorded := 1.5
	usage := rawUsage{
		input: 100, cached: 20, output: 30, reasoning: 5,
		recorded: &recorded,
		unpriced: []unpricedUsage{{Provider: "vercel", Model: "model-x", Input: 10, Cached: 2, Output: 3}},
	}
	storeRawUsage(dir, "segments-a", usage)
	cached, ok := loadRawUsage(dir, "segments-a")
	if !ok {
		t.Fatal("a stored total was not found")
	}
	if cached.input != 100 || cached.cached != 20 || cached.output != 30 || cached.reasoning != 5 {
		t.Fatalf("cached usage = %+v", cached)
	}
	if cached.recorded == nil || *cached.recorded != 1.5 || len(cached.unpriced) != 1 {
		t.Fatalf("cached charge = %+v", cached)
	}
	if _, ok := loadRawUsage(dir, "segments-b"); ok {
		t.Fatal("a changed journal signature was served from the cache")
	}
}
