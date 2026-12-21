package util

import (
	"testing"
	"unicode/utf8"
)

// FuzzParseJsonc: parsing must never panic, and a successful parse must
// survive a stringify/reparse round trip byte-identically (idempotent).
func FuzzParseJsonc(f *testing.F) {
	seeds := []string{
		`{"a":1,"b":[1,2,{"c":"x"}]}`,
		"// comment\n{\"a\": 1, /* block */ \"b\": \"http://x\",}",
		`{"a":"//not comment","b":"/*nor*/","c":"\"quoted\""}`,
		`{,}`,
		`[,]`,
		`{"a":1,,}`,
		`{"big":123456789012345678901234567890,"exp":1e999}`,
		"{\"a\":\"line1\nline2\"}",
		"\xef\xbb\xbf{\"bom\":true}",
		"{\x00\"a\":1}",
		`{"a":"\ud800 lone surrogate"}`,
		`{"dup":1,"dup":2}`,
		`[[[[[[[[[[1]]]]]]]]]]`,
		`{"a":"unterminated}`,
		`{"a":/* unterminated`,
		`{'single':'quotes'}`,
		``,
		`   `,
		`{"emoji":"🔥","esc":"aAb"}`,
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		if len(in) > 1<<16 {
			t.Skip()
		}
		m, err := ParseJsonc(in)
		_ = HasJSONCComments(in)
		_ = NormalizeJSONText(in)
		if err != nil {
			return
		}
		once := StringifyJSON(m)
		m2, err := ParseJsonc(once)
		if err != nil {
			t.Fatalf("reparse of stringified output failed: %v\nin: %q\nonce: %q", err, in, once)
		}
		if twice := StringifyJSON(m2); twice != once {
			t.Fatalf("stringify not idempotent\nin: %q\nonce: %q\ntwice: %q", in, once, twice)
		}
	})
}

