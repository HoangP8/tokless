package util

import (
	"strings"
	"testing"
)

func TestSetJSONCPath(t *testing.T) {
	cases := []struct {
		name, raw string
		path      []string
		value     string
		want      string
	}{
		{
			name:  "new key after commented last member",
			raw:   "{\n  // keep\n  \"a\": 1, // one\n  \"b\": \"x//y/*z*/\"\n}",
			path:  []string{"mcp"},
			value: `{"t":true}`,
			want:  "{\n  // keep\n  \"a\": 1, // one\n  \"b\": \"x//y/*z*/\",\n  \"mcp\": {\n    \"t\": true\n  }\n}",
		},
		{
			name:  "replace keeps trailing block comment",
			raw:   "{\n  \"theme\": \"dark\" /* trailing block */,\n  \"x\": 1\n}",
			path:  []string{"theme"},
			value: `"light"`,
			want:  "{\n  \"theme\": \"light\" /* trailing block */,\n  \"x\": 1\n}",
		},
		{
			name:  "CRLF new key after line comment",
			raw:   "{\r\n  \"a\": 1 // c\r\n}\r\n",
			path:  []string{"b"},
			value: `2`,
			want:  "{\r\n  \"a\": 1, // c\r\n  \"b\": 2\r\n}\r\n",
		},
		{
			name:  "CRLF nested insert uses CRLF on every line",
			raw:   "{\r\n  \"a\": 1\r\n}\r\n",
			path:  []string{"mcp", "x"},
			value: `{"command":"c"}`,
			want:  "{\r\n  \"a\": 1,\r\n  \"mcp\": {\r\n    \"x\": {\r\n      \"command\": \"c\"\r\n    }\r\n  }\r\n}\r\n",
		},
		{
			name:  "trailing comma keeps layout",
			raw:   "{\n  \"a\": 1, // one\n}",
			path:  []string{"b"},
			value: `2`,
			want:  "{\n  \"a\": 1, // one\n  \"b\": 2\n}",
		},
		{
			name:  "missing parents created in one insert",
			raw:   "{\n  // c\n  \"a\": 1\n}",
			path:  []string{"mcp", "x", "command"},
			value: `["npx"]`,
			want:  "{\n  // c\n  \"a\": 1,\n  \"mcp\": {\n    \"x\": {\n      \"command\": [\n        \"npx\"\n      ]\n    }\n  }\n}",
		},
		{
			name:  "BOM kept",
			raw:   "\uFEFF{\n  \"a\": 1\n}\n",
			path:  []string{"b"},
			value: `2`,
			want:  "\uFEFF{\n  \"a\": 1,\n  \"b\": 2\n}\n",
		},
		{
			name:  "single-line object stays single-line",
			raw:   "{}",
			path:  []string{"a"},
			value: `1`,
			want:  `{"a": 1}`,
		},
		{
			name:  "same value leaves text alone",
			raw:   "{\n  \"a\":1\n}",
			path:  []string{"a"},
			value: `1`,
			want:  "{\n  \"a\":1\n}",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := setPath(c.raw, c.path, c.value)
			if err != nil {
				t.Fatalf("setPath: %v", err)
			}
			if got != c.want {
				t.Fatalf("got:\n%q\nwant:\n%q", got, c.want)
			}
			again, err := setPath(got, c.path, c.value)
			if err != nil || again != got {
				t.Fatalf("second set changed text (err=%v):\n%q", err, again)
			}
		})
	}
}

func TestSetJSONCPathRefusesNonObjectParent(t *testing.T) {
	if _, err := setPath(`{"a": 1}`, []string{"a", "b"}, `2`); err == nil {
		t.Fatal("setting under a non-object parent must fail")
	}
}

