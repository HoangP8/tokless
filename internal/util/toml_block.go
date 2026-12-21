package util

import (
	"regexp"
	"strings"
)

const tomlBOM = "\uFEFF"

type tomlStyle struct {
	bom  bool
	crlf bool
}

func tomlNormalize(src string) (string, tomlStyle) {
	var st tomlStyle
	if strings.HasPrefix(src, tomlBOM) {
		st.bom = true
		src = strings.TrimPrefix(src, tomlBOM)
	}
	if strings.ContainsAny(src, "\r") {
		rest := strings.ReplaceAll(src, "\r\n", "")
		st.crlf = !strings.ContainsAny(rest, "\r\n")
		src = strings.ReplaceAll(src, "\r\n", "\n")
		src = strings.ReplaceAll(src, "\r", "\n")
	}
	return src, st
}

func tomlRestore(src string, st tomlStyle) string {
	if st.crlf {
		src = strings.ReplaceAll(src, "\n", "\r\n")
	}
	if st.bom {
		src = tomlBOM + src
	}
	return src
}

func tomlKeyPattern(key string) string {
	k := regexp.QuoteMeta(key)
	return `(?:` + k + `|"` + k + `"|'` + k + `')`
}

func tomlHeaderRegexp(header string) *regexp.Regexp {
	return regexp.MustCompile(`^\[\s*` + regexp.QuoteMeta(header) + `\s*\]$`)
}

func tomlQuotedHeaderRegexp(header string) *regexp.Regexp {
	h := regexp.QuoteMeta(header)
	return regexp.MustCompile(`^\[\s*(?:"` + h + `"|'` + h + `')\s*\]$`)
}

// tomlLine spans one source line.
type tomlLine struct {
	start, end int
	next       int
	text       string
}

func tomlWalk(src string, fn func(tomlLine)) {
	src, _ = tomlMaskStrings(src)
	for off := 0; off < len(src); {
		nl := strings.IndexByte(src[off:], '\n')
		end := len(src)
		next := len(src)
		if nl >= 0 {
			end = off + nl
			next = end + 1
		}
		fn(tomlLine{start: off, end: end, next: next, text: src[off:end]})
		if next <= off {
			return
		}
		off = next
	}
}

// tomlRootEnd is where root keys end and the first table starts. Depth
// aware, so a [...] line inside a multi-line array is not a header.
func tomlRootEnd(src string) int {
	return tomlBodyEnd(src, 0, func([]string, bool) bool { return true })
}