// FuzzTomlBlockOps: block upsert must be idempotent and readable back;
// key set/remove in toml_block.go must round-trip when they report ok.
func FuzzTomlBlockOps(f *testing.F) {
	seeds := []string{
		"",
		"[mcp_servers.codegraph]\ncommand = \"old\"\n",
		"title = \"x\"\n\n[other]\nkey = 1\n",
		"[mcp_servers.codegraph]\ncommand = \"old\"\n\n[mcp_servers.codegraph.env]\nA = \"1\"\n\n[other]\nx = 2\n",
		"[mcp_servers.codegraph]\r\ncommand = \"old\"\r\n",
		"\ufeff[mcp_servers.codegraph]\ncommand = \"old\"\n",
		"  [mcp_servers.codegraph]  \ncommand = \"old\"\n",
		"[mcp_servers.\"codegraph\"]\ncommand = \"old\"\n",
		"mcp_servers.codegraph = { command = \"old\" }\n",
		"[mcp_servers.codegraph]\ncommand = \"a # not comment\"\nargs = [\"x\", \"y\"]\n",
		"[[mcp_servers.codegraph]]\ncommand = \"old\"\n",
		"[mcp_servers.codegraph]\ncommand = \"\"\"multi\nline\"\"\"\n",
		"approval_policy = \"never\"\n[mcp_servers.codegraph]\ncommand = \"old\"\n",
		"[features]\nhooks = true\n",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 1<<16 {
			t.Skip()
		}
		const header = "mcp_servers.codegraph"
		block := NewTomlBlock(header)
		block.Set("command", "tokless")
		block.Set("args", []string{"run-mcp", "codegraph"})

		once := UpsertBlock(src, block, false)
		if twice := UpsertBlock(once, block, false); twice != once {
			t.Fatalf("UpsertBlock not idempotent\nsrc: %q\nonce: %q\ntwice: %q", src, once, twice)
		}
		if !HasBlock(once, header) {
			t.Fatalf("HasBlock false after upsert\nsrc: %q\nonce: %q", src, once)
		}
		if got := TomlBlockField(once, header, "command"); got != "tokless" {
			t.Fatalf("command readback = %q, want tokless\nsrc: %q\nonce: %q", got, src, once)
		}
		// Merge mode must also converge.
		m1 := UpsertBlock(src, block, true)
		if m2 := UpsertBlock(m1, block, true); m2 != m1 {
			t.Fatalf("merge UpsertBlock not idempotent\nsrc: %q\nonce: %q\ntwice: %q", src, m1, m2)
		}
		// Remove must converge (second remove is a no-op).
		r1 := RemoveBlock(once, header)
		if r2 := RemoveBlock(r1, header); r2 != r1 {
			t.Fatalf("RemoveBlock not idempotent\nsrc: %q\nonce: %q\nr1: %q\nr2: %q", src, once, r1, r2)
		}

		// toml_block.go key ops: when ok, value reads back and re-set is stable.
		out, _, ok := SetTomlBlockKey(src, header, "command", `"tokless"`)
		if ok {
			if v, found := TomlBlockRawField(out, header, "command"); !found || v != `"tokless"` {
				t.Fatalf("SetTomlBlockKey readback = %q,%v\nsrc: %q\nout: %q", v, found, src, out)
			}
			out2, _, ok2 := SetTomlBlockKey(out, header, "command", `"tokless"`)
			if !ok2 || out2 != out {
				t.Fatalf("SetTomlBlockKey not idempotent ok=%v\nsrc: %q\nout: %q\nout2: %q", ok2, src, out, out2)
			}
			rout, removed, _, rok := RemoveTomlBlockKey(out, header, "command")
			if rok && removed {
				if _, found := TomlBlockRawField(rout, header, "command"); found {
					t.Fatalf("key still present after remove\nsrc: %q\nout: %q\nrout: %q", src, out, rout)
				}
			}
		}
		if rout, ok := RemoveTomlBlock(src, header); ok {
			if rout2, _ := RemoveTomlBlock(rout, header); rout2 != rout {
				t.Fatalf("RemoveTomlBlock not idempotent\nsrc: %q\nrout: %q\nrout2: %q", src, rout, rout2)
			}
		}
	})
}

// FuzzTomlTopKey: set/get/remove of a root key must round-trip and converge.
func FuzzTomlTopKey(f *testing.F) {
	seeds := []string{
		"",
		"approval_policy = \"never\"\n",
		"[features]\nhooks = true\n",
		"approval_policy = 'never'\n[features]\n",
		"x = \"$1 ${HOME} $$\"\n",
		"[t]\napproval_policy = \"nested\"\n",
	}
	for _, s := range seeds {
		f.Add(s, "on-request")
	}
	f.Add("a = 1\n", "va\"l\\ue\nline2")
	f.Add("", "tab\there")
	f.Add("approval_policy = \"never\"\n", "$1 ${HOME}")
	f.Fuzz(func(t *testing.T, src, value string) {
		if len(src) > 1<<15 || len(value) > 256 || !utf8.ValidString(value) {
			t.Skip()
		}
		out := SetTomlTopKey(src, "approval_policy", value)
		if out2 := SetTomlTopKey(out, "approval_policy", value); out2 != out {
			t.Fatalf("SetTomlTopKey not idempotent\nsrc: %q value: %q\nout: %q\nout2: %q", src, value, out, out2)
		}
		if got := GetTomlTopKey(out, "approval_policy"); got != value {
			t.Fatalf("top key readback mismatch: got %q, want %q\nsrc: %q\nout: %q", got, value, src, out)
		}
		r1 := RemoveTomlTopKey(out, "approval_policy")
		if r2 := RemoveTomlTopKey(r1, "approval_policy"); r2 != r1 {
			t.Fatalf("RemoveTomlTopKey not idempotent\nsrc: %q\nr1: %q\nr2: %q", src, r1, r2)
		}
	})
}
