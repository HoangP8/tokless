package util

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// TomlValue is string | float64 | bool | []string | map[string]string.
type TomlValue any

// TomlBlock is a single [header] table with scalar/array/inline fields.
type TomlBlock struct {
	Header string
	// Fields preserves insertion order for stable output.
	Keys   []string
	Fields map[string]TomlValue
}

// TomlSingleQuoted returns a TOML literal string (single quotes). Literal
// strings have no escape mechanism, so a value containing an apostrophe
// (e.g. C:\Users\O'Brien\...) falls back to a basic (double-quoted) string.
func TomlSingleQuoted(s string) string {
	if strings.Contains(s, "'") {
		return TomlQuoted(s)
	}
	return "'" + s + "'"
}

// TomlQuoted returns a TOML basic string (double quotes, escaped).
func TomlQuoted(s string) string {
	return `"` + tomlEscapeStr(s) + `"`
}

// TomlDottedTableHeader is the inner name for [prefix.'pathKey'] (no brackets).
func TomlDottedTableHeader(prefix, pathKey string) string {
	return prefix + "." + TomlSingleQuoted(pathKey)
}

// NewTomlBlock builds a block with ordered keys.
func NewTomlBlock(header string) *TomlBlock {
	return &TomlBlock{Header: header, Fields: map[string]TomlValue{}}
}

func (b *TomlBlock) Set(k string, v TomlValue) {
	if _, ok := b.Fields[k]; !ok {
		b.Keys = append(b.Keys, k)
	}
	b.Fields[k] = v
}

