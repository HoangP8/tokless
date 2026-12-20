package tools

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func TestProjectmemRuleFileRefusesSymlinks(t *testing.T) {
	f := projectmemRuleFile{agent: "cline", path: filepath.Join(".clinerules", "projectmem-context.md")}
	marker := "## projectmem context (budget: 800 tokens)\nhello\n"

	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, ".clinerules")); err == nil {
		target := filepath.Join(outside, "projectmem-context.md")
		if err := os.WriteFile(target, []byte(marker), 0o644); err != nil {
			t.Fatal(err)
		}
		projectmemRemoveRuleFile(root, f)
		if _, err := os.Stat(target); err != nil {
			t.Fatal("rule file removed through symlinked parent")
		}
		legacy := filepath.Join(outside, "tokless-projectmem.md")
		if err := os.WriteFile(legacy, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
		projectmemRemoveLegacyRuleFile(root, f)
		if _, err := os.Stat(legacy); err != nil {
			t.Fatal("legacy rule removed through symlinked parent")
		}
	}

	root2 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root2, ".clinerules"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(outside, "leaf-target.md")
	if err := os.WriteFile(target, []byte(marker), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root2, ".clinerules", "projectmem-context.md")); err == nil {
		projectmemRemoveRuleFile(root2, f)
		if _, err := os.Stat(target); err != nil {
			t.Fatal("symlink target removed")
		}
	}
}

func TestRefreshProjectmemRuleFilesSkipsSymlinkParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake pjm shell script")
	}
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	t.Setenv("TOKLESS_TEST", "1")
	if ok, err := core.GetTool("projectmem").WireFor["cursor"](core.RunOpts{}); !ok || err != nil {
		t.Fatalf("wire cursor: ok=%v err=%v", ok, err)
	}
	t.Setenv("TOKLESS_TEST", "")

	bin := t.TempDir()
	script := filepath.Join(bin, "pjm")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '## projectmem context (budget: 800 tokens)\\nhello\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".projectmem"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, ".cursor")); err == nil {
		RefreshProjectmemRuleFiles(root)
		if _, err := os.Stat(filepath.Join(outside, "rules", "projectmem-context.mdc")); err == nil {
			t.Fatal("rule file written through symlinked .cursor")
		}
	}

	rootOK := t.TempDir()
	if err := os.MkdirAll(filepath.Join(rootOK, ".projectmem"), 0o755); err != nil {
		t.Fatal(err)
	}
	RefreshProjectmemRuleFiles(rootOK)
	if _, err := os.Stat(filepath.Join(rootOK, ".cursor", "rules", "projectmem-context.mdc")); err != nil {
		t.Fatalf("normal rule file not written: %v", err)
	}
}
