package util

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

// Comment-preserving edits for user JSONC configs. Each edit splices text into
// the raw file, so bytes outside the touched member stay as the user wrote them.

var errJSONCShape = errors.New("jsonc: unexpected layout")

// jsonMember is one object member as byte offsets into the raw text.
type jsonMember struct {
	key      string
	keyStart int // opening quote of the key
	valStart int
	valEnd   int // just past the value
	comma    int // comma after the value, or -1
}

// jsonOp is one change at a path: set val, remove the member, or with add,
// append val (an array of items) to the array at the path.
type jsonOp struct {
	val    any
	remove bool
	add    bool
}

// EditJSONC returns raw with cfg written over it. Only members that differ from
// what raw parses to are touched, so comments and layout elsewhere stay byte for
// byte. Empty input is rewritten whole; UTF-16 input with comments is refused.
func EditJSONC(raw string, cfg *OrderedMap) (string, error) {
	bom := ""
	if strings.HasPrefix(raw, "\uFEFF") {
		bom = "\uFEFF"
	}
	body := raw[len(bom):]
	if t := strings.TrimSpace(body); t == "" || t == "null" {
		return StringifyJSON(cfg), nil
	}
	if NormalizeJSONText(body) != body {
		if HasJSONCComments(body) {
			return "", errors.New("jsonc: UTF-16 config with comments cannot be edited in place")
		}
		return StringifyJSON(cfg), nil
	}
	before, err := ParseJsonc(body)
	if err != nil {
		return "", err
	}
	out, err := mergeJSONC(body, nil, before, cfg)
	if err != nil {
		return "", err
	}
	out = bom + out
	// Final check: the edited text must parse back to cfg, key order aside.
	got, err := ParseJsonc(out)
	if err != nil {
		return "", err
	}
	if !JSONEqual(got, cfg) {
		return "", errors.New("jsonc: edit does not match the config")
	}
	return out, nil
}

// WriteJSONC edits raw with cfg and writes the result to path.
func WriteJSONC(path, raw string, cfg *OrderedMap) error {
	content, err := EditJSONC(raw, cfg)
	if err != nil {
		return err
	}
	return WriteFile(path, content)
}

// JSONEqual reports whether a and b hold the same JSON, key order aside.
func JSONEqual(a, b any) bool {
	x, errA := canonJSON(a)
	y, errB := canonJSON(b)
	return errA == nil && errB == nil && bytes.Equal(x, y)
}

// canonJSON re-decodes v and marshals it again, so every object has sorted keys.
func canonJSON(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var tree any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&tree); err != nil {
		return nil, err
	}
	return json.Marshal(tree)
}

// mergeJSONC applies the differences between before and after under path to text.
func mergeJSONC(text string, path []string, before, after *OrderedMap) (string, error) {
	keyPath := func(k string) []string { return append(append([]string{}, path...), k) }
	var err error
	for _, k := range before.Keys() {
		if _, ok := after.Get(k); !ok {
			if text, err = applyEdit(text, keyPath(k), jsonOp{remove: true}); err != nil {
				return "", err
			}
		}
	}
	for _, k := range after.Keys() {
		av, _ := after.Get(k)
		bv, had := before.Get(k)
		if had && JSONEqual(av, bv) {
			continue
		}
		am, aMap := av.(*OrderedMap)
		bm, bMap := bv.(*OrderedMap)
		aa, aArr := av.([]any)
		ba, bArr := bv.([]any)
		switch {
		case had && aMap && bMap:
			text, err = mergeJSONC(text, keyPath(k), bm, am)
		case had && aArr && bArr && len(aa) > len(ba) && JSONEqual(aa[:len(ba)], ba):
			text, err = applyEdit(text, keyPath(k), jsonOp{val: aa[len(ba):], add: true})
		default:
			text, err = applyEdit(text, keyPath(k), jsonOp{val: av})
		}
		if err != nil {
			return "", err
		}
	}
	return text, nil
}

// applyEdit makes one change at path in body, which has no BOM.
func applyEdit(body string, path []string, op jsonOp) (string, error) {
	m, ok := maskJSONC(body, false)
	if !ok {
		return "", errJSONCShape
	}
	return editObject(body, m, skipWS(m, 0), path, op)
}

// editObject applies op inside the object that opens at open. It descends one
// path element at a time. A missing parent chain is inserted in one step.
func editObject(body, m string, open int, path []string, op jsonOp) (string, error) {
	if open >= len(m) || m[open] != '{' {
		return "", errJSONCShape
	}
	members, closeAt, err := jsonObject(m, open)
	if err != nil {
		return "", err
	}
	idx := -1
	for k, mem := range members {
		if mem.key == path[0] {
			idx = k
		}
	}
	switch {
	case len(path) > 1 && idx >= 0:
		return editObject(body, m, members[idx].valStart, path[1:], op)
	case len(path) > 1:
		if op.remove {
			return body, nil
		}
		return insertMember(body, m, open, closeAt, members, path[0], nestJSON(path[1:], op.val))
	case idx >= 0 && op.remove:
		return removeMember(body, members, idx), nil
	case idx >= 0 && op.add:
		return appendItems(body, m, members[idx].valStart, op.val.([]any))
	case idx >= 0:
		return replaceMember(body, m, members[idx], op.val, strings.Contains(body[open:closeAt], "\n"))
	case op.remove:
		return body, nil
	}
	return insertMember(body, m, open, closeAt, members, path[0], op.val)
}

