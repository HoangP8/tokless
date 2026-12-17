package util

import (
	"strings"
	"testing"
)

func mcpBlock() *TomlBlock {
	b := NewTomlBlock("mcp_servers.codegraph")
	b.Set("command", "codegraph")
	b.Set("args", []string{"serve", "--mcp"})
	b.Set("enabled", true)
	return b
}

// (1) CRLF / trailing space / indented / BOM headers must be found, not
// duplicated, and the file style preserved.
func TestUpsertBlockHeaderShapes(t *testing.T) {
	cases := map[string]string{
		"crlf":     "[mcp_servers.codegraph]\r\ncommand = \"old\"\r\n",
		"trailing": "[mcp_servers.codegraph]  \ncommand = \"old\"\n",
		"indented": "  [mcp_servers.codegraph]\ncommand = \"old\"\n",
		"comment":  "[mcp_servers.codegraph] # mine\ncommand = \"old\"\n",
		"bom":      "\uFEFF[mcp_servers.codegraph]\ncommand = \"old\"\n",
		"bom-crlf": "\uFEFF[mcp_servers.codegraph]\r\ncommand = \"old\"\r\n",
	}
	for name, src := range cases {
		out := UpsertBlock(src, mcpBlock(), false)
		if n := strings.Count(out, "[mcp_servers.codegraph]"); n != 1 {
			t.Errorf("%s: %d headers, want 1:\n%q", name, n, out)
		}
		if strings.Contains(out, `"old"`) {
			t.Errorf("%s: stale command kept:\n%q", name, out)
		}
		if !strings.Contains(out, `command = "codegraph"`) {
			t.Errorf("%s: new command missing:\n%q", name, out)
		}
		if strings.Contains(src, "\r\n") && !strings.Contains(out, "\r\n") {
			t.Errorf("%s: CRLF style lost:\n%q", name, out)
		}
		if strings.HasPrefix(src, "\uFEFF") && !strings.HasPrefix(out, "\uFEFF") {
			t.Errorf("%s: BOM lost:\n%q", name, out)
		}
		if out2 := UpsertBlock(out, mcpBlock(), false); out != out2 {
			t.Errorf("%s: not idempotent:\n1:%q\n2:%q", name, out, out2)
		}
	}
}

