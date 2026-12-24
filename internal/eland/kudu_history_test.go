// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import "testing"

func TestKuduHistoryDirLivesBesideSassabyMount(t *testing.T) {
	for _, root := range []string{"/home/eland/registry/fleet", "/home/eland/registry/fleet/"} {
		if got, want := KuduHistoryDir(root), "/home/eland/.kudu-history/registry/fleet"; got != want {
			t.Fatalf("KuduHistoryDir(%q) = %q, want %q", root, got, want)
		}
	}
	client := KuduLeases{Root: "/home/eland/registry/fleet"}
	if got, want := client.clientOptions().HistoryDir, "/home/eland/.kudu-history/registry/fleet"; got != want {
		t.Fatalf("derived HistoryDir = %q, want %q", got, want)
	}
	if got, want := (KuduLeases{Root: "/x/registry/fleet", HistoryDir: "/override"}).clientOptions().HistoryDir, "/override"; got != want {
		t.Fatalf("explicit HistoryDir = %q, want %q", got, want)
	}
}
