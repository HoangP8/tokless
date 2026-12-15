package util

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGatherVersionsReportsHeadroomPresence(t *testing.T) {
	home := t.TempDir()
	SetHomeOverride(home)
	t.Setenv("TOKLESS_TEST", "1")
	t.Cleanup(func() { SetHomeOverride("") })
	info, ok := GatherVersions()["headroom"]
	if !ok || info.Channel != "uv" || info.Present {
		t.Fatalf("headroom version info = %#v, exists=%v", info, ok)
	}
}

func TestHeadroomDistInfoVersionPosixAndWindowsLayouts(t *testing.T) {
	home := t.TempDir()
	SetHomeOverride(home)
	t.Cleanup(func() { SetHomeOverride("") })
	site := filepath.Join(HeadroomPathsResolved().Tools, "headroom-ai", "lib", "python3.13", "site-packages")
	if err := os.MkdirAll(filepath.Join(site, "headroom_ai-0.35.0.dist-info"), 0o755); err != nil {
		t.Fatal(err)
	}
	if v := headroomDistInfoVersion(); v == nil || *v != "0.35.0" {
		t.Fatalf("posix layout: got %v, want 0.35.0", v)
	}
	winSite := filepath.Join(HeadroomPathsResolved().Tools, "headroom-ai", "Lib", "site-packages")
	if err := os.MkdirAll(filepath.Join(winSite, "headroom_ai-0.37.0.dist-info"), 0o755); err != nil {
		t.Fatal(err)
	}
	if v := headroomDistInfoVersion(); v == nil || *v != "0.37.0" {
		t.Fatalf("windows layout wins on higher semver: got %v, want 0.37.0", v)
	}
	if err := os.MkdirAll(filepath.Join(site, "headroom_ai-0.36.0.dist-info"), 0o755); err != nil {
		t.Fatal(err)
	}
	if v := headroomDistInfoVersion(); v == nil || *v != "0.37.0" {
		t.Fatalf("max semver across dist-infos: got %v, want 0.37.0", v)
	}
}

func TestHeadroomDistInfoVersionUVToolLayout(t *testing.T) {
	home := t.TempDir()
	SetHomeOverride(home)
	t.Cleanup(func() { SetHomeOverride("") })
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	site := filepath.Join(uvDefaultToolDir(), "headroom-ai", "lib", "python3.13", "site-packages")
	dist := filepath.Join(site, "headroom_ai-0.35.0.dist-info")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "METADATA"), []byte("Metadata-Version: 2.1\nName: headroom-ai\nVersion: 0.35.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := headroomDistInfoVersion(); v == nil || *v != "0.35.0" {
		t.Fatalf("uv tool layout: got %v, want 0.35.0", v)
	}
	if v := HeadroomMetadataVersion(); v != nil {
		t.Fatalf("managed metadata must ignore the uv default tool dir: got %v", *v)
	}
	if v := HeadroomInstalledVersion(); v == nil || *v != "0.35.0" {
		t.Fatalf("unmanaged fallback: got %v, want 0.35.0", v)
	}
	if err := os.WriteFile(filepath.Join(dist, "METADATA"), []byte("Version: 0.36.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := headroomDistInfoVersion(); v == nil || *v != "0.36.0" {
		t.Fatalf("METADATA parse: got %v, want 0.36.0", v)
	}
	other := t.TempDir()
	t.Setenv("UV_TOOL_DIR", other)
	otherDist := filepath.Join(other, "headroom-ai", "Lib", "site-packages", "headroom_ai-0.38.0.dist-info")
	if err := os.MkdirAll(otherDist, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherDist, "METADATA"), []byte("Version: 0.38.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := headroomDistInfoVersion(); v == nil || *v != "0.38.0" {
		t.Fatalf("UV_TOOL_DIR layout: got %v, want 0.38.0", v)
	}
	if err := os.Remove(filepath.Join(otherDist, "METADATA")); err != nil {
		t.Fatal(err)
	}
	if v := headroomDistInfoVersion(); v == nil || *v != "0.38.0" {
		t.Fatalf("dirname fallback: got %v, want 0.38.0", v)
	}
}

func writeHeadroomDistInfo(t *testing.T, tools, version string) {
	t.Helper()
	dist := filepath.Join(tools, "headroom-ai", "lib", "python3.13", "site-packages", "headroom_ai-"+version+".dist-info")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "METADATA"), []byte("Version: "+version+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// #77: a newer headroom in another uv tool dir must not mask the managed one tokless runs.
func TestHeadroomVersionFollowsManagedEnv(t *testing.T) {
	home := t.TempDir()
	SetHomeOverride(home)
	t.Cleanup(func() { SetHomeOverride("") })
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	t.Setenv("UV_TOOL_DIR", "")
	writeHeadroomDistInfo(t, HeadroomPathsResolved().Tools, "0.5.15")
	writeHeadroomDistInfo(t, uvDefaultToolDir(), "0.46.0")
	if err := os.MkdirAll(filepath.Dir(HeadroomBin()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(HeadroomBin(), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if v := HeadroomMetadataVersion(); v == nil || *v != "0.5.15" {
		t.Fatalf("metadata: got %v, want managed 0.5.15", v)
	}
	if v := HeadroomInstalledVersion(); v == nil || *v != "0.5.15" {
		t.Fatalf("installed: got %v, want managed 0.5.15", v)
	}
}

func TestHeadroomReceiptPythonAndSitePackages(t *testing.T) {
	home := t.TempDir()
	SetHomeOverride(home)
	t.Cleanup(func() { SetHomeOverride("") })
	env := filepath.Join(HeadroomPathsResolved().Tools, "headroom-ai")
	if got := HeadroomReceiptPython(); got != "" {
		t.Fatalf("no receipt: got %q", got)
	}
	if IsWin {
		if got, want := HeadroomSitePackages(), filepath.Join(env, "Lib", "site-packages"); got != want {
			t.Fatalf("windows site-packages: got %q, want %q", got, want)
		}
		return
	}
	if got, want := HeadroomSitePackages(), filepath.Join(env, "lib", "python3.13", "site-packages"); got != want {
		t.Fatalf("default site-packages: got %q, want %q", got, want)
	}
	site314 := filepath.Join(env, "lib", "python3.14", "site-packages")
	if err := os.MkdirAll(site314, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := HeadroomSitePackages(); got != site314 {
		t.Fatalf("glob site-packages: got %q, want %q", got, site314)
	}
	receipt := "[tool]\nrequirements = [{ name = \"headroom-ai\", extras = [\"proxy\"], specifier = \">=0.34.0\" }]\npython = \"3.12\"\n"
	if err := os.WriteFile(filepath.Join(env, "uv-receipt.toml"), []byte(receipt), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := HeadroomReceiptPython(); got != "3.12" {
		t.Fatalf("receipt python: got %q, want 3.12", got)
	}
	if got := HeadroomSitePackages(); got != site314 {
		t.Fatalf("receipt dir missing must fall back to the existing dir: got %q", got)
	}
	site312 := filepath.Join(env, "lib", "python3.12", "site-packages")
	if err := os.MkdirAll(site312, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := HeadroomSitePackages(); got != site312 {
		t.Fatalf("receipt site-packages: got %q, want %q", got, site312)
	}
}
