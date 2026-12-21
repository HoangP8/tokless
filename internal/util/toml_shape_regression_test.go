package util

import (
	"strings"
	"testing"
)

// Regression (ruling 2026-12-20): the merged wave-3 toml rewrite refused
// four valid TOML shapes in UpsertBlock, breaking the invariant the
// FuzzTomlBlockOps corpus asserts (HasBlock true + command readback after
// upsert). These shapes are the table itself in another valid spelling,
// not variant duplicates: UpsertBlock canonicalizes them, then edits.

func shapeBlock() *TomlBlock {
	b := NewTomlBlock("mcp_servers.codegraph")
	b.Set("command", "tokless")
	b.Set("args", []string{"run-mcp", "codegraph"})
	return b
}

func checkShapeUpsert(t *testing.T, name, src string) string {
	t.Helper()
	for _, merge := range []bool{false, true} {
		out := UpsertBlock(src, shapeBlock(), merge)
		if out == src {
			t.Fatalf("%s (merge=%v): upsert refused", name, merge)
		}
		if !HasBlock(out, "mcp_servers.codegraph") {
			t.Errorf("%s (merge=%v): HasBlock false after upsert:\n%q", name, merge, out)
		}
		if got := TomlBlockField(out, "mcp_servers.codegraph", "command"); got != "tokless" {
			t.Errorf("%s (merge=%v): command readback = %q, want tokless:\n%q", name, merge, got, out)
		}
		if n := strings.Count(out, "[mcp_servers.codegraph]"); n != 1 {
			t.Errorf("%s (merge=%v): %d canonical headers, want 1:\n%q", name, merge, n, out)
		}
		if out2 := UpsertBlock(out, shapeBlock(), merge); out2 != out {
			t.Errorf("%s (merge=%v): not idempotent:\n1:%q\n2:%q", name, merge, out, out2)
		}
	}
	return UpsertBlock(src, shapeBlock(), false)
}

func TestUpsertQuotedHeaderShape(t *testing.T) {
	src := "[mcp_servers.\"codegraph\"]\ncommand = \"old\"\n"
	// Read paths see the table in its quoted spelling too.
	if !HasBlock(src, "mcp_servers.codegraph") {
		t.Errorf("HasBlock false for quoted header:\n%q", src)
	}
	if got := TomlBlockField(src, "mcp_servers.codegraph", "command"); got != "old" {
		t.Errorf("quoted header readback = %q, want old", got)
	}
	out := checkShapeUpsert(t, "quoted", src)
	if strings.Contains(out, `mcp_servers."codegraph"`) {
		t.Errorf("quoted spelling survived upsert:\n%q", out)
	}
	// Single-quoted and spaced spellings canonicalize the same way.
	checkShapeUpsert(t, "literal", "[mcp_servers.'codegraph']\ncommand = \"old\"\n")
	checkShapeUpsert(t, "spaced", "[mcp_servers . codegraph]\ncommand = \"old\"\n")
	checkShapeUpsert(t, "escaped", "[mcp_servers.\"codegrap\\u0068\"]\ncommand = \"old\"\n")
}

func TestUpsertInlineTableShape(t *testing.T) {
	src := "title = \"x\"\nmcp_servers.codegraph = { command = \"old\", enabled = true }\n\n[other]\nx = 2\n"
	out := checkShapeUpsert(t, "inline", src)
	for _, want := range []string{`title = "x"`, "[other]", "x = 2", "enabled = true"} {
		if !strings.Contains(out, want) {
			t.Errorf("inline expansion dropped %q:\n%q", want, out)
		}
	}
	if strings.Contains(out, "{ command") {
		t.Errorf("inline table survived upsert:\n%q", out)
	}
	// A nested value inside the inline table survives the expansion.
	nested := "mcp_servers.codegraph = { command = \"old\", args = [\"a\", \"b\"] }\n"
	out = checkShapeUpsert(t, "inline-nested", nested)
	if !strings.Contains(out, `args = ["run-mcp", "codegraph"]`) {
		t.Errorf("managed args not rendered:\n%q", out)
	}
}

func TestUpsertArrayTableShape(t *testing.T) {
	src := "[[mcp_servers.codegraph]]\ncommand = \"old\"\n"
	out := checkShapeUpsert(t, "array", src)
	if strings.Contains(out, "[[") {
		t.Errorf("array header survived upsert:\n%q", out)
	}
	// Two array elements are not one table: still refused.
	two := "[[mcp_servers.codegraph]]\ncommand = \"a\"\n\n[[mcp_servers.codegraph]]\ncommand = \"b\"\n"
	if got := UpsertBlock(two, shapeBlock(), false); got != two {
		t.Errorf("two array elements should refuse:\n%q", got)
	}
	// Array form alongside a plain table: still refused.
	mixed := "[[mcp_servers.codegraph]]\ncommand = \"a\"\n\n[mcp_servers.codegraph]\ncommand = \"b\"\n"
	if got := UpsertBlock(mixed, shapeBlock(), false); got != mixed {
		t.Errorf("mixed array+table should refuse:\n%q", got)
	}
}

