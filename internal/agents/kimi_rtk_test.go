package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func TestKimiRtkHookRoundTrip(t *testing.T) {
	const user = `default_model = "a/b" # mine

[providers."a"]
type = "openai"
api_key = "k"

[[hooks]]
event = "PreToolUse"
matcher = "Bash"
command = "node guard.mjs rtk-hook kimi"

[[permission.rules]]
decision = "deny"
pattern = "Bash(rm -rf*)"
`
	const next = "\n# theme notes\n[thinking]\nenabled = true\n"
	for name, eol := range map[string]string{"lf": "\n", "crlf": "\r\n"} {
		t.Run(name, func(t *testing.T) {
			util.SetHomeOverride(t.TempDir())
			t.Cleanup(func() { util.SetHomeOverride("") })
			util.PinToklessPersisted("/opt/my tools/tokless")
			t.Cleanup(func() { util.PinToklessPersisted("") })
			dir := t.TempDir()
			t.Setenv("KIMI_CODE_HOME", dir)
			file := filepath.Join(dir, "config.toml")
			original := strings.ReplaceAll(user, "\n", eol)
			write := func(s string) {
				t.Helper()
				if err := os.WriteFile(file, []byte(s), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			read := func() string {
				raw, _ := os.ReadFile(file)
				return string(raw)
			}
			write(original)
			if HasKimiRtkHook() {
				t.Fatal("foreign hook counted as managed")
			}
			if !InstallKimiRtkHook() || !HasKimiRtkHookCanonical() {
				t.Fatalf("hook not installed:\n%s", read())
			}
			installed := read()
			if !strings.HasPrefix(installed, original) || strings.Count(installed, "[[hooks]]") != 2 || strings.Count(installed, "[[permission.rules]]") != 3 {
				t.Fatalf("user config changed:\n%s", installed)
			}
			if !InstallKimiRtkHook() || read() != installed {
				t.Fatal("second install is not a no-op")
			}
			// Sections and comments added below the hook survive repair and removal.
			below := strings.ReplaceAll(next, "\n", eol)
			write(strings.Replace(installed, "timeout = 10", "timeout = 5", 1) + below)
			if HasKimiRtkHookCanonical() || !HasKimiRtkHook() {
				t.Fatal("stale hook reported canonical or missing")
			}
			if !InstallKimiRtkHook() || !HasKimiRtkHookCanonical() {
				t.Fatal("stale hook not repaired")
			}
			if !RemoveKimiRtkHook() || HasKimiRtkHook() || read() != original+below {
				t.Fatalf("removal did not restore the config:\n%q", read())
			}
		})
	}
}

// Earlier builds denied raw git and told the agent to run rtk; both rules must go.
func TestKimiRtkHookDropsLegacyRules(t *testing.T) {
	const before = "default_model = \"a/b\"\n"
	const legacy = `
[[permission.rules]]
decision = "allow"
pattern = "Bash(rtk git *)"
reason = "tokless: rtk git passes output filtering"

[[permission.rules]]
decision = "deny"
pattern = "Bash(git *)"
reason = "tokless: use Bash(rtk git ...) instead of raw git"
`
	const user = `
[[permission.rules]]
decision = "deny"
pattern = "Bash(git *)"
reason = "mine"
`
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	util.PinToklessPersisted("/opt/tokless")
	t.Cleanup(func() { util.PinToklessPersisted("") })
	dir := t.TempDir()
	t.Setenv("KIMI_CODE_HOME", dir)
	file := filepath.Join(dir, "config.toml")
	read := func() string { raw, _ := os.ReadFile(file); return string(raw) }
	for name, run := range map[string]func() bool{
		"install": func() bool {
			ok := InstallKimiRtkHook() && HasKimiRtkHookCanonical()
			if strings.Contains(read(), "tokless: use") || strings.Count(read(), "tokless: ") != 2 || !strings.HasPrefix(read(), before+user) {
				t.Errorf("after install:\n%s", read())
			}
			return ok && RemoveKimiRtkHook()
		},
		"uninstall": RemoveKimiRtkHook,
	} {
		if err := os.WriteFile(file, []byte(before+legacy+user), 0o600); err != nil {
			t.Fatal(err)
		}
		if !HasKimiRtkHook() || HasKimiRtkHookCanonical() {
			t.Fatalf("%s: legacy rules not detected", name)
		}
		if !run() || read() != before+user {
			t.Fatalf("%s left:\n%s", name, read())
		}
	}
}

func TestKimiRemoteSession(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KIMI_CODE_HOME", dir)
	for id, state := range map[string]string{
		"session_remote": `{"environmentId":"dev-box"}`,
		"session_local":  `{"environmentId":"local"}`,
		"session_unset":  `{}`,
	} {
		path := filepath.Join(dir, "sessions", "wd_x", id)
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "state.json"), []byte(state), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]bool{"session_remote": true, "session_local": false, "session_unset": false, "missing": false, "../wd_x/session_remote": false, "": false} {
		if got := KimiRemoteSession(id); got != want {
			t.Errorf("KimiRemoteSession(%q) = %v", id, got)
		}
	}
}

func TestKimiRtkHookRefusesInlineHooks(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	util.PinToklessPersisted("/opt/tokless")
	t.Cleanup(func() { util.PinToklessPersisted("") })
	dir := t.TempDir()
	t.Setenv("KIMI_CODE_HOME", dir)
	file := filepath.Join(dir, "config.toml")
	const inline = "hooks = [{ event = \"Stop\", command = \"x\" }]\n"
	if err := os.WriteFile(file, []byte(inline), 0o600); err != nil {
		t.Fatal(err)
	}
	if InstallKimiRtkHook() {
		t.Fatal("inline hooks array edited")
	}
	if raw, _ := os.ReadFile(file); string(raw) != inline {
		t.Fatalf("config changed: %s", raw)
	}
}

// An inline permission list cannot take the allow rule and must stay as it is.
func TestKimiRtkHookKeepsInlineRules(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	util.PinToklessPersisted("/opt/tokless")
	t.Cleanup(func() { util.PinToklessPersisted("") })
	dir := t.TempDir()
	t.Setenv("KIMI_CODE_HOME", dir)
	file := filepath.Join(dir, "config.toml")
	const inline = "[permission]\nrules = [{ decision = \"allow\", pattern = \"Read\" }]\n"
	if err := os.WriteFile(file, []byte(inline), 0o600); err != nil {
		t.Fatal(err)
	}
	if !InstallKimiRtkHook() || !HasKimiRtkHookCanonical() {
		t.Fatal("hook not installed")
	}
	if raw, _ := os.ReadFile(file); !strings.HasPrefix(string(raw), inline) || strings.Contains(string(raw), "[[permission.rules]]") {
		t.Fatalf("config changed: %s", raw)
	}
}

// One command per line; \n stands for a newline.
const kimiRuleAllows = `rtk git status
rtk git status --short
rtk git --no-pager log -3
rtk git log --oneline -10
rtk git log -n 5 --format='%h %s'
rtk git log --pretty=format:"%h %an"
rtk git log | head -5
rtk git diff --stat HEAD~1
rtk git diff main...ci-upgrade -- README.md
rtk git show HEAD:README.md
rtk git branch
rtk git branch -a
rtk git stash list
rtk docker ps
rtk ls
rtk ls -la src/
rtk read a.go --head-lines 20
rtk read /home/u/x/a.go
rtk grep -rn 'func (a|b)' --include='*.go' .
rtk grep -rn x . --exclude-dir=.git
rtk grep -rn foo src | head -20
rtk rg "foo bar" src
rtk find . -name '*.go' -type f
rtk find . -name .gitignore
rtk tree -L 2 -I 'node_modules|dist'
rtk tree --noreport
rtk wc -l a.go
rtk diff a b
rtk git status 2>&1
rtk git log -3 2>/dev/null && rtk ls
rtk git status; echo "---"; rtk git diff
rtk git log -3 || echo none
rtk git status\nrtk git log -3
rtk git stash show -p
rtk git worktree list
rtk git branch -vv --merged
git remote -v && rtk git status
git rev-parse --abbrev-ref HEAD && rtk git status
rtk grep -n "a\|b" x.go
rtk grep -rn "[a-z]*x$" .
rtk grep "\$HOME" a
rtk read "src/[id]/page.tsx"
rtk git diff HEAD~2`

const kimiRuleAsks = `rtk git push
rtk git push --force
rtk git commit -m x
rtk git branch foo
rtk git branch -D main
rtk git checkout .
rtk git stash
rtk git stash drop
rtk git -c core.pager=sh log
rtk git statusx
rtk git status; rm -rf x
rtk git status && rm x
rtk git status & rm x
rtk git status | sh
rtk git log | xargs rm
rtk git log | tee x
rtk git status > x
rtk git status 2>x
rtk git status 2>/dev/nullx
rtk git status\nrm x
rtk git status \nrm x
rtk git status; \nrm x
rtk ls $(rm x)
rtk ls ` + "`rm x`" + `
rtk ls "$(rm x)"
rtk ls "` + "`rm x`" + `"
rtk ls ${x}
rtk ls <(rm x)
rtk ls 'a'; rm 'b'
rtk ls "a"; rm "b"
rtk ls a'b'
rtk ls \
rtk read .env
rtk read .e'nv'
rtk read '.env'
rtk read .ENV
rtk read x/.env.local
rtk read .e*
rtk read ~/.ssh/id_rsa
rtk read ~/.aws/credentials
rtk read .git/config
rtk git diff --output=x
rtk git diff --outp=x
rtk git diff '--output=x'
rtk git diff "--output" x
rtk git log --ext-diff
rtk git log --format=%GS
rtk git log --format='%G?'
rtk git log --show-signature
rtk find . -delete
rtk find . '-delete'
rtk find . -exec rm x
rtk find . -exec rm {} +
rtk find . -okdir rm x
rtk find . -fprint x
rtk rg --pre=sh foo
rtk rg --pre sh foo
rtk rg '--pre' sh foo
rtk tree -o x
rtk tree -ao x
rtk tree '-o' x
rtk tree . -o x
rtk tree -R -H x
rtk proxy rm x
rtk go test ./...
rtk curl x
rtk
rm x
sudo rtk ls
PATH=. rtk ls
echo x > y
cd src && rtk git status && rtk ls
cd /home/u/x && rtk git status
cd evil.git\nrtk git status
rtk ls ~
rtk read ~/a.txt
rtk ls .git
rtk ls '.git'
rtk ls .git\nrtk ls
rtk git status\nrtk read .env
rtk git status\nrtk git push
rtk grep "a\" .; rm x
rtk grep "a\\"; rm "x"
rtk grep "$x" a
rtk grep "$(rm x)$" a
rtk grep "a\n$(rm x)" a
rtk git worktree add x
rtk git worktree list\nrtk git worktree remove x
rtk git branch --merged x
rtk git branch -v x
git remote -v update
git remote add x y
git push
rtk rg --hidden foo
rtk rg --no-ignore foo
rtk rg -uu foo
rtk rg foo -nu
rtk rg -. foo
rtk rg -z foo
rtk rg '-uu' foo
rtk ls; rtk rg -u foo`

func TestKimiRtkRuleAllowsOnlyReadOnlyCommands(t *testing.T) {
	for want, commands := range map[bool]string{true: kimiRuleAllows, false: kimiRuleAsks} {
		for _, command := range strings.Split(commands, "\n") {
			command = strings.ReplaceAll(command, `\n`, "\n")
			if got := KimiRtkRuleAllows(command); got != want {
				t.Errorf("allowed %q = %v", command, got)
			}
		}
	}
}
