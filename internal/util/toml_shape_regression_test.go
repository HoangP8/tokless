package util

import (
	"strings"
	"testing"
)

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
	checkShapeUpsert(t, "literal", "[mcp_servers.'codegraph']\ncommand = \"old\"\n")
	checkShapeUpsert(t, "spaced", "[mcp_servers . codegraph]\ncommand = \"old\"\n")
	checkShapeUpsert(t, "escaped", "[mcp_servers.\"codegrap\\u0068\"]\ncommand = \"old\"\n")
	commented := "[mcp_servers.\"codegraph\"] # ] tail\ncommand = \"old\"\n"
	out = checkShapeUpsert(t, "commented", commented)
	if strings.Contains(out, "tail") {
		t.Errorf("header comment tail leaked into output:\n%q", out)
	}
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
	nested := "mcp_servers.codegraph = { command = \"old\", args = [\"a\", \"b\"] }\n"
	out = checkShapeUpsert(t, "inline-nested", nested)
	if !strings.Contains(out, `args = ["run-mcp", "codegraph"]`) {
		t.Errorf("managed args not rendered:\n%q", out)
	}
	trailing := "mcp_servers.codegraph = { command = \"old\" }\nmodel = \"gpt-5\"\n[other]\nx = 2\n"
	out = checkShapeUpsert(t, "inline-followed-by-root", trailing)
	if got := GetTomlTopKey(out, "model"); got != "gpt-5" {
		t.Errorf("root key after inline table moved into table: model = %q:\n%q", got, out)
	}
}

func TestUpsertArrayTableShape(t *testing.T) {
	src := "[[mcp_servers.codegraph]]\ncommand = \"old\"\n"
	out := checkShapeUpsert(t, "array", src)
	if strings.Contains(out, "[[") {
		t.Errorf("array header survived upsert:\n%q", out)
	}
	commented := "[[mcp_servers.codegraph]] # ]] tail\ncommand = \"old\"\n"
	out = checkShapeUpsert(t, "array-commented", commented)
	if strings.Contains(out, "tail") {
		t.Errorf("array header comment tail leaked into output:\n%q", out)
	}
	two := "[[mcp_servers.codegraph]]\ncommand = \"a\"\n\n[[mcp_servers.codegraph]]\ncommand = \"b\"\n"
	if got := UpsertBlock(two, shapeBlock(), false); got != two {
		t.Errorf("two array elements should refuse:\n%q", got)
	}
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
	for _, compact := range []string{
		"[mcp_servers.codegraph]\ncommand=\"\"\"multi\nline\"\"\"\n",
		"[mcp_servers.codegraph]\ncommand =\"\"\"multi\nline\"\"\"\n",
	} {
		out := checkShapeUpsert(t, "multiline-compact", compact)
		if strings.Contains(out, "multi") {
			t.Errorf("stale compact multi-line command kept:\n%q", out)
		}
	}
	unmanaged := "[mcp_servers.codegraph]\ncommand = \"old\"\nnote = \"\"\"x\ny\"\"\"\n"
	if got := UpsertBlock(unmanaged, shapeBlock(), false); got != unmanaged {
		t.Errorf("unmanaged multi-line value should refuse:\n%q", got)
	}
	arr := "[mcp_servers.codegraph]\nargs = [\n  \"serve\",\n]\n"
	b := shapeBlock()
	if got := UpsertBlock(arr, b, false); got != arr {
		t.Errorf("multi-line array should refuse:\n%q", got)
	}
}

func TestUpsertRefusesUnterminatedString(t *testing.T) {
	for _, src := range []string{`"""`, "x = \"\"\"abc", "'''\n", "00000 \"\"\"0\n[0]#00000000", `[mcp_servers.codegraph]"""""""0"""`} {
		if out := UpsertBlock(src, shapeBlock(), false); out != src {
			t.Errorf("%q: upsert should refuse:\n%q", src, out)
		}
	}
	lost := "x = \"\"\"abc\n[mcp_servers.codegraph]\ncommand = \"old\"\n\n[other]\nkey = 1\n"
	if out := RemoveBlock(lost, "mcp_servers.codegraph"); out != lost {
		t.Errorf("remove should refuse unterminated string:\n%q", out)
	}
	hidden := "note = \"\"\"\n[mcp_servers.codegraph]\ncommand = \"x\"\n\"\"\"\n"
	if HasBlock(hidden, "mcp_servers.codegraph") {
		t.Errorf("header inside terminated string reported present:\n%q", hidden)
	}
}

func TestUpsertVariantGuardIntactAfterShapeFix(t *testing.T) {
	for name, src := range map[string]string{
		"parent-inline":      "[mcp_servers]\ncodegraph = { command = \"x\" }\n",
		"root-parent-inline": "mcp_servers = { codegraph = { command = \"x\" } }\n",
		"dotted":             "mcp_servers.codegraph.command = \"old\"\n",
		"multiline-hiding":   "note = \"\"\"\n[mcp_servers.codegraph]\n\"\"\"\n",
	} {
		if out := UpsertBlock(src, shapeBlock(), false); out != src {
			t.Errorf("%s: upsert should refuse:\n%q", name, out)
		}
	}
	src := "[mcp_servers.codegraph]\ncommand = \"old\"\n\n[mcp_servers.codegraph.\"env\"]\nOLD = \"x\"\n"
	b := shapeBlock()
	b.Set("env", map[string]string{"NEW": "y"})
	out := UpsertBlock(src, b, false)
	if n := strings.Count(out, "[mcp_servers.codegraph.env]"); n != 1 || strings.Contains(out, `OLD = "x"`) {
		t.Errorf("quoted env child not replaced exactly once:\n%q", out)
	}
}
