// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import "testing"

func TestDerivedStateDir(t *testing.T) {
	tests := []struct {
		name        string
		storageRoot string
		issue       string
		want        string
	}{
		{
			name:        "sanitizes dots",
			storageRoot: "/srv/eland",
			issue:       "ayode-institute/codermerlin.academy-backend#4979",
			want:        "/srv/eland/codermerlin-academy-backend/4979/state",
		},
		{
			name:        "plain project",
			storageRoot: "/srv/eland",
			issue:       "owner/project#1",
			want:        "/srv/eland/project/1/state",
		},
		{
			name:        "missing storage root",
			storageRoot: "",
			issue:       "owner/project#1",
			want:        "",
		},
		{
			name:        "missing issue number",
			storageRoot: "/srv/eland",
			issue:       "owner/project",
			want:        "",
		},
		{
			name:        "non-decimal issue",
			storageRoot: "/srv/eland",
			issue:       "owner/project#abc",
			want:        "",
		},
		{
			name:        "empty project",
			storageRoot: "/srv/eland",
			issue:       "owner/#1",
			want:        "",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := derivedStateDir(test.storageRoot, test.issue); got != test.want {
				t.Fatalf("derivedStateDir(%q, %q) = %q, want %q", test.storageRoot, test.issue, got, test.want)
			}
		})
	}
}

func TestResolveStateDirPrefersSessionStorage(t *testing.T) {
	session := SessionRow{Issue: "owner/codermerlin.academy-backend#4979"}
	if got := resolveStateDir(session, "/srv/eland"); got != "/srv/eland/codermerlin-academy-backend/4979/state" {
		t.Fatalf("derived state dir = %q", got)
	}
	session.Storage = &SessionStorage{StateDir: "/srv/run/state"}
	if got := resolveStateDir(session, "/srv/eland"); got != "/srv/run/state" {
		t.Fatalf("session state dir = %q", got)
	}
	session.Storage.StateDir = "relative/state"
	if got := resolveStateDir(session, "/srv/eland"); got != "/srv/eland/codermerlin-academy-backend/4979/state" {
		t.Fatalf("relative session state dir = %q", got)
	}
	if got := resolveStateDir(SessionRow{Issue: "owner/project#1"}, ""); got != "" {
		t.Fatalf("state dir without a storage root = %q", got)
	}
}