func tomlEscapeStr(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 || r == 0x7f {
				const hex = "0123456789ABCDEF"
				b.WriteString(`\u`)
				b.WriteByte(hex[(r>>12)&0xf])
				b.WriteByte(hex[(r>>8)&0xf])
				b.WriteByte(hex[(r>>4)&0xf])
				b.WriteByte(hex[r&0xf])
			} else {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func fmtTomlValue(v TomlValue) string {
	switch t := v.(type) {
	case string:
		return `"` + tomlEscapeStr(t) + `"`
	case bool:
		return strconv.FormatBool(t)
	case int:
		return strconv.Itoa(t)
	case float64:
		return strconv.FormatFloat(t, 'g', -1, 64)
	case []string:
		parts := make([]string, len(t))
		for i, x := range t {
			parts[i] = `"` + tomlEscapeStr(x) + `"`
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]string:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var parts []string
		for _, k := range keys {
			parts = append(parts, k+` = "`+tomlEscapeStr(t[k])+`"`)
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	}
	return ""
}

// RenderBlock serializes a block; an "env" map field becomes a sub-table.
func RenderBlock(block *TomlBlock) string {
	lines := []string{"[" + block.Header + "]"}
	for _, k := range block.Keys {
		v := block.Fields[k]
		if v == nil {
			continue
		}
		if k == "env" {
			if _, ok := v.(map[string]string); ok {
				continue
			}
		}
		lines = append(lines, k+" = "+fmtTomlValue(v))
	}
	if env, ok := block.Fields["env"].(map[string]string); ok {
		lines = append(lines, "")
		lines = append(lines, "["+block.Header+".env]")
		keys := make([]string, 0, len(env))
		for k := range env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			lines = append(lines, k+` = "`+tomlEscapeStr(env[k])+`"`)
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

func escapeRe(s string) string {
	return regexp.QuoteMeta(s)
}

type blockRange struct{ start, end int }

// parseTomlKeyPath splits a dotted key/header path into segment values,
// honouring quoted segments (which may contain dots). ok is false for
// shapes that are not a plain dotted key path.
func parseTomlKeyPath(s string) ([]string, bool) {
	var segs []string
	i := 0
	for {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			return nil, false
		}
		switch s[i] {
		case '"':
			j := i + 1
			for j < len(s) {
				if s[j] == '\\' {
					j += 2
					continue
				}
				if s[j] == '"' {
					break
				}
				j++
			}
			if j >= len(s) {
				return nil, false
			}
			v, err := strconv.Unquote(s[i : j+1])
			if err != nil {
				return nil, false
			}
			segs = append(segs, v)
			i = j + 1
		case '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return nil, false
			}
			segs = append(segs, s[i+1:i+1+j])
			i = i + 1 + j + 1
		default:
			j := i
			for j < len(s) && (s[j] == '_' || s[j] == '-' ||
				(s[j] >= 'a' && s[j] <= 'z') || (s[j] >= 'A' && s[j] <= 'Z') ||
				(s[j] >= '0' && s[j] <= '9')) {
				j++
			}
			if j == i {
				return nil, false
			}
			segs = append(segs, s[i:j])
			i = j
		}
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			return segs, true
		}
		if s[i] != '.' {
			return nil, false
		}
		i++
	}
}

// parseTomlHeaderLine parses a trimmed, comment-stripped line as a table
// or array-table header, returning its segment values.
func parseTomlHeaderLine(t string) (segs []string, array, ok bool) {
	if strings.HasPrefix(t, "[[") && strings.HasSuffix(t, "]]") {
		segs, ok = parseTomlKeyPath(strings.TrimSpace(t[2 : len(t)-2]))
		return segs, true, ok
	}
	if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
		segs, ok = parseTomlKeyPath(strings.TrimSpace(t[1 : len(t)-1]))
		return segs, false, ok
	}
	return nil, false, false
}

func tomlSegsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func tomlSegsHasPrefix(segs, prefix []string) bool {
	return len(segs) >= len(prefix) && tomlSegsEqual(segs[:len(prefix)], prefix)
}

// tomlBracketDelta is the net [/{ minus ]/} count of a line, ignoring
// brackets inside strings and comments. It tracks multi-line array and
// inline-table values so their element lines (e.g. ["serve"],) are not
// mistaken for table headers.
func tomlBracketDelta(line string) int {
	delta := 0
	inStr, inLiteral, esc := false, false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if inStr {
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if inLiteral {
			if c == '\'' {
				inLiteral = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '\'':
			inLiteral = true
		case '#':
			return delta
		case '[', '{':
			delta++
		case ']', '}':
			delta--
		}
	}
	return delta
}

// tomlBodyEnd scans lines from offset (just past a header line) and
// returns where the table body ends: the start of the first header line
// at bracket depth zero for which stop reports true, or len(src).
func tomlBodyEnd(src string, offset int, stop func(segs []string, array bool) bool) int {
	src, _ = tomlMaskStrings(src)
	depth := 0
	pos := offset
	for pos < len(src) {
		lineEnd := strings.IndexByte(src[pos:], '\n')
		next := len(src)
		line := src[pos:]
		if lineEnd >= 0 {
			line = src[pos : pos+lineEnd]
			next = pos + lineEnd + 1
		}
		if depth == 0 {
			t := stripTomlComment(strings.TrimSpace(line))
			if segs, array, ok := parseTomlHeaderLine(t); ok && stop(segs, array) {
				return pos
			}
		}
		depth += tomlBracketDelta(line)
		if depth < 0 {
			depth = 0
		}
		pos = next
	}
	return len(src)
}

// findBlockRange locates [header] in normalized (LF, no BOM) source and
// returns the slice up to the next header line. With includeChildren the
// range extends through [header.*] child tables (any segment quoting or
// dotted spacing); without it, the range is the table's direct body
// only. The header line itself may be indented and carry trailing
// whitespace or a comment, but must be in canonical segment form:
// variant spellings of the table itself are refused by the unsafe guard.
func findBlockRange(src, header string, includeChildren bool) *blockRange {
	orig := src
	src, _ = tomlMaskStrings(src)
	headerSegs, ok := parseTomlKeyPath(header)
	if !ok {
		return nil
	}
	reHeader := regexp.MustCompile(`(?m)^[ \t]*\[\s*` + escapeRe(header) + `\s*\][ \t]*(?:#.*)?$`)
	loc := reHeader.FindStringIndex(src)
	if loc == nil && tomlHasUnterminatedString(orig) {
		// The file is invalid TOML: an unterminated multi-line string
		// masks everything after it, including a block appended by a
		// previous upsert. Fall back to the unmasked scan so an upsert
		// stays readable by its own read paths; terminated strings keep
		// hiding their contents exactly as before.
		if fb := reHeader.FindStringIndex(orig); fb != nil {
			end := len(orig)
			if !includeChildren {
				return &blockRange{start: fb[0], end: end}
			}
			loc = fb
			src = orig
		}
	}
	if loc == nil {
		return nil
	}
	offset := loc[1]
	if offset < len(src) && src[offset] == '\n' {
		offset++
	}
	end := tomlBodyEnd(src, offset, func(segs []string, array bool) bool {
		if includeChildren && len(segs) > len(headerSegs) && tomlSegsHasPrefix(segs, headerSegs) {
			return false
		}
		return true
	})
	return &blockRange{start: loc[0], end: end}
}

// tomlHeaderVariantExists reports whether a header line names the same table
// in a shape findBlockRange cannot match: quoted or escaped segments (such
// as [mcp_servers."codegraph"] or [mcp_servers."codegrap\u0068"]), dotted
// spacing variants, or any array-table form of the table itself
// ([[mcp_servers."codegraph"]], [[mcp_servers . codegraph]]). Segments are
// compared by parsed value, so escape spellings cannot bypass the guard.
// Editing anyway would append a duplicate table, so callers must refuse.
func tomlHeaderVariantExists(src, header string) bool {
	headerSegs, ok := parseTomlKeyPath(header)
	if !ok {
		return false
	}
	found := false
	tomlWalk(src, func(l tomlLine) {
		if found {
			return
		}
		t := stripTomlComment(strings.TrimSpace(l.text))
		segs, array, ok := parseTomlHeaderLine(t)
		if !ok || !tomlSegsEqual(segs, headerSegs) {
			return
		}
		inner := t[1 : len(t)-1]
		if array {
			inner = t[2 : len(t)-2]
		}
		// Canonical form is handled by findBlockRange; an array table
		// of the same name is never the table being edited.
		if array || strings.TrimSpace(inner) != header {
			found = true
		}
	})
	return found
}

// tomlHasUnterminatedString reports whether src opens a multi-line
// string that is never closed. Such a file is invalid TOML; lexically the
// string swallows everything after it, including any table appended
// later, which is why findBlockRange has a fallback for it.
func tomlHasUnterminatedString(src string) bool {
	for i := 0; i < len(src); i++ {
		switch {
		case src[i] == '#':
			nl := strings.IndexByte(src[i:], '\n')
			if nl < 0 {
				return false
			}
			i += nl
		case strings.HasPrefix(src[i:], `"""`) || strings.HasPrefix(src[i:], "'''"):
			delim := src[i : i+3]
			closed := false
			for j := i + 3; j+3 <= len(src); j++ {
				if delim == `"""` && src[j] == '\\' {
					j++
				} else if src[j:j+3] == delim {
					closed = true
					i = j + 2
					break
				}
			}
			if !closed {
				return true
			}
		case src[i] == '"' || src[i] == '\'':
			j := i + 1
			for j < len(src) && src[j] != '\n' && src[j] != src[i] {
				if src[i] == '"' && src[j] == '\\' {
					j++
				}
				j++
			}
			i = j
		}
	}
	return false
}

// tomlMultiLineSpans returns the byte spans of the multi-line strings
// (triple-quoted basic and literal forms) in src, delimiters included,
// using the same scanning rules as tomlMaskStrings.
func tomlMultiLineSpans(src string) [][2]int {
	var spans [][2]int
	for i := 0; i < len(src); i++ {
		switch {
		case src[i] == '#':
			nl := strings.IndexByte(src[i:], '\n')
			if nl < 0 {
				return spans
			}
			i += nl
		case strings.HasPrefix(src[i:], `"""`) || strings.HasPrefix(src[i:], "'''"):
			delim, stop := src[i:i+3], len(src)
			for j := i + 3; j+3 <= len(src); j++ {
				if delim == `"""` && src[j] == '\\' {
					j++
				} else if src[j:j+3] == delim {
					stop = j + 3
					for k := 0; k < 2 && stop < len(src) && src[stop] == delim[0]; k++ {
						stop++
					}
					break
				}
			}
			spans = append(spans, [2]int{i, stop})
			i = stop - 1
		case src[i] == '"' || src[i] == '\'':
			j := i + 1
			for j < len(src) && src[j] != '\n' && src[j] != src[i] {
				if src[i] == '"' && src[j] == '\\' {
					j++
				}
				j++
			}
			i = j
		}
	}
	return spans
}

// tomlBlockEditUnsafe reports whether UpsertBlock/RemoveBlock must refuse:
// the shared guard (multi-line strings, ambiguous/inline/dotted shapes),
// quoted-segment header variants, or a multi-line string/array/inline value
// in the direct body that line-level preservation would orphan. A multi-line
// string value in the direct body is exempt when its key is one the new
// block sets (managed): the rendered block replaces the whole assignment,
// so nothing is orphaned. Unmanaged multi-line values still refuse.
func tomlBlockEditUnsafe(src, header string, managed map[string]bool) bool {
	if tomlUnsafeReason(src, header) != "" {
		return true
	}
	if tomlHeaderVariantExists(src, header) {
		return true
	}
	if r := findBlockRange(src, header, false); r != nil {
		if masked, _ := tomlMaskStrings(src); masked[r.start:r.end] != src[r.start:r.end] {
			for _, span := range tomlMultiLineSpans(src[r.start:r.end]) {
				lineStart := strings.LastIndex(src[r.start:r.start+span[0]], "\n") + 1
				line := src[r.start+lineStart : r.start+span[0]]
				m := reScalarField.FindStringSubmatch(line)
				if m == nil {
					return true
				}
				key := m[1]
				if key == "" {
					key = m[2]
				}
				if key == "" {
					key = m[3]
				}
				if !managed[key] {
					return true
				}
			}
		}
		for _, line := range strings.Split(src[r.start:r.end], "\n")[1:] {
			m := reScalarField.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			raw := strings.TrimSpace(stripTomlComment(m[4]))
			if (strings.HasPrefix(raw, "[") && !strings.HasSuffix(raw, "]")) ||
				(strings.HasPrefix(raw, "{") && !strings.HasSuffix(raw, "}")) {
				return true
			}
		}
	}
	return false
}

// preservedDirectLines returns existing direct-body lines that an upsert
// must keep: comments and key lines whose key the new block does not set.
// Managed keys are overwritten by the rendered block.
func preservedDirectLines(body string, managed map[string]bool) []string {
	var kept []string
	// Group physical lines into logical lines: a line that starts inside
	// a multi-line string is a continuation of the assignment that opened
	// the string, so the whole assignment is kept or dropped as one unit.
	spans := tomlMultiLineSpans(body)
	var lines []string
	off := 0
	for _, line := range strings.Split(body, "\n") {
		inside := false
		for _, span := range spans {
			if span[0] < off && off < span[1] {
				inside = true
				break
			}
		}
		if inside && len(lines) > 0 {
			lines[len(lines)-1] += "\n" + line
		} else {
			lines = append(lines, line)
		}
		off += len(line) + 1
	}
	for _, line := range lines[1:] { // skip header line
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "#") {
			kept = append(kept, line)
			continue
		}
		first := line
		if i := strings.IndexByte(first, '\n'); i >= 0 {
			first = first[:i]
		}
		m := reScalarField.FindStringSubmatch(first)
		if m == nil {
			// A dotted key rooted at a managed key (env.TOKEN = ...)
			// would collide with the rendered value/sub-table and
			// produce invalid TOML; the rendered block replaces it.
			if eq := strings.Index(first, "="); eq > 0 {
				if segs, ok := parseTomlKeyPath(strings.TrimSpace(first[:eq])); ok && len(segs) > 1 && managed[segs[0]] {
					continue
				}
			}
			kept = append(kept, line)
			continue
		}
		key := m[1]
		if key == "" {
			key = m[2]
		}
		if key == "" {
			key = m[3]
		}
		if !managed[key] {
			kept = append(kept, line)
		}
	}
	return kept
}

// isHeaderLine reports whether a trimmed line is a table or array-table header.
func isHeaderLine(t string) bool {
	t = stripTomlComment(t)
	if strings.HasPrefix(t, "[[") {
		return strings.HasSuffix(t, "]]")
	}
	return strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]")
}

