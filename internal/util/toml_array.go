package util

import "strings"

// TomlArrayTable is one [[header]] element and its byte range.
type TomlArrayTable struct {
	Start, End int
	Fields     map[string]TomlValue
}

// TomlArrayTables lists the [[header]] elements of src; ok is false when they
// cannot be edited safely.
func TomlArrayTables(src, header string) (tables []TomlArrayTable, ok bool) {
	want, valid := parseTomlKeyPath(header)
	masked, hid := tomlMaskStrings(src)
	if !valid || hid || tomlHasUnterminatedString(src) || tomlKeyShape(masked, header) != "" {
		return nil, false
	}
	anyHeader := func([]string, bool) bool { return true }
	for pos := tomlRootEnd(src); pos < len(src); {
		next := len(src)
		if nl := strings.IndexByte(src[pos:], '\n'); nl >= 0 {
			next = pos + nl + 1
		}
		segs, array, _ := parseTomlHeaderLine(strings.TrimSpace(stripTomlComment(masked[pos:next])))
		end := tomlBodyEnd(src, next, anyHeader)
		if tomlSegsEqual(segs, want) {
			if !array {
				return nil, false
			}
			last, off := next, next
			for _, line := range strings.SplitAfter(masked[next:end], "\n") {
				off += len(line)
				if strings.TrimSpace(stripTomlComment(line)) != "" {
					last = off
				}
			}
			tables = append(tables, TomlArrayTable{Start: pos, End: last, Fields: parseScalarFields(masked[next:end]).Fields})
		}
		pos = end
	}
	return tables, true
}
