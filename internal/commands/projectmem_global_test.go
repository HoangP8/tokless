package commands

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/tools"
	"github.com/HoangP8/tokless/internal/util"
)

// globalHomeLayout builds root/{.git, home/{.git, .projectmem}, home/repo/.git, home/sub, home/plain}
// with home as the user's home, like a dotfiles HOME holding projectmem's global store.
func globalHomeLayout(t *testing.T) (root, home string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if looksLikeProject(findProjectDir(filepath.Dir(root))) {
		t.Skip("temp dir sits inside a project")
	}
	home = filepath.Join(root, "home")
	for _, d := range []string{".git", "home/.git", "home/.projectmem", "home/repo/.git", "home/sub", "home/plain"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	return root, home
}

func chdirTest(t *testing.T, dir string) {
	t.Helper()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
}

func TestLooksLikeProjectExcludesHomeAndGlobalStore(t *testing.T) {
	root, home := globalHomeLayout(t)
	store := filepath.Join(root, "store")
	if err := os.MkdirAll(filepath.Join(store, ".projectmem"), 0o755); err != nil {
		t.Fatal(err)
	}
	pm := filepath.Join(root, "pm", ".projectmem")
	if err := os.MkdirAll(pm, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pm, "config.toml"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]bool{
		root:                        false, // ancestor of home
		home:                        false,
		filepath.Join(home, "repo"): true,
		store:                       false, // bare .projectmem is projectmem's global store
		filepath.Dir(pm):            true,
	} {
		if got := looksLikeProject(dir); got != want {
			t.Errorf("looksLikeProject(%s) = %v, want %v", dir, got, want)
		}
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(root, "link")
		if err := os.Symlink(home, link); err != nil {
			t.Fatal(err)
		}
		if looksLikeProject(link) {
			t.Error("symlink to home counted as project")
		}
	}
}

func TestProjectmemRootPinsOnlyRealProjects(t *testing.T) {
	root, home := globalHomeLayout(t)
	outside := filepath.Join(root, "outside")
	if err := os.Mkdir(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ cwd, workspace, want string }{
		{home, "", ""},
		{filepath.Join(home, "sub"), "", ""},
		{outside, "", ""}, // app dir outside home
		{filepath.Join(home, "repo"), "", filepath.Join(home, "repo")},
		{home, "${workspaceFolder}", ""},
		{home, filepath.Join(home, "repo"), filepath.Join(home, "repo")},
		{home, filepath.Join(home, "plain"), filepath.Join(home, "plain")},
		{home, home, ""},
		{home, root, ""},
		{home, filepath.Join(home, "missing"), ""},
	}
	for _, c := range cases {
		chdirTest(t, c.cwd)
		if got := projectmemRoot(c.workspace); got != c.want {
			t.Errorf("cwd=%s workspace=%q: projectmemRoot = %q, want %q", c.cwd, c.workspace, got, c.want)
		}
	}
}

func TestProjectmemInstructionsAddGlobalHintOnlyWhenUnpinned(t *testing.T) {
	if got := mcpInitializeInstructions("projectmem", []string{"PATH=/bin", "PROJECTMEM_ROOT=/repo"})(); got != tools.ProjectmemMcpInstructions {
		t.Fatalf("pinned instructions = %q", got)
	}
	got := mcpInitializeInstructions("projectmem", []string{"PATH=/bin"})()
	if !strings.HasPrefix(got, tools.ProjectmemMcpInstructions) || !strings.Contains(got, `project="`) {
		t.Fatalf("global instructions = %q", got)
	}
}

func TestResolveHookProjectDirSkipsNonProject(t *testing.T) {
	_, home := globalHomeLayout(t)
	for _, dir := range []string{home, filepath.Join(home, "sub")} {
		input := []byte(`{"workspaceRoot":` + strconv.Quote(dir) + `}`)
		if got := resolveHookProjectDirFromInput(input); got != "" {
			t.Errorf("hook dir for %s = %q, want empty", dir, got)
		}
	}
}