// stripTomlComment cuts a trailing # comment, respecting quoted strings.
func stripTomlComment(t string) string {
	inStr, inLiteral, esc := false, false, false
	for i := 0; i < len(t); i++ {
		c := t[i]
		if inStr {
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if inLiteral {
			if c == '\'' {
				inLiteral = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '\'':
			inLiteral = true
		case '#':
			return strings.TrimRight(t[:i], " \t")
		}
	}
	return t
}

var reScalarField = regexp.MustCompile(`^\s*(?:([A-Za-z0-9_-]+)|'([^']*)'|"([^"]*)")\s*=\s*(.+?)\s*$`)

func parseScalarFields(blockText string) *TomlBlock {
	b := NewTomlBlock("")
	for _, line := range strings.Split(blockText, "\n") {
		m := reScalarField.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		key := m[1]
		if key == "" {
			key = m[2]
		}
		if key == "" {
			key = m[3]
		}
		raw := strings.TrimSpace(stripTomlComment(m[4]))
		if strings.HasPrefix(raw, "[") || strings.HasPrefix(raw, "{") {
			continue
		}
		switch {
		case raw == "true" || raw == "false":
			b.Set(key, raw == "true")
		case regexp.MustCompile(`^-?\d+(\.\d+)?$`).MatchString(raw):
			f, _ := strconv.ParseFloat(raw, 64)
			b.Set(key, f)
		case strings.HasPrefix(raw, `"`) && strings.HasSuffix(raw, `"`):
			if v, err := strconv.Unquote(raw); err == nil {
				b.Set(key, v)
			}
		case strings.HasPrefix(raw, `'`) && strings.HasSuffix(raw, `'`):
			b.Set(key, strings.ReplaceAll(raw[1:len(raw)-1], "''", "'"))
		}
	}
	return b
}

// tomlCanonicalizeForUpsert rewrites the target table's own representation
// into the canonical [header] form UpsertBlock edits, without touching any
// other content. It handles the valid shapes the parse-based guard in
// tomlBlockEditUnsafe otherwise refuses wholesale:
//
//   - a header spelled with quoted, escaped or spaced segments
//     ([mcp_servers."codegraph"], [mcp_servers . codegraph]): the same
//     table by parsed segment value, so the header line is respelled.
//   - a single array-table header ([[mcp_servers.codegraph]]): the one
//     element becomes the table. More than one array element, or an array
//     header alongside a plain one, still refuses (ok is false).
//   - a root-level inline table defining exactly the header
//     (mcp_servers.codegraph = { command = "old" }): expanded into a
//     [header] table with one key per line. Inline definitions under a
//     parent table or of a parent table are NOT expanded here; the guard
//     keeps refusing those variant shapes.
//
// ok is false when the shape cannot be canonicalized safely; the caller
// then falls back to the guard's refusal (src unchanged).
func tomlCanonicalizeForUpsert(src, header string) (string, bool) {
	headerSegs, ok := parseTomlKeyPath(header)
	if !ok {
		return src, false
	}
	type hdrLine struct {
		start, end int
		array      bool
		canonical  bool
	}
	var singles, arrays []hdrLine
	tomlWalk(src, func(l tomlLine) {
		t := strings.TrimSpace(stripTomlComment(l.text))
		segs, array, ok := parseTomlHeaderLine(t)
		if !ok || !tomlSegsEqual(segs, headerSegs) {
			return
		}
		inner := t[1 : len(t)-1]
		if array {
			inner = t[2 : len(t)-2]
		}
		hl := hdrLine{start: l.start, end: l.end, array: array, canonical: !array && strings.TrimSpace(inner) == header}
		if array {
			arrays = append(arrays, hl)
		} else {
			singles = append(singles, hl)
		}
	})
	switch {
	case len(singles) > 1 || len(arrays) > 1 || (len(arrays) == 1 && len(singles) > 0):
		return src, false // duplicate or mixed forms: guard refuses
	case len(arrays) == 1 || (len(singles) == 1 && !singles[0].canonical):
		hl := singles
		if len(arrays) == 1 {
			hl = arrays
		}
		line := src[hl[0].start:hl[0].end]
		open := strings.Index(line, "[")
		close := strings.LastIndex(line, "]") + 1
		if hl[0].array {
			if c := strings.LastIndex(line, "]]"); c >= 0 {
				close = c + 2
			}
		}
		if open < 0 || close <= open {
			return src, false
		}
		return src[:hl[0].start] + line[:open] + "[" + header + "]" + line[close:] + src[hl[0].end:], true
	case len(singles) == 1:
		return src, true // already canonical
	}
	// No header in any spelling: look for a root-level inline table that
	// defines exactly the header, before the first table header. Absence
	// is not a refusal - UpsertBlock's append path handles it; only a
	// matching definition that cannot be expanded refuses.
	var out string
	state := 0 // 0 searching, 1 expanded, 2 refuse
	tomlWalk(src, func(l tomlLine) {
		if state != 0 {
			return
		}
		t := strings.TrimSpace(stripTomlComment(l.text))
		if _, _, ok := parseTomlHeaderLine(t); ok {
			state = 1 // left the root region; out stays empty (no-op)
			return
		}
		m := reKeyPathLine.FindStringSubmatch(t)
		if m == nil {
			return
		}
		keys, ok := parseTomlKeyPath(m[1])
		if !ok || !tomlSegsEqual(keys, headerSegs) {
			return
		}
		value := strings.TrimSpace(t[len(m[0]):])
		expanded, ok := tomlExpandInlineTable(header, value)
		if !ok {
			state = 2
			return
		}
		out = src[:l.start] + expanded + src[l.end:]
		state = 1
	})
	if state == 2 {
		return src, false
	}
	if out == "" {
		return src, true
	}
	return out, true
}

// tomlExpandInlineTable renders a single-line inline table value
// ({ k = v, ... }) as a [header] table with one key per line. Nested
// braces/brackets and quoted strings inside values are preserved verbatim.
// Multi-line strings and unbalanced values refuse.
func tomlExpandInlineTable(header, value string) (string, bool) {
	if !strings.HasPrefix(value, "{") || strings.Contains(value, `"""`) || strings.Contains(value, "'''") {
		return "", false
	}
	end := tomlInlineTableEnd(value)
	if end < 0 || strings.TrimSpace(value[end:]) != "" {
		return "", false
	}
	inner := value[1 : end-1]
	var lines []string
	if strings.TrimSpace(inner) != "" {
		for _, entry := range tomlSplitInlineEntries(inner) {
			eq := tomlTopLevelEquals(entry)
			if eq < 0 {
				return "", false
			}
			keyText := strings.TrimSpace(entry[:eq])
			segs, ok := parseTomlKeyPath(keyText)
			if !ok || len(segs) != 1 {
				return "", false
			}
			val := strings.TrimSpace(entry[eq+1:])
			if val == "" {
				return "", false
			}
			lines = append(lines, keyText+" = "+val)
		}
	}
	return "[" + header + "]\n" + strings.Join(lines, "\n"), true
}

// tomlInlineTableEnd returns the offset just past the closing brace that
// matches the opening brace at the start of s, or -1.
func tomlInlineTableEnd(s string) int {
	depth := 0
	inStr, inLiteral, esc := false, false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inStr {
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if inLiteral {
			if c == '\'' {
				inLiteral = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '\'':
			inLiteral = true
		case '[', '{':
			depth++
		case ']', '}':
			depth--
			if depth == 0 {
				return i + 1
			}
			if depth < 0 {
				return -1
			}
		}
	}
	return -1
}

// tomlSplitInlineEntries splits an inline table body on top-level commas.
func tomlSplitInlineEntries(inner string) []string {
	var parts []string
	depth := 0
	inStr, inLiteral, esc := false, false, false
	start := 0
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if inStr {
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if inLiteral {
			if c == '\'' {
				inLiteral = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '\'':
			inLiteral = true
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, inner[start:i])
				start = i + 1
			}
		}
	}
	return append(parts, inner[start:])
}

// tomlTopLevelEquals returns the index of the first '=' at bracket depth
// zero in an inline-table entry, or -1.
func tomlTopLevelEquals(entry string) int {
	depth := 0
	inStr, inLiteral, esc := false, false, false
	for i := 0; i < len(entry); i++ {
		c := entry[i]
		if inStr {
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if inLiteral {
			if c == '\'' {
				inLiteral = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '\'':
			inLiteral = true
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		case '=':
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// findVariantBlockRange locates [header] spelled with quoted, escaped or
// spaced segments - a form findBlockRange's canonical regex cannot match -
// for read-only callers (HasBlock, TomlBlockField). Edit paths keep using
// findBlockRange plus the variant guard.
func findVariantBlockRange(src, header string) *blockRange {
	headerSegs, ok := parseTomlKeyPath(header)
	if !ok {
		return nil
	}
	var found *blockRange
	tomlWalk(src, func(l tomlLine) {
		if found != nil {
			return
		}
		t := strings.TrimSpace(stripTomlComment(l.text))
		segs, array, ok := parseTomlHeaderLine(t)
		if !ok || array || !tomlSegsEqual(segs, headerSegs) {
			return
		}
		inner := strings.TrimSpace(t[1 : len(t)-1])
		if inner == header {
			return // canonical: findBlockRange's job
		}
		found = &blockRange{start: l.start, end: tomlBodyEnd(src, l.next, func([]string, bool) bool { return true })}
	})
	return found
}

// UpsertBlock inserts or replaces a block's direct body; child tables
// ([header.*], e.g. an MCP env sub-table) and direct keys the block does
// not set are preserved — including a managed key or env table an older
// version wrote that the new block no longer sets, which cannot be told
// apart from user additions here. merge additionally keeps existing scalar fields
// as rendered values. Unsafe shapes (see tomlBlockEditUnsafe) return src
// unchanged rather than risk corrupting the file. BOM/CRLF style is kept.
func UpsertBlock(src string, block *TomlBlock, merge bool) string {
	norm, st := tomlNormalize(src)
	// Valid canonical shapes the guard cannot edit in place (quoted or
	// spaced header spellings, a single array-table header, a root-level
	// inline table) are first rewritten to the canonical [header] form;
	// shapes that cannot be canonicalized keep the guard's refusal.
	canon, ok := tomlCanonicalizeForUpsert(norm, block.Header)
	if !ok {
		return src
	}
	norm = canon
	managed := map[string]bool{}
	for _, k := range block.Keys {
		managed[k] = true
	}
	if tomlBlockEditUnsafe(norm, block.Header, managed) {
		return src
	}
	// A rendered env sub-table replaces any existing [header.env]; without
	// one, the existing child table is preserved untouched.
	if _, hasEnv := block.Fields["env"].(map[string]string); hasEnv {
		// Remove the existing env table and its descendants in any
		// segment spelling ([header.env], [header . env],
		// [header."env"], ["header".env]...); leaving one behind
		// would duplicate the rendered [header.env] table.
		for {
			r := findChildBlockRange(norm, block.Header, "env")
			if r == nil {
				break
			}
			norm = norm[:r.start] + norm[r.end:]
		}
	}
	effective := block
	r := findBlockRange(norm, block.Header, false)
	if merge && r != nil {
		existing := parseScalarFields(norm[r.start:r.end])
		merged := NewTomlBlock(block.Header)
		for _, k := range existing.Keys {
			merged.Set(k, existing.Fields[k])
		}
		for _, k := range block.Keys {
			merged.Set(k, block.Fields[k])
		}
		effective = merged
	}
	rendered := RenderBlock(effective)
	if r == nil {
		sep := "\n\n"
		switch {
		case len(norm) == 0 || strings.HasSuffix(norm, "\n\n"):
			sep = ""
		case strings.HasSuffix(norm, "\n"):
			sep = "\n"
		}
		return tomlRestore(norm+sep+rendered, st)
	}
	// Preserve unmanaged direct lines (user keys, comments) after the
	// rendered managed fields, before any child table.
	managed = map[string]bool{}
	for _, k := range effective.Keys {
		managed[k] = true
	}
	if kept := preservedDirectLines(norm[r.start:r.end], managed); len(kept) > 0 {
		// Rendered env sub-table must stay after direct keys.
		if i := strings.Index(rendered, "\n["+block.Header+".env]"); i >= 0 {
			rendered = rendered[:i+1] + strings.Join(kept, "\n") + "\n" + rendered[i+1:]
		} else {
			rendered += strings.Join(kept, "\n") + "\n"
		}
	}
	before := norm[:r.start]
	after := norm[r.end:]
	if before != "" && !strings.HasSuffix(before, "\n") {
		before += "\n"
	}
	if after != "" && !strings.HasPrefix(after, "\n") {
		after = "\n" + after
	}
	return tomlRestore(before+rendered+after, st)
}

// RemoveBlock deletes a block and all its child tables ([header.*],
// e.g. an MCP [header.env] holding secrets): a surviving child would
// still define the parent table in TOML, leaving the entry wired.
// Children are removed wherever they appear, including orphans whose
// parent table is already gone. Sibling tables and keys outside the
// block are untouched. Unsafe shapes refuse (src unchanged).
func RemoveBlock(src, header string) string {
	norm, st := tomlNormalize(src)
	if tomlUnsafeReason(norm, header) != "" || tomlHeaderVariantExists(norm, header) {
		return src
	}
	removed := false
	if r := findBlockRange(norm, header, false); r != nil {
		norm = norm[:r.start] + norm[r.end:]
		removed = true
	}
	for {
		r := findChildBlockRange(norm, header)
		if r == nil {
			break
		}
		norm = norm[:r.start] + norm[r.end:]
		removed = true
	}
	if !removed {
		return src
	}
	return tomlRestore(norm, st)
}

// findChildBlockRange locates the first table under header whose path
// starts with tail (any child when tail is empty), in any segment spelling
// (quoted segments, dotted spacing), and returns its direct body. Descendant
// tables match the same prefix, so repeated calls remove the whole subtree.
func findChildBlockRange(src, header string, tail ...string) *blockRange {
	headerSegs, ok := parseTomlKeyPath(header)
	if !ok {
		return nil
	}
	prefix := append(append([]string(nil), headerSegs...), tail...)
	return findTomlTableRange(src, func(segs []string) bool {
		return len(segs) > len(headerSegs) && tomlSegsHasPrefix(segs, prefix)
	})
}

// findTomlTableRange returns the direct-body range of the first table
// header whose segments satisfy match. Scanning goes through tomlBodyEnd,
// so strings and bracket-balanced array lines never end the range early.
func findTomlTableRange(src string, match func(segs []string) bool) *blockRange {
	start := tomlBodyEnd(src, 0, func(segs []string, _ bool) bool { return match(segs) })
	if start == len(src) {
		return nil
	}
	next := len(src)
	if nl := strings.IndexByte(src[start:], '\n'); nl >= 0 {
		next = start + nl + 1
	}
	return &blockRange{start: start, end: tomlBodyEnd(src, next, func([]string, bool) bool { return true })}
}

// BlockText returns the raw text of a [header] table including its child
// tables; ok is false when the table is absent.
func BlockText(src, header string) (string, bool) {
	norm, st := tomlNormalize(src)
	r := findBlockRange(norm, header, true)
	if r == nil {
		return "", false
	}
	return tomlRestore(norm[r.start:r.end], st), true
}

func HasBlock(src, header string) bool {
	norm, _ := tomlNormalize(src)
	return findBlockRange(norm, header, false) != nil || findVariantBlockRange(norm, header) != nil
}

// TomlBlockField reads one scalar field from a [header] table's direct
// body ("" if absent).
func TomlBlockField(src, header, key string) string {
	norm, _ := tomlNormalize(src)
	r := findBlockRange(norm, header, false)
	if r == nil {
		r = findVariantBlockRange(norm, header)
	}
	if r == nil {
		return ""
	}
	masked, _ := tomlMaskStrings(norm)
	b := parseScalarFields(masked[r.start:r.end])
	if _, ok := b.Fields[key]; !ok && tomlHasUnterminatedString(norm) {
		// The range came from findBlockRange's unmasked fallback for an
		// unterminated string; the masked slice is blank there.
		b = parseScalarFields(norm[r.start:r.end])
	}
	if v, ok := b.Fields[key].(string); ok {
		return v
	}
	return ""
}

// tomlTopKeyRegexp matches a root key line (any key quoting).
func tomlTopKeyRegexp(key string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)^[ \t]*` + tomlKeyPattern(key) + `[ \t]*=.*$`)
}

// SetTomlTopKey sets/replaces the first root-level string key occurrence,
// scoped to before the first [section]. Keys inside tables or multi-line
// strings are never touched; $-sequences in value are literal.
func SetTomlTopKey(src, key, value string) string {
	norm, st := tomlNormalize(src)
	masked, _ := tomlMaskStrings(norm)
	rootEnd := tomlRootEnd(norm)
	line := key + ` = "` + tomlEscapeStr(value) + `"`
	if loc := tomlTopKeyRegexp(key).FindStringIndex(masked[:rootEnd]); loc != nil {
		if masked[loc[0]:loc[1]] != norm[loc[0]:loc[1]] {
			return src // key line starts or ends a multi-line string
		}
		return tomlRestore(norm[:loc[0]]+line+norm[loc[1]:], st)
	}
	if norm == "" {
		return tomlRestore(line+"\n", st)
	}
	return tomlRestore(line+"\n"+norm, st)
}

// GetTomlTopKey reads a root-level string key's value ("" if absent).
// Both basic ("...") and literal ('...') values are recognised.
func GetTomlTopKey(src, key string) string {
	norm, _ := tomlNormalize(src)
	masked, _ := tomlMaskStrings(norm)
	root := masked[:tomlRootEnd(norm)]
	re := regexp.MustCompile(`(?m)^[ \t]*` + tomlKeyPattern(key) + `[ \t]*=[ \t]*(?:"((?:[^"\\]|\\.)*)"|'([^']*)')`)
	m := re.FindStringSubmatch(root)
	if m == nil {
		return ""
	}
	if m[2] != "" || strings.Contains(m[0], `'`) && m[1] == "" {
		return m[2]
	}
	if v, err := strconv.Unquote(`"` + m[1] + `"`); err == nil {
		return v
	}
	return m[1]
}

// RemoveTomlTopKey deletes the first root-level key line. No-op if absent.
func RemoveTomlTopKey(src, key string) string {
	norm, st := tomlNormalize(src)
	masked, _ := tomlMaskStrings(norm)
	rootEnd := tomlRootEnd(norm)
	loc := tomlTopKeyRegexp(key).FindStringIndex(masked[:rootEnd])
	if loc == nil {
		return src
	}
	if masked[loc[0]:loc[1]] != norm[loc[0]:loc[1]] {
		return src // key line starts or ends a multi-line string
	}
	end := loc[1]
	if end < len(norm) && norm[end] == '\n' {
		end++
	}
	return tomlRestore(norm[:loc[0]]+norm[end:], st)
}