func TestUpsertMultilineStringShape(t *testing.T) {
	src := "[mcp_servers.codegraph]\ncommand = \"\"\"multi\nline\"\"\"\n"
	out := checkShapeUpsert(t, "multiline", src)
	if strings.Contains(out, "multi") {
		t.Errorf("stale multi-line command kept:\n%q", out)
	}
	// A multi-line string on an UNMANAGED key still refuses: its content
	// cannot be preserved line-wise by the rendered block.
	unmanaged := "[mcp_servers.codegraph]\ncommand = \"old\"\nnote = \"\"\"x\ny\"\"\"\n"
	if got := UpsertBlock(unmanaged, shapeBlock(), false); got != unmanaged {
		t.Errorf("unmanaged multi-line value should refuse:\n%q", got)
	}
	// A multi-line array on a managed key still refuses (unchanged guard).
	arr := "[mcp_servers.codegraph]\nargs = [\n  \"serve\",\n]\n"
	b := shapeBlock()
	if got := UpsertBlock(arr, b, false); got != arr {
		t.Errorf("multi-line array should refuse:\n%q", got)
	}
}

// An unterminated multi-line string (invalid TOML, found by fuzzing
// after the four seed shapes were fixed) swallows any appended block
// under masking; the read paths fall back to an unmasked scan only for
// that case, so an upsert stays readable by HasBlock/TomlBlockField.
// Terminated strings keep hiding their contents (see the regression
// tests for header-hiding strings).
func TestUpsertAfterUnterminatedString(t *testing.T) {
	for _, src := range []string{`"""`, "x = \"\"\"abc", "'''\n"} {
		out := UpsertBlock(src, shapeBlock(), false)
		if !HasBlock(out, "mcp_servers.codegraph") {
			t.Errorf("%q: HasBlock false after upsert:\n%q", src, out)
		}
		if got := TomlBlockField(out, "mcp_servers.codegraph", "command"); got != "tokless" {
			t.Errorf("%q: command readback = %q:\n%q", src, got, out)
		}
		if out2 := UpsertBlock(out, shapeBlock(), false); out2 != out {
			t.Errorf("%q: not idempotent:\n1:%q\n2:%q", src, out, out2)
		}
	}
	// A header inside a TERMINATED string stays hidden.
	hidden := "note = \"\"\"\n[mcp_servers.codegraph]\ncommand = \"x\"\n\"\"\"\n"
	if HasBlock(hidden, "mcp_servers.codegraph") {
		t.Errorf("header inside terminated string reported present:\n%q", hidden)
	}
}

// The variant guard is not weakened: shapes that would duplicate the
// table or orphan a child still refuse in UpsertBlock.
func TestUpsertVariantGuardIntactAfterShapeFix(t *testing.T) {
	for name, src := range map[string]string{
		// Inline table of the header nested under its parent table.
		"parent-inline": "[mcp_servers]\ncodegraph = { command = \"x\" }\n",
		// Root inline table defining the header through a parent.
		"root-parent-inline": "mcp_servers = { codegraph = { command = \"x\" } }\n",
		// Dotted-key definition of the header's field.
		"dotted": "mcp_servers.codegraph.command = \"old\"\n",
		// Multi-line string hiding a header line.
		"multiline-hiding": "note = \"\"\"\n[mcp_servers.codegraph]\n\"\"\"\n",
	} {
		if out := UpsertBlock(src, shapeBlock(), false); out != src {
			t.Errorf("%s: upsert should refuse:\n%q", name, out)
		}
	}
	// A quoted CHILD table of a canonical parent is a variant for env
	// replacement purposes and keeps working as before: upsert with an
	// env map replaces it instead of duplicating it.
	src := "[mcp_servers.codegraph]\ncommand = \"old\"\n\n[mcp_servers.codegraph.\"env\"]\nOLD = \"x\"\n"
	b := shapeBlock()
	b.Set("env", map[string]string{"NEW": "y"})
	out := UpsertBlock(src, b, false)
	if n := strings.Count(out, "[mcp_servers.codegraph.env]"); n != 1 || strings.Contains(out, `OLD = "x"`) {
		t.Errorf("quoted env child not replaced exactly once:\n%q", out)
	}
}