// nestJSON wraps val in one object per path element.
func nestJSON(path []string, val any) any {
	for j := len(path) - 1; j >= 0; j-- {
		obj := NewOrderedMap()
		obj.Set(path[j], val)
		val = obj
	}
	return val
}

// insertMember appends key to the object. In a multi-line object the member gets
// its own line, placed after any comment on the last member's line.
func insertMember(body, m string, open, closeAt int, members []jsonMember, key string, val any) (string, error) {
	kb, err := marshalNoEscape(key)
	if err != nil {
		return "", err
	}
	nl := eolOf(body)
	multi := strings.Contains(body[open:closeAt], "\n")
	unit, prefix := "", ""
	if multi {
		unit = indentUnit(m)
		prefix = lineIndent(body, open) + unit
		if len(members) > 0 {
			prefix = lineIndent(body, members[len(members)-1].keyStart)
		}
	}
	text, err := jsonText(val, prefix, unit, nl)
	if err != nil {
		return "", err
	}
	member := string(kb) + ": " + text
	if len(members) == 0 {
		if multi {
			member = nl + prefix + member
		}
		return body[:open+1] + member + body[open+1:], nil
	}
	return insertAfter(body, m, closeAt, members[len(members)-1], multi, prefix, []string{member}), nil
}

// insertAfter places texts after last, the final member or element of the list
// that closes at closeAt. Texts after the first are joined with commas.
func insertAfter(body, m string, closeAt int, last jsonMember, multi bool, prefix string, texts []string) string {
	if last.comma >= 0 {
		at, sep := afterLine(body, m, last.comma+1, closeAt, multi, prefix)
		return body[:at] + sep + strings.Join(texts, ","+sep) + body[at:]
	}
	at, sep := afterLine(body, m, last.valEnd, closeAt, multi, prefix)
	return body[:last.valEnd] + "," + body[last.valEnd:at] + sep + strings.Join(texts, ","+sep) + body[at:]
}

// afterLine returns where new text goes after anchor, and the separator that
// starts it. In a multi-line list that is the end of anchor's line, so a comment
// on that line stays where it is.
func afterLine(body, m string, anchor, closeAt int, multi bool, prefix string) (int, string) {
	if p := strings.IndexByte(m[anchor:closeAt], '\n'); multi && p >= 0 {
		at := anchor + p
		if at > anchor && body[at-1] == '\r' {
			at--
		}
		return at, eolOf(body) + prefix
	}
	return anchor, " "
}

// appendItems adds items after the last element of the array that opens at open.
// An empty array gets them after its opening line. Comments inside the array stay.
func appendItems(body, m string, open int, items []any) (string, error) {
	lastStart, lastEnd, lastComma := -1, -1, -1
	i := skipWS(m, open+1)
	for i < len(m) && m[i] != ']' {
		e, err := skipValue(m, i)
		if err != nil {
			return "", err
		}
		lastStart, lastEnd, lastComma = i, e, -1
		i = skipWS(m, e)
		if i < len(m) && m[i] == ',' {
			lastComma = i
			i = skipWS(m, i+1)
		}
	}
	closeAt := i
	if closeAt >= len(m) {
		return "", errJSONCShape
	}
	nl := eolOf(body)
	multi := strings.Contains(body[open:closeAt], "\n")
	unit, prefix := "", ""
	if multi {
		unit = indentUnit(m)
		prefix = lineIndent(body, open) + unit
		if lastStart >= 0 {
			prefix = lineIndent(body, lastStart)
		}
	}
	texts := make([]string, 0, len(items))
	for _, it := range items {
		text, err := jsonText(it, prefix, unit, nl)
		if err != nil {
			return "", err
		}
		texts = append(texts, text)
	}
	if lastStart < 0 {
		at, sep := afterLine(body, m, open+1, closeAt, multi, prefix)
		if !multi {
			sep = ""
		}
		return body[:at] + sep + strings.Join(texts, ","+sep) + body[at:], nil
	}
	return insertAfter(body, m, closeAt, jsonMember{valEnd: lastEnd, comma: lastComma}, multi, prefix, texts), nil
}

func replaceMember(body, m string, mem jsonMember, val any, multi bool) (string, error) {
	unit, prefix := "", ""
	if multi {
		unit, prefix = indentUnit(m), lineIndent(body, mem.keyStart)
	}
	text, err := jsonText(val, prefix, unit, eolOf(body))
	if err != nil {
		return "", err
	}
	return body[:mem.valStart] + text + body[mem.valEnd:], nil
}