func TestRemoveJSONCPath(t *testing.T) {
	cases := []struct {
		name, raw string
		path      []string
		want      string
	}{
		{
			name: "middle member CRLF, neighbouring comments kept",
			raw:  "{\r\n  \"a\": 1,\r\n  // about mcp\r\n  \"mcp\": {\r\n    \"x\": 1\r\n  },\r\n  \"b\": 2\r\n}\r\n",
			path: []string{"mcp"},
			want: "{\r\n  \"a\": 1,\r\n  // about mcp\r\n  \"b\": 2\r\n}\r\n",
		},
		{
			name: "last member drops previous comma, keeps its comment",
			raw:  "{\n  \"a\": 1, // one\n  \"mcp\": {\n    \"x\": 1\n  }\n}\n",
			path: []string{"mcp"},
			want: "{\n  \"a\": 1 // one\n}\n",
		},
		{
			name: "single-line last member leaves no stray space",
			raw:  `{"a": 1, "mcp": {"x": 1}}`,
			path: []string{"mcp"},
			want: `{"a": 1}`,
		},
		{
			name: "only member",
			raw:  "{\n  \"mcp\": {\n    \"x\": 1\n  }\n}",
			path: []string{"mcp"},
			want: "{\n}",
		},
		{
			name: "absent path is a no-op",
			raw:  "{\n  \"a\": 1\n}",
			path: []string{"mcp", "x"},
			want: "{\n  \"a\": 1\n}",
		},
		{
			name: "comment markers and escaped quotes inside strings",
			raw:  "{\n  \"url\": \"http://x/*a*/\",\n  \"q\": \"a\\\"//b\",\n  \"mcp\": 1\n}",
			path: []string{"mcp"},
			want: "{\n  \"url\": \"http://x/*a*/\",\n  \"q\": \"a\\\"//b\"\n}",
		},
		{
			name: "nested member, parent stays",
			raw:  "{\n  \"mcp\": {\n    \"a\": 1,\n    \"b\": 2\n  }\n}",
			path: []string{"mcp", "a"},
			want: "{\n  \"mcp\": {\n    \"b\": 2\n  }\n}",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := removePath(c.raw, c.path)
			if err != nil {
				t.Fatalf("removePath: %v", err)
			}
			if got != c.want {
				t.Fatalf("got:\n%q\nwant:\n%q", got, c.want)
			}
			again, err := removePath(got, c.path)
			if err != nil || again != got {
				t.Fatalf("second remove changed text (err=%v):\n%q", err, again)
			}
		})
	}
}

// EditJSONC must touch only the members the writer changed.
func TestEditJSONCMergesChangedMembers(t *testing.T) {
	raw := "{\n  // user note\n  \"theme\": \"dark\", // keep\n  \"mcp\": {\n    \"mine\": {\"type\": \"local\"}\n  }\n}\n"
	cfg, err := ParseJsonc(raw)
	if err != nil {
		t.Fatal(err)
	}
	mcp, _ := cfg.Get("mcp")
	entry := NewOrderedMap()
	entry.Set("type", "local")
	entry.Set("command", []any{"tokless", "mcp"})
	mcp.(*OrderedMap).Set("tokless", entry)

	want := "{\n  // user note\n  \"theme\": \"dark\", // keep\n  \"mcp\": {\n    \"mine\": {\"type\": \"local\"},\n    \"tokless\": {\n      \"type\": \"local\",\n      \"command\": [\n        \"tokless\",\n        \"mcp\"\n      ]\n    }\n  }\n}\n"
	got, err := EditJSONC(raw, cfg)
	if err != nil {
		t.Fatalf("EditJSONC: %v", err)
	}
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	reparsed, err := ParseJsonc(got)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := EditJSONC(got, reparsed); err != nil || again != got {
		t.Fatalf("second EditJSONC changed text (err=%v):\n%s", err, again)
	}
}

// editRaw runs one edit with the BOM kept outside it, as EditJSONC does.
func editRaw(raw string, path []string, op jsonOp) (string, error) {
	bom := ""
	if strings.HasPrefix(raw, "\uFEFF") {
		bom, raw = "\uFEFF", raw[len("\uFEFF"):]
	}
	out, err := applyEdit(raw, path, op)
	return bom + out, err
}

func setPath(raw string, path []string, value string) (string, error) {
	v, err := decodeOrdered([]byte(value))
	if err != nil {
		return "", err
	}
	return editRaw(raw, path, jsonOp{val: v})
}

func removePath(raw string, path []string) (string, error) {
	return editRaw(raw, path, jsonOp{remove: true})
}

