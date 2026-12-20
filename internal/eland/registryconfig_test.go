// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"log"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadRegistryConfigAbsentIsEmpty(t *testing.T) {
	config, err := LoadRegistryConfig(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil {
		t.Fatal(err)
	}
	if config.RegistryDirectory != "" || config.Mount.Ensure {
		t.Fatalf("config = %+v", config)
	}
}

func TestLoadRegistryConfigExpandsHomeAndValidates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "registry.json")
	body := `{
  "version": 1,
  "registryDirectory": "~/eland/registry",
  "mount": {
    "ensure": true,
    "sassaby": "~/bin/sassaby",
    "sourceDirectory": "~/eland/sassaby/store",
    "waitSeconds": 5
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	config, err := LoadRegistryConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	if config.RegistryDirectory != filepath.Join(home, "eland/registry") {
		t.Fatalf("registryDirectory = %q", config.RegistryDirectory)
	}
	if config.Mount.SourceDirectory != filepath.Join(home, "eland/sassaby/store") || !config.Mount.Ensure {
		t.Fatalf("mount = %+v", config.Mount)
	}
}

func TestLoadRegistryConfigRefusesMalformed(t *testing.T) {
	for name, body := range map[string]string{
		"version":               `{"version": 2}`,
		"relative registry":     `{"version": 1, "registryDirectory": "registry"}`,
		"ensure without source": `{"version": 1, "mount": {"ensure": true}}`,
		"unknown field":         `{"version": 1, "extra": true}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "registry.json")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadRegistryConfig(path); err == nil {
				t.Fatalf("%s was accepted", name)
			}
		})
	}
}

func TestParseSassabyMount(t *testing.T) {
	document := "36 25 0:32 / /home/u/eland/registry rw,nosuid,nodev shared:1 - fuse.sassaby sassaby rw,user_id=1\n" +
		"37 25 0:33 / /home/u/other rw shared:2 - ext4 /dev/sda1 rw\n"
	if !parseSassabyMount(document, "/home/u/eland/registry") {
		t.Fatal("the sassaby mount was not found")
	}
	if parseSassabyMount(document, "/home/u/other") {
		t.Fatal("a non-sassaby mount was accepted")
	}
	if parseSassabyMount(document, "/home/u/missing") {
		t.Fatal("a missing mountpoint was accepted")
	}
}

func TestEnsureRegistryMountAllowsAPlainDirectoryWhenNotEnsuring(t *testing.T) {
	dir := t.TempDir()
	if err := EnsureRegistryMount(RegistryConfig{RegistryDirectory: dir}, log.New(os.Stderr, "", 0)); err != nil {
		t.Fatalf("a plain directory was refused: %v", err)
	}
}

func TestLoadRegistryConfigExpandsProjects(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "oribi")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "registry.json")
	body := `{"version":1,"projects":["` + project + `"]}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	config, err := LoadRegistryConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(config.Projects) != 1 || config.Projects[0] != project {
		t.Fatalf("projects = %v", config.Projects)
	}
}

func TestLoadRegistryConfigRefusesRelativeProject(t *testing.T) {
	path := filepath.Join(t.TempDir(), "registry.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"projects":["oribi"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRegistryConfig(path); err == nil {
		t.Fatal("a relative project root was accepted")
	}
}

func TestRegistryControlSocket(t *testing.T) {
	storage := t.TempDir()
	want := filepath.Join(storage, ".sassaby", "control.sock")
	if got := RegistryControlSocket(RegistryConfig{StorageRoot: storage, Mount: MountConfig{Ensure: true}}); got != want {
		t.Fatalf("derived control socket = %q, want %q", got, want)
	}
	if got := RegistryControlSocket(RegistryConfig{StorageRoot: storage, Mount: MountConfig{ControlSocket: "/run/user/1000/sassaby.sock"}}); got != "/run/user/1000/sassaby.sock" {
		t.Fatalf("explicit control socket = %q", got)
	}
	if got := RegistryControlSocket(RegistryConfig{StorageRoot: storage}); got != "" {
		t.Fatalf("externally managed mount without controlSocket = %q, want disabled", got)
	}
}

func TestLoadRegistryConfigRefusesControlSocketInsideRegistry(t *testing.T) {
	registry := t.TempDir()
	path := filepath.Join(t.TempDir(), "registry.json")
	body := `{"version":1,"registryDirectory":"` + registry + `","mount":{"controlSocket":"` + filepath.Join(registry, "control.sock") + `"}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRegistryConfig(path); err == nil {
		t.Fatal("a control socket inside the registry was accepted")
	}
}