// removeMember deletes members[idx] and one comma. Comments on other lines stay.
func removeMember(body string, members []jsonMember, idx int) string {
	mem := members[idx]
	if mem.comma >= 0 {
		s, e := lineSpan(body, mem.keyStart, mem.comma+1)
		return body[:s] + body[e:]
	}
	s, e := lineSpan(body, mem.keyStart, mem.valEnd)
	if idx == 0 {
		return body[:s] + body[e:]
	}
	// Last member: its separator is the comma after the previous member.
	comma := members[idx-1].comma
	if strings.Trim(body[comma+1:mem.keyStart], " \t") == "" {
		return body[:comma] + body[mem.valEnd:]
	}
	return body[:comma] + body[comma+1:s] + body[e:]
}

// lineSpan widens [s, e) to whole lines when only blanks surround it. Otherwise
// it keeps the line and takes only the blanks that follow e.
func lineSpan(body string, s, e int) (int, int) {
	j := e
	for j < len(body) && (body[j] == ' ' || body[j] == '\t') {
		j++
	}
	ls := strings.LastIndexByte(body[:s], '\n') + 1
	if strings.Trim(body[ls:s], " \t") != "" {
		return s, j
	}
	k := j
	if k < len(body) && body[k] == '\r' {
		k++
	}
	switch {
	case k == len(body):
		return ls, k
	case body[k] == '\n':
		return ls, k + 1
	}
	return s, j
}

// jsonText renders val. A non-empty unit indents the nested lines under prefix, and each line ends with nl.
func jsonText(val any, prefix, unit, nl string) (string, error) {
	b, err := marshalNoEscape(val)
	if err != nil || unit == "" {
		return string(b), err
	}
	var buf bytes.Buffer
	err = json.Indent(&buf, b, prefix, unit)
	return strings.ReplaceAll(buf.String(), "\n", nl), err
}

// eolOf returns the line ending the body uses.
func eolOf(body string) string {
	if strings.Contains(body, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// lineIndent returns the blanks that start the line holding idx.
func lineIndent(body string, idx int) string {
	start := strings.LastIndexByte(body[:idx], '\n') + 1
	end := start
	for end < idx && (body[end] == ' ' || body[end] == '\t') {
		end++
	}
	return body[start:end]
}

// indentUnit is the indent of the first member under the root brace: one level.
// m is the masked text, so comment lines do not set the step.
func indentUnit(m string) string {
	for _, line := range strings.Split(m, "\n")[1:] {
		trimmed := strings.TrimLeft(line, " \t")
		if n := len(line) - len(trimmed); n > 0 && strings.TrimSpace(trimmed) != "" && trimmed[0] != '}' && trimmed[0] != ']' {
			return line[:n]
		}
	}
	return "  "
}

// jsonObject lists the members of the object that opens at open, and the offset of its closing brace.
// m is the masked text, so comments are blanks and offsets match the raw text.
func jsonObject(m string, open int) ([]jsonMember, int, error) {
	var members []jsonMember
	i := skipWS(m, open+1)
	for i < len(m) && m[i] != '}' {
		if m[i] != '"' {
			return nil, 0, errJSONCShape
		}
		ke, err := skipString(m, i)
		if err != nil {
			return nil, 0, err
		}
		var key string
		if err := json.Unmarshal([]byte(m[i:ke]), &key); err != nil {
			return nil, 0, err
		}
		colon := skipWS(m, ke)
		if colon >= len(m) || m[colon] != ':' {
			return nil, 0, errJSONCShape
		}
		vs := skipWS(m, colon+1)
		ve, err := skipValue(m, vs)
		if err != nil {
			return nil, 0, err
		}
		mem := jsonMember{key: key, keyStart: i, valStart: vs, valEnd: ve, comma: -1}
		i = skipWS(m, ve)
		if i < len(m) && m[i] == ',' {
			mem.comma = i
			i = skipWS(m, i+1)
		}
		members = append(members, mem)
	}
	if i >= len(m) {
		return nil, 0, errJSONCShape
	}
	return members, i, nil
}

// skipWS returns the offset of the first non-blank byte at or after i.
func skipWS(m string, i int) int {
	for i < len(m) && strings.IndexByte(" \t\r\n", m[i]) >= 0 {
		i++
	}
	return i
}

// skipString returns the offset just past the string whose opening quote is at i.
func skipString(m string, i int) (int, error) {
	for j := i + 1; j < len(m); j++ {
		switch m[j] {
		case '\\':
			j++
		case '"':
			return j + 1, nil
		}
	}
	return 0, errJSONCShape
}

// skipValue returns the offset just past the value that starts at i.
func skipValue(m string, i int) (int, error) {
	if i >= len(m) {
		return 0, errJSONCShape
	}
	switch m[i] {
	case '"':
		return skipString(m, i)
	case '{', '[':
		depth := 0
		for j := i; j < len(m); j++ {
			switch m[j] {
			case '"':
				end, err := skipString(m, j)
				if err != nil {
					return 0, err
				}
				j = end - 1
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return j + 1, nil
				}
			}
		}
		return 0, errJSONCShape
	}
	j := i
	for j < len(m) && strings.IndexByte(",}] \t\r\n", m[j]) < 0 {
		j++
	}
	return j, nil
}