// tomlMaskStrings blanks the text of multi-line strings (triple-quoted
// basic and literal forms) to spaces, keeping newlines and byte offsets, so
// line scanners never read string content as keys, headers or brackets.
// hid reports a string line that reads as a table header; block edits
// refuse that shape.
func tomlMaskStrings(src string) (masked string, hid bool) {
	b := []byte(src)
	for i := 0; i < len(src); i++ {
		switch {
		case src[i] == '#':
			nl := strings.IndexByte(src[i:], '\n')
			if nl < 0 {
				return string(b), hid
			}
			i += nl
		case strings.HasPrefix(src[i:], `"""`) || strings.HasPrefix(src[i:], "'''"):
			delim, stop, closed := src[i:i+3], len(src), false
			for j := i + 3; j+3 <= len(src); j++ {
				if delim == `"""` && src[j] == '\\' {
					j++
				} else if src[j:j+3] == delim {
					stop, closed = j+3, true
					for k := 0; k < 2 && stop < len(src) && src[stop] == delim[0]; k++ {
						stop++
					}
					break
				}
			}
			if closed {
				for _, line := range strings.Split(src[i:stop], "\n") {
					hid = hid || isHeaderLine(strings.TrimSpace(line))
				}
			}
			for j := i; j < stop; j++ {
				if b[j] != '\n' {
					b[j] = ' '
				}
			}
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
	return string(b), hid
}

// tomlBlockSpan locates the single [header] table and its direct body.
func tomlBlockSpan(src, header string) (headerEnd, bodyEnd, headers, quoted, arrays int, ok bool) {
	hdr := tomlHeaderRegexp(header)
	quotedRE := tomlQuotedHeaderRegexp(header)
	arr := regexp.MustCompile(`^\[\[\s*` + regexp.QuoteMeta(header) + `\s*\]\]$`)
	headerEnd = -1
	tomlWalk(src, func(l tomlLine) {
		t := strings.TrimSpace(stripTomlComment(l.text))
		switch {
		case hdr.MatchString(t):
			headers++
			if headerEnd < 0 {
				headerEnd = l.next
			}
		case quotedRE.MatchString(t):
			quoted++
		case arr.MatchString(t):
			arrays++
		}
	})
	if headers == 0 {
		return headerEnd, len(src), headers, quoted, arrays, false
	}
	bodyEnd = tomlBodyEnd(src, headerEnd, func([]string, bool) bool { return true })
	return headerEnd, bodyEnd, headers, quoted, arrays, true
}

// tomlUnsafeReason reports why a block edit would risk corrupting the file.
func tomlUnsafeReason(src, header string) string {
	masked, hid := tomlMaskStrings(src)
	if hid {
		return "multi-line string"
	}
	if tomlHasUnterminatedString(src) {
		return "unterminated string"
	}
	if _, _, headers, quoted, arrays, _ := tomlBlockSpan(src, header); quoted > 0 || arrays > 0 || headers > 1 {
		return "ambiguous table shape"
	}
	return tomlKeyShape(masked, header)
}

// reKeyPathLine captures the dotted key of a "key = value" line.
var reKeyPathLine = regexp.MustCompile(`^((?:[A-Za-z0-9_-]+|"(?:[^"\\]|\\.)*"|'[^']*')(?:[ \t]*\.[ \t]*(?:[A-Za-z0-9_-]+|"(?:[^"\\]|\\.)*"|'[^']*'))*)[ \t]*=`)

// tomlKeyShape reports a key line outside [header] that defines header or
// one of its parent tables, as an inline table or dotted keys. Keys inside
// [header] or its children, and keys of unrelated tables, are fine. Such a
// shape cannot be edited as a table, so callers refuse it.
func tomlKeyShape(masked, header string) string {
	headerSegs, ok := parseTomlKeyPath(header)
	if !ok {
		return ""
	}
	var cur []string
	depth := 0
	for _, line := range strings.Split(masked, "\n") {
		t := strings.TrimSpace(stripTomlComment(line))
		if segs, _, ok := parseTomlHeaderLine(t); depth == 0 && ok {
			cur = segs
		} else if m := reKeyPathLine.FindStringSubmatch(t); depth == 0 && m != nil && !tomlSegsHasPrefix(cur, headerSegs) {
			if keys, ok := parseTomlKeyPath(m[1]); ok {
				full := append(append([]string(nil), cur...), keys...)
				if tomlSegsHasPrefix(full, headerSegs) {
					if len(full) > len(headerSegs) {
						return "dotted keys"
					}
					return "inline table"
				}
				if tomlSegsHasPrefix(headerSegs, full) {
					return "inline table"
				}
			}
		}
		depth += tomlBracketDelta(line)
		if depth < 0 {
			depth = 0
		}
	}
	return ""
}

func tomlKeyLineRegexp(key string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)^[ \t]*` + tomlKeyPattern(key) + `[ \t]*=[ \t]*(.*)$`)
}

func tomlDottedKeyLineRegexp(header, key string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)^[ \t]*` + tomlKeyPattern(header) + `[ \t]*\.[ \t]*` + tomlKeyPattern(key) + `[ \t]*=[ \t]*(.*)$`)
}

// TomlBlockRawField reads a raw value from [header] or the root dotted form.
func TomlBlockRawField(src, header, key string) (string, bool) {
	norm, _ := tomlNormalize(src)
	masked, _ := tomlMaskStrings(norm)
	rootEnd := tomlRootEnd(norm)
	if m := tomlDottedKeyLineRegexp(header, key).FindStringSubmatch(masked[:rootEnd]); m != nil {
		if v := strings.TrimSpace(stripTomlComment(m[1])); v != "" {
			return v, true
		}
	}
	headerEnd, bodyEnd, _, _, _, ok := tomlBlockSpan(norm, header)
	if !ok {
		return "", false
	}
	body := masked[headerEnd:bodyEnd]
	if m := tomlKeyLineRegexp(key).FindStringSubmatch(body); m != nil {
		if v := strings.TrimSpace(stripTomlComment(m[1])); v != "" {
			return v, true
		}
	}
	return "", false
}