// (2) Child tables and unmanaged direct keys survive upsert; remove
// deletes the block together with its children (see 2c).
func TestUpsertPreserveChildAndUserKeys(t *testing.T) {
	src := "[mcp_servers.codegraph]\ncommand = \"old\"\nstartup_timeout_sec = 30\n# my note\n\n[mcp_servers.codegraph.env]\nTOKEN = \"secret\"\n\n[other]\nx = 1\n"
	out := UpsertBlock(src, mcpBlock(), false)
	for _, want := range []string{"startup_timeout_sec = 30", "# my note", "[mcp_servers.codegraph.env]", `TOKEN = "secret"`, "[other]"} {
		if !strings.Contains(out, want) {
			t.Errorf("upsert dropped %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "startup_timeout_sec") > strings.Index(out, "[mcp_servers.codegraph.env]") {
		t.Errorf("user key landed inside env table:\n%s", out)
	}
	if out2 := UpsertBlock(out, mcpBlock(), false); out != out2 {
		t.Errorf("not idempotent:\n1:%q\n2:%q", out, out2)
	}
	removed := RemoveBlock(out, "mcp_servers.codegraph")
	if strings.Contains(removed, "mcp_servers.codegraph") || strings.Contains(removed, "secret") {
		t.Errorf("remove left block or env child behind:\n%s", removed)
	}
	if !strings.Contains(removed, "[other]") {
		t.Errorf("remove deleted sibling table:\n%s", removed)
	}
}

// (2c) Remove deletes child tables wherever they are — non-contiguous,
// nested, array-table, or orphaned without a parent — so no [header.env]
// secrets survive to keep the parent entry defined. Sibling tables
// (including a prefix-sharing name) and user keys outside survive.
func TestRemoveBlockDeletesChildrenAndSecrets(t *testing.T) {
	src := "user_top = 1\n\n[mcp_servers.codegraph]\ncommand = \"codegraph\"\n\n[other]\nx = 1\n\n[mcp_servers.codegraph.env]\nTOKEN = \"secret\"\n\n[mcp_servers.codegraph2.env]\nKEEP = \"sibling\"\n\n[[mcp_servers.codegraph.tools]]\nname = \"t\"\n"
	out := RemoveBlock(src, "mcp_servers.codegraph")
	for _, gone := range []string{"[mcp_servers.codegraph]", "[mcp_servers.codegraph.env]", "secret", "[[mcp_servers.codegraph.tools]]"} {
		if strings.Contains(out, gone) {
			t.Errorf("remove left %q behind:\n%s", gone, out)
		}
	}
	for _, want := range []string{"user_top = 1", "[other]", "x = 1", "[mcp_servers.codegraph2.env]", `KEEP = "sibling"`} {
		if !strings.Contains(out, want) {
			t.Errorf("remove dropped %q:\n%s", want, out)
		}
	}
	// Orphan child with no parent table (state left by older unwire).
	orphan := "[other]\nx = 1\n\n[mcp_servers.codegraph.env]\nTOKEN = \"secret\"\n"
	out = RemoveBlock(orphan, "mcp_servers.codegraph")
	if strings.Contains(out, "secret") || strings.Contains(out, "codegraph") {
		t.Errorf("orphan env child not removed:\n%s", out)
	}
	if !strings.Contains(out, "[other]") {
		t.Errorf("orphan remove dropped sibling:\n%s", out)
	}
	// Dotted-spacing child variant is removed too.
	spaced := "[mcp_servers.codegraph]\ncommand = \"x\"\n\n[mcp_servers.codegraph . env]\nTOKEN = \"secret\"\n"
	if out = RemoveBlock(spaced, "mcp_servers.codegraph"); strings.Contains(out, "secret") {
		t.Errorf("spaced env child not removed:\n%s", out)
	}
	// Absent block and absent children: unchanged.
	if got := RemoveBlock(orphan, "mcp_servers.absent"); got != orphan {
		t.Errorf("absent remove changed src:\n%q", got)
	}
}

// (2b) A rendered env map replaces the existing env child exactly once.
func TestUpsertBlockEnvReplacesChildOnce(t *testing.T) {
	src := "[mcp_servers.codegraph]\ncommand = \"old\"\nuser_key = 1\n\n[mcp_servers.codegraph.env]\nOLD = \"x\"\n"
	b := mcpBlock()
	b.Set("env", map[string]string{"NEW": "y"})
	out := UpsertBlock(src, b, false)
	if n := strings.Count(out, "[mcp_servers.codegraph.env]"); n != 1 {
		t.Fatalf("%d env tables:\n%s", n, out)
	}
	if strings.Contains(out, `OLD = "x"`) || !strings.Contains(out, `NEW = "y"`) || !strings.Contains(out, "user_key = 1") {
		t.Fatalf("env replacement wrong:\n%s", out)
	}
	if strings.Index(out, "user_key") > strings.Index(out, "[mcp_servers.codegraph.env]") {
		t.Fatalf("user key inside env table:\n%s", out)
	}
}

// (3) Top-key helpers are root-scoped, first-occurrence, literal $.
func TestTomlTopKeyRootScoped(t *testing.T) {
	src := "approval_policy = 'never'\n[features]\napproval_policy = \"table\"\n"
	if got := GetTomlTopKey(src, "approval_policy"); got != "never" {
		t.Errorf("literal root value = %q, want never", got)
	}
	out := SetTomlTopKey(src, "approval_policy", "on-$1-request")
	if !strings.Contains(out, `approval_policy = "on-$1-request"`) {
		t.Errorf("$1 mangled or root not set:\n%s", out)
	}
	if !strings.Contains(out, "[features]\napproval_policy = \"table\"") {
		t.Errorf("table key touched:\n%s", out)
	}
	// Key only inside a table: get is empty, set inserts at root, remove
	// leaves the table key alone.
	src2 := "[features]\napproval_policy = \"table\"\n"
	if got := GetTomlTopKey(src2, "approval_policy"); got != "" {
		t.Errorf("table value leaked as root: %q", got)
	}
	out2 := SetTomlTopKey(src2, "approval_policy", "on-request")
	if !strings.HasPrefix(out2, "approval_policy = \"on-request\"\n[features]") {
		t.Errorf("root insert wrong:\n%s", out2)
	}
	if got := RemoveTomlTopKey(src2, "approval_policy"); got != src2 {
		t.Errorf("remove touched table key:\n%q", got)
	}
	removed := RemoveTomlTopKey(out, "approval_policy")
	if strings.Contains(removed, "on-$1-request") || !strings.Contains(removed, `approval_policy = "table"`) {
		t.Errorf("remove root wrong:\n%s", removed)
	}
}

// (4) Apostrophe paths produce valid TOML (basic string), plain paths stay
// literal.
func TestTomlSingleQuotedApostrophe(t *testing.T) {
	hdr := TomlDottedTableHeader("hooks.state", `C:\Users\O'Brien\.codex\hooks.json:pre:0:0`)
	want := `hooks.state."C:\\Users\\O'Brien\\.codex\\hooks.json:pre:0:0"`
	if hdr != want {
		t.Errorf("header = %q, want %q", hdr, want)
	}
	if strings.Contains(hdr, "''") {
		t.Errorf("invalid '' escape kept: %q", hdr)
	}
	plain := TomlDottedTableHeader("hooks.state", `C:\Users\user\hooks.json:pre:0:0`)
	if !strings.Contains(plain, `'C:\Users\user\hooks.json:pre:0:0'`) {
		t.Errorf("plain path should stay literal: %q", plain)
	}
	// Round-trip: upsert + has + remove with the apostrophe header.
	b := NewTomlBlock(hdr)
	b.Set("trusted_hash", "abc")
	out := UpsertBlock("", b, false)
	if !HasBlock(out, hdr) {
		t.Fatalf("apostrophe block not found:\n%s", out)
	}
	if out2 := UpsertBlock(out, b, false); out != out2 {
		t.Fatalf("apostrophe upsert not idempotent:\n1:%q\n2:%q", out, out2)
	}
}

// (5) Unsafe shapes refuse the edit instead of corrupting/duplicating.
func TestUpsertRemoveRefuseUnsafeShapes(t *testing.T) {
	cases := map[string]string{
		"multiline":     "note = \"\"\"\n[mcp_servers.codegraph]\n\"\"\"\n",
		"quoted-seg":    "[mcp_servers.\"codegraph\"]\ncommand = \"old\"\n",
		"escaped-seg":   "[mcp_servers.\"codegrap\\u0068\"]\ncommand = \"old\"\n",
		"array-quoted":  "[[mcp_servers.\"codegraph\"]]\ncommand = \"old\"\n",
		"array-spaced":  "[[mcp_servers . codegraph]]\ncommand = \"old\"\n",
		"dotted-spaced": "[mcp_servers . codegraph]\ncommand = \"old\"\n",
		"inline":        "mcp_servers.codegraph = { command = \"old\" }\n",
		"dotted":        "mcp_servers.codegraph.command = \"old\"\n",
		"array-table":   "[[mcp_servers.codegraph]]\ncommand = \"old\"\n",
		"duplicate":     "[mcp_servers.codegraph]\ncommand = \"a\"\n[mcp_servers.codegraph]\ncommand = \"b\"\n",
		"multiline-arr": "[mcp_servers.codegraph]\nargs = [\n  \"serve\",\n]\n",
	}
	for name, src := range cases {
		if out := UpsertBlock(src, mcpBlock(), false); out != src {
			t.Errorf("%s: upsert should refuse:\n%q", name, out)
		}
		if out := RemoveBlock(src, "mcp_servers.codegraph"); out != src {
			t.Errorf("%s: remove should refuse:\n%q", name, out)
		}
	}
}

// (6) Quoted-segment child tables are removed with the parent: segment
// spelling must not let an env child (and its secrets) survive unwire.
// A quoted sibling is preserved.
func TestRemoveBlockQuotedChildren(t *testing.T) {
	for name, child := range map[string]string{
		"quoted-env":    `[mcp_servers.codegraph."env"]`,
		"literal-env":   `[mcp_servers.codegraph.'env']`,
		"quoted-parent": `["mcp_servers".codegraph.env]`,
		"quoted-mid":    `[mcp_servers."codegraph".env]`,
		"array-quoted":  `[[mcp_servers."codegraph".tools]]`,
	} {
		src := "[mcp_servers.codegraph]\ncommand = \"x\"\n\n" + child + "\nTOKEN = \"secret\"\n\n[mcp_servers.\"codegraph2\".env]\nKEEP = \"sibling\"\n"
		out := RemoveBlock(src, "mcp_servers.codegraph")
		if strings.Contains(out, "secret") || strings.Contains(out, child) {
			t.Errorf("%s: quoted child survived:\n%s", name, out)
		}
		if !strings.Contains(out, `KEEP = "sibling"`) {
			t.Errorf("%s: quoted sibling dropped:\n%s", name, out)
		}
	}
}

// (7) Upsert with a rendered env map replaces spaced/quoted env tables
// and dotted env.* keys instead of duplicating/colliding with them.
func TestUpsertBlockEnvReplacesVariantShapes(t *testing.T) {
	for name, src := range map[string]string{
		"spaced-env":     "[mcp_servers.codegraph]\ncommand = \"old\"\n\n[mcp_servers.codegraph . env]\nOLD = \"x\"\n",
		"quoted-env":     "[mcp_servers.codegraph]\ncommand = \"old\"\n\n[mcp_servers.codegraph.\"env\"]\nOLD = \"x\"\n",
		"dotted-env":     "[mcp_servers.codegraph]\ncommand = \"old\"\nenv.TOKEN = \"secret\"\n",
		"env-descendant": "[mcp_servers.codegraph]\ncommand = \"old\"\n\n[mcp_servers.codegraph.env]\nOLD = \"x\"\n\n[mcp_servers.codegraph.env.sub]\nTOKEN = \"secret\"\n",
	} {
		b := mcpBlock()
		b.Set("env", map[string]string{"NEW": "y"})
		out := UpsertBlock(src, b, false)
		if n := strings.Count(out, "[mcp_servers.codegraph.env]"); n != 1 {
			t.Errorf("%s: %d env tables:\n%s", name, n, out)
		}
		for _, gone := range []string{`OLD = "x"`, "secret", "env.TOKEN", ".env.sub", `."env"]`, ". env]"} {
			if strings.Contains(out, gone) {
				t.Errorf("%s: stale %q kept:\n%s", name, gone, out)
			}
		}
		if !strings.Contains(out, `NEW = "y"`) {
			t.Errorf("%s: new env missing:\n%s", name, out)
		}
		if out2 := UpsertBlock(out, b, false); out != out2 {
			t.Errorf("%s: not idempotent:\n1:%q\n2:%q", name, out, out2)
		}
	}
}

// (8) A multi-line array inside a child table does not truncate child
// removal or env replacement: element lines like ["serve"], are not
// headers, and lines after the array (secrets) go with the child.
func TestRemoveChildWithMultilineArray(t *testing.T) {
	src := "[mcp_servers.codegraph]\ncommand = \"x\"\n\n[mcp_servers.codegraph.env]\nargs = [\n  [\"serve\"],\n  \"--mcp\",\n]\nTOKEN = \"secret\"\n\n[other]\nx = 1\n"
	out := RemoveBlock(src, "mcp_servers.codegraph")
	if strings.Contains(out, "secret") || strings.Contains(out, "serve") || strings.Contains(out, "codegraph") {
		t.Errorf("child with multi-line array not fully removed:\n%s", out)
	}
	if !strings.Contains(out, "[other]") || !strings.Contains(out, "x = 1") {
		t.Errorf("sibling dropped:\n%s", out)
	}
	// Same shape through env replacement on upsert.
	b := mcpBlock()
	b.Set("env", map[string]string{"NEW": "y"})
	out = UpsertBlock(src, b, false)
	if strings.Contains(out, "secret") || strings.Count(out, "[mcp_servers.codegraph.env]") != 1 || !strings.Contains(out, `NEW = "y"`) {
		t.Errorf("env replacement with multi-line array wrong:\n%s", out)
	}
	if !strings.Contains(out, "[other]") {
		t.Errorf("upsert dropped sibling:\n%s", out)
	}
}