// Items appended to an array keep the comments inside the array.
func TestEditJSONCAppendKeepsArrayComment(t *testing.T) {
	raw := "{\n  \"permissions\": {\n    \"allow\": [\n      \"a\", // keep\n      \"b\"\n    ]\n  }\n}\n"
	cfg, err := ParseJsonc(raw)
	if err != nil {
		t.Fatal(err)
	}
	perm, _ := cfg.Get("permissions")
	allow, _ := perm.(*OrderedMap).Get("allow")
	perm.(*OrderedMap).Set("allow", append(allow.([]any), "c"))
	want := "{\n  \"permissions\": {\n    \"allow\": [\n      \"a\", // keep\n      \"b\",\n      \"c\"\n    ]\n  }\n}\n"
	if got, err := EditJSONC(raw, cfg); err != nil || got != want {
		t.Fatalf("err=%v\ngot:\n%s\nwant:\n%s", err, got, want)
	}
}

// A top-level null parses as an empty object, and an edit writes the config whole.
func TestParseJsoncNullIsEmpty(t *testing.T) {
	cfg, err := ParseJsonc("null")
	if err != nil || cfg.Len() != 0 {
		t.Fatalf("ParseJsonc(null) = %v, %v", cfg, err)
	}
	cfg.Set("a", 1)
	got, err := EditJSONC("null", cfg)
	if err != nil || got != StringifyJSON(cfg) {
		t.Fatalf("EditJSONC(null) = %q, %v", got, err)
	}
}

// The indent of the first member sets the step, not the narrowest line.
func TestEditJSONCIndentFromFirstMember(t *testing.T) {
	raw := "{\n    \"a\": {\n  \"x\": 1\n    }\n}\n"
	cfg, err := ParseJsonc(raw)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Set("c", 2)
	want := "{\n    \"a\": {\n  \"x\": 1\n    },\n    \"c\": 2\n}\n"
	if got, err := EditJSONC(raw, cfg); err != nil || got != want {
		t.Fatalf("err=%v\ngot:\n%q\nwant:\n%q", err, got, want)
	}
}

// A comment on the last element's line stays where it is; the new item goes after it.
func TestEditJSONCAppendAfterCommentedElement(t *testing.T) {
	raw := "{\n  \"allow\": [\n    \"a\", // about a\n    \"b\" // about b\n  ]\n}\n"
	cfg, err := ParseJsonc(raw)
	if err != nil {
		t.Fatal(err)
	}
	allow, _ := cfg.Get("allow")
	cfg.Set("allow", append(allow.([]any), "c"))
	want := "{\n  \"allow\": [\n    \"a\", // about a\n    \"b\", // about b\n    \"c\"\n  ]\n}\n"
	if got, err := EditJSONC(raw, cfg); err != nil || got != want {
		t.Fatalf("err=%v\ngot:\n%s\nwant:\n%s", err, got, want)
	}
}

// Items go into an empty array after its opening line, so a comment there stays.
func TestEditJSONCAppendIntoEmptyArrayKeepsComment(t *testing.T) {
	raw := "{\n  \"plugin\": [ // \"x\"\n  ]\n}\n"
	cfg, err := ParseJsonc(raw)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Set("plugin", []any{"a"})
	want := "{\n  \"plugin\": [ // \"x\"\n    \"a\"\n  ]\n}\n"
	if got, err := EditJSONC(raw, cfg); err != nil || got != want {
		t.Fatalf("err=%v\ngot:\n%s\nwant:\n%s", err, got, want)
	}
}

// A block comment above the root brace must not set the indent step.
// Comment-only lines must not set the indent step, with LF or CRLF line ends.
// A one-line block comment keeps its \r when masked; the object value below is what reads the unit.
func TestEditJSONCIndentIgnoresCommentLines(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"/**\n * doc\n */\n{\n    \"a\": 1\n}\n", "/**\n * doc\n */\n{\n    \"a\": 1,\n    \"b\": {\n        \"x\": 1\n    }\n}\n"},
		{"{\n    /* note */\n    \"a\": 1\n}\n", "{\n    /* note */\n    \"a\": 1,\n    \"b\": {\n        \"x\": 1\n    }\n}\n"},
	}
	for _, c := range cases {
		for _, eol := range []string{"\n", "\r\n"} {
			raw := strings.ReplaceAll(c.raw, "\n", eol)
			cfg, err := ParseJsonc(raw)
			if err != nil {
				t.Fatal(err)
			}
			obj := NewOrderedMap()
			obj.Set("x", 1)
			cfg.Set("b", obj)
			want := strings.ReplaceAll(c.want, "\n", eol)
			if got, err := EditJSONC(raw, cfg); err != nil || got != want {
				t.Fatalf("eol %q: err=%v\ngot:\n%q\nwant:\n%q", eol, err, got, want)
			}
		}
	}
}