// SetTomlBlockKey sets key in [header], editing only that line.
func SetTomlBlockKey(src, header, key, rawValue string) (out string, tableCreated, ok bool) {
	norm, st := tomlNormalize(src)
	if tomlUnsafeReason(norm, header) != "" {
		return src, false, false
	}
	if norm != "" && !strings.HasSuffix(norm, "\n") {
		norm += "\n"
	}
	line := key + " = " + rawValue
	headerEnd, bodyEnd, headers, _, _, _ := tomlBlockSpan(norm, header)
	if headers == 0 {
		if strings.TrimSpace(norm) == "" {
			return tomlVerified(src, "["+header+"]\n"+line+"\n", st, header, key, rawValue, true)
		}
		return tomlVerified(src, norm+"\n["+header+"]\n"+line+"\n", st, header, key, rawValue, true)
	}
	masked, _ := tomlMaskStrings(norm)
	if loc := tomlKeyLineRegexp(key).FindStringIndex(masked[headerEnd:bodyEnd]); loc != nil {
		start := headerEnd + loc[0]
		end := headerEnd + loc[1]
		if masked[start:end] != norm[start:end] {
			return src, false, false // key line starts or ends a multi-line string
		}
		return tomlVerified(src, norm[:start]+line+norm[end:], st, header, key, rawValue, false)
	}
	return tomlVerified(src, norm[:headerEnd]+line+"\n"+norm[headerEnd:], st, header, key, rawValue, false)
}

// tomlVerified rejects edits that do not read back as intended.
func tomlVerified(src, next string, st tomlStyle, header, key, rawValue string, tableCreated bool) (string, bool, bool) {
	out := tomlRestore(next, st)
	if v, ok := TomlBlockRawField(out, header, key); !ok || v != rawValue {
		return src, false, false
	}
	return out, tableCreated, true
}

// RemoveTomlBlockKey deletes key from [header].
func RemoveTomlBlockKey(src, header, key string) (out string, removed, tableEmpty, ok bool) {
	norm, st := tomlNormalize(src)
	if tomlUnsafeReason(norm, header) != "" {
		return src, false, false, false
	}
	headerEnd, bodyEnd, _, _, _, found := tomlBlockSpan(norm, header)
	if !found {
		return src, false, false, true
	}
	masked, _ := tomlMaskStrings(norm)
	loc := tomlKeyLineRegexp(key).FindStringIndex(masked[headerEnd:bodyEnd])
	if loc == nil {
		return src, false, false, true
	}
	start := headerEnd + loc[0]
	end := headerEnd + loc[1]
	if masked[start:end] != norm[start:end] {
		return src, false, false, false
	}
	if end < len(norm) && norm[end] == '\n' {
		end++
	}
	removedLen := end - start
	next := norm[:start] + norm[end:]
	for _, l := range strings.Split(next[headerEnd:bodyEnd-removedLen], "\n") {
		if t := strings.TrimSpace(stripTomlComment(l)); t != "" {
			return tomlRestore(next, st), true, false, true
		}
	}
	return tomlRestore(next, st), true, true, true
}

// RemoveTomlBlock deletes [header] and its body, keeping child tables.
func RemoveTomlBlock(src, header string) (string, bool) {
	norm, st := tomlNormalize(src)
	if tomlUnsafeReason(norm, header) != "" {
		return src, false
	}
	r := findBlockRange(norm, header, false)
	if r == nil {
		return src, false
	}
	start, end := r.start, r.end
	if end == len(norm) && start >= 2 && norm[start-1] == '\n' && norm[start-2] == '\n' {
		start--
	}
	return tomlRestore(norm[:start]+norm[end:], st), true
}
