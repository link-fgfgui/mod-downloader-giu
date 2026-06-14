package main

import (
	"os"
	"path/filepath"
	"testing"

	"mod-downloader/global"
)

func TestLoadVersionsFromDiskSkipsInvalidInstances(t *testing.T) {
	mcDir := t.TempDir()
	writeVersionJSON(t, mcDir, "valid", `{
		"id": "valid",
		"patches": [
			{"id": "game", "version": "1.21.1"},
			{"id": "fabric", "version": "0.16.0"}
		]
	}`)
	writeVersionJSON(t, mcDir, "vanilla", `{"id": "vanilla", "inheritsFrom": "1.21.1"}`)
	writeVersionJSON(t, mcDir, "missing-minecraft", `{"id": "missing-minecraft", "patches": [{"id": "fabric"}]}`)

	global.SetMinecraftDir(mcDir)
	t.Cleanup(func() {
		global.SetMinecraftDir("")
		global.InvalidateVersions()
	})

	versions := loadVersionsFromDisk(mcDir)
	if len(versions) != 1 {
		t.Fatalf("version count = %d, want 1: %#v", len(versions), versions)
	}
	if versions[0].ID != "valid" || versions[0].MinecraftVersion != "1.21.1" || versions[0].ModLoader != "fabric" {
		t.Fatalf("version = %#v", versions[0])
	}
}

func TestSelectVersionRefreshesOnlySelectedMods(t *testing.T) {
	mcDir := t.TempDir()
	writeVersionJSON(t, mcDir, "selected", `{
		"id": "selected",
		"patches": [
			{"id": "game", "version": "1.21.1"},
			{"id": "fabric", "version": "0.16.0"}
		]
	}`)
	writeVersionJSON(t, mcDir, "other", `{
		"id": "other",
		"patches": [
			{"id": "game", "version": "1.20.1"},
			{"id": "forge", "version": "47.0.0"}
		]
	}`)

	global.SetMinecraftDir(mcDir)
	t.Cleanup(func() {
		global.SetMinecraftDir("")
		global.InvalidateVersions()
		global.ClearLocalMods()
	})
	loadVersionsFromDisk(mcDir)

	app := NewApp()
	selected := app.SelectVersion("selected")
	if selected.ID != "selected" || selected.MinecraftVersion != "1.21.1" || selected.ModLoader != "fabric" {
		t.Fatalf("selected = %#v", selected)
	}

	cached, ok := global.GetVersionByKey("other")
	if !ok {
		t.Fatal("other version missing from cache")
	}
	if cached.Mods != nil {
		t.Fatalf("other version mods = %#v, want nil", cached.Mods)
	}
}

func TestSelectVersionPanicsForInvalidOrMissingVersion(t *testing.T) {
	mcDir := t.TempDir()
	global.SetMinecraftDir(mcDir)
	global.SetVersionsForDir(mcDir, nil)
	t.Cleanup(func() {
		global.SetMinecraftDir("")
		global.InvalidateVersions()
	})

	app := NewApp()
	assertPanic(t, func() {
		app.SelectVersion("missing")
	})
}

func writeVersionJSON(t *testing.T, mcDir, id, body string) {
	t.Helper()
	versionDir := filepath.Join(mcDir, "versions", id)
	if err := os.MkdirAll(versionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(versionDir, id+".json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func assertPanic(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic")
		}
	}()
	fn()
}
