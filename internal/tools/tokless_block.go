package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/util"
)

// InstructionPath returns the path to the agent's instructions/markdown file.
func InstructionPath(agent string) string {
	return instructionPath(agent)
}

func instructionPath(agent string) string {
	switch agent {
	case "claude":
		return util.ClaudeCodePaths().Instructions
	case "opencode":
		return util.OpenCodePathsResolved().Instructions
	case "opencode2":
		return util.OpenCodePathsV2().Instructions
	case "codex":
		return util.CodexPathsResolved().Instructions
	case "antigravity":
		return util.AntigravityPathsResolved().Instructions
	case "copilot":
		return util.CopilotPathsResolved().Instructions
	case "droid":
		return filepath.Join(util.Home(), ".factory", "AGENTS.md")
	case "pi":
		return filepath.Join(agents.PiAgentDirResolved(), "AGENTS.md")
	case "omp":
		return filepath.Join(agents.OmpAgentDirResolved(), "AGENTS.md")
	case "grok":
		return agents.GrokInstructionsFile()
	case "cline":
		return agents.ClineInstructionsPath()
	case "kimi":
		return util.KimiPathsResolved().Instructions
	case "zcode":
		return util.ZcodePathsResolved().Instructions
	case "dsh":
		return agents.DshInstructionsFile()
	case "amp":
		return util.AmpPathsResolved().Instructions
	}
	return ""
}

var legacyFences = [][2]string{
	{"<!-- caveman-begin -->", "<!-- caveman-end -->"},
	{"<!-- CODEGRAPH_START -->", "<!-- CODEGRAPH_END -->"},
	{"<!-- CONTEXT-MODE_START -->", "<!-- CONTEXT-MODE_END -->"},
	{"<!-- tokless:owners=", ""},
}

var instructionConflict = struct {
	autoAppend bool
	appendAll  bool
	skipped    map[string]bool
}{skipped: map[string]bool{}}

func ConfigureInstructionConflicts(autoAppend bool) {
	instructionConflict.autoAppend = autoAppend
	instructionConflict.appendAll = false
	instructionConflict.skipped = map[string]bool{}
}

func stripLegacy(raw string) string {
	for _, f := range legacyFences {
		if f[1] == "" {
			for {
				i := strings.Index(raw, f[0])
				if i < 0 {
					break
				}
				j := strings.Index(raw[i:], " -->")
				if j < 0 {
					raw = raw[:i]
					break
				}
				j += i + len(" -->")
				for j < len(raw) && raw[j] == '\n' {
					j++
				}
				raw = raw[:i] + raw[j:]
			}
			continue
		}
		for {
			i := strings.Index(raw, f[0])
			if i < 0 {
				break
			}
			j := strings.Index(raw[i:], f[1])
			if j < 0 {
				break
			}
			j = i + j + len(f[1])
			if i > 0 && raw[i-1] == '\n' {
				i--
			}
			for j < len(raw) && raw[j] == '\n' {
				j++
			}
			raw = raw[:i] + raw[j:]
		}
	}
	// Heading-only legacy sections (e.g. "## Process Noise") are not stripped:
	// the heading alone does not prove tokless wrote the section.
	return raw
}

// fileParts splits raw into head, managed sections, and tail. User content
// after (or between) managed sections is preserved as tail: a managed block
// ends at the first heading tokless does not own, or where the exact managed
// text ends. Legacy/generic headings are only claimed when the section body
// exactly matches the current managed text, so a user's own "## Style"
// section is never adopted and regenerated away.
func fileParts(raw string) (head []string, blocks []managedSection, tail []string) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r", ""), "\n")
	claimed := claimedHeadings(lines)
	if len(claimed) == 0 {
		return lines, nil, nil
	}
	first := len(lines)
	for i := range claimed {
		if i < first {
			first = i
		}
	}
	head = append([]string(nil), lines[:first]...)
	seenManaged := false
	for i := first; i < len(lines); {
		if owner, ok := claimed[i]; ok {
			seenManaged = true
			end := i + 1
			for end < len(lines) {
				if _, isClaimed := claimed[end]; isClaimed {
					break
				}
				if isHeading(lines[end]) {
					break
				}
				end++
			}
			blockLines := lines[i:end]
			// Plain user text appended after the exact managed text, current
			// or from a released version, is tail, not part of the block.
			for _, text := range util.ManagedSectionTexts(owner) {
				exact := sectionLines(text, lines[i])
				if len(exact) > 0 && len(blockLines) > len(exact) &&
					trimLineEnds(strings.Join(blockLines[:len(exact)], "\n")) == trimLineEnds(strings.Join(exact, "\n")) &&
					strings.TrimSpace(strings.Join(blockLines[len(exact):], "\n")) != "" {
					tail = append(tail, blockLines[len(exact):]...)
					blockLines = blockLines[:len(exact)]
					break
				}
			}
			blocks = append(blocks, managedSection{owner: owner, lines: append([]string(nil), blockLines...)})
			i = end
			continue
		}
		if seenManaged {
			tail = append(tail, lines[i])
		}
		i++
	}
	return
}

type managedSection struct {
	owner string
	lines []string
}

// claimedHeadings maps line index to owner for headings tokless may claim.
func claimedHeadings(lines []string) map[int]string {
	claimed := map[int]string{}
	for i, line := range lines {
		owner, canonical := headingOwner(line)
		if owner == "" {
			continue
		}
		if canonical && owner != "principles" {
			claimed[i] = owner
			continue
		}
		// Legacy and generic headings: claim only on exact managed-text match.
		if sectionMatchesAt(lines, i, owner) {
			claimed[i] = owner
		}
	}
	// "## Principles" right before a claimed tool section is tokless's even
	// when its text is from an older version; a user's own Principles section
	// is never directly followed by a tool section.
	for i, line := range lines {
		if _, ok := claimed[i]; ok || line != util.SectionsByOwner["principles"] {
			continue
		}
		end := i + 1
		for end < len(lines) && !isHeading(lines[end]) {
			end++
		}
		if o, ok := claimed[end]; ok && o != "principles" {
			claimed[i] = "principles"
		}
	}
	return claimed
}

// headingOwner returns the owner for a marker line and whether it is the
// current canonical marker (vs a legacy alias).
func headingOwner(line string) (string, bool) {
	line = strings.TrimRight(line, " \t\r")
	for _, o := range util.ToklessOwners {
		if line == util.SectionsByOwner[o] {
			return o, true
		}
		for _, marker := range util.SectionMarkers(o) {
			if line == marker {
				return o, false
			}
		}
	}
	return "", false
}

// exactSectionLines renders owner's section with the given heading line.
func exactSectionLines(owner, heading string) []string {
	return sectionLines(util.ManagedSectionText(owner), heading)
}

// sectionLines splits a section text and swaps in the given heading line.
func sectionLines(text, heading string) []string {
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	lines[0] = heading
	return lines
}

func sectionMatchesAt(lines []string, start int, owner string) bool {
	exact := exactSectionLines(owner, lines[start])
	if len(exact) == 0 || start+len(exact) > len(lines) {
		return false
	}
	for j, want := range exact {
		if strings.TrimRight(lines[start+j], " \t\r") != strings.TrimRight(want, " \t\r") {
			return false
		}
	}
	return true
}

func isHeading(line string) bool {
	return strings.HasPrefix(line, "# ") || strings.HasPrefix(line, "## ")
}

// ownerOf returns owner id for a known heading.
func ownerOf(line string) string {
	owner, _ := headingOwner(line)
	return owner
}

// WriteOwner wires owner into the agent's unified body. Idempotent.
func WriteOwner(agent, owner string) bool {
	path := instructionPath(agent)
	if path == "" {
		return false
	}
	_ = util.EnsureDir(filepath.Dir(path))
	cur, _ := util.ReadFileSafe(path)
	return writeOwnerInPath(path, cur, owner)
}

// RemoveOwner removes owner's section; removes file when empty.
func RemoveOwner(agent, owner string) {
	_ = RemoveOwnerSafe(agent, owner)
}

func RemoveOwnerSafe(agent, owner string) error {
	path := instructionPath(agent)
	if path == "" {
		return fmt.Errorf("no instruction path for agent %s", agent)
	}
	cur, ok := util.ReadFileSafe(path)
	if !ok {
		return nil
	}
	return removeOwnerInPath(path, cur, owner)
}

// HasOwner reports whether owner appears in the managed body.
func HasOwner(agent, owner string) bool {
	path := instructionPath(agent)
	if path == "" {
		return false
	}
	raw, ok := util.ReadFileSafe(path)
	if !ok {
		return false
	}
	return hasOwnerInRaw(raw, owner)
}

func writeOwnerInPath(path, cur, owner string) bool {
	write := func(content string) error {
		if strings.Contains(cur, "\r\n") {
			content = strings.ReplaceAll(content, "\n", "\r\n")
		}
		if agentPathIsCopilotProject(path) {
			return agents.WriteCopilotProjectFile(path, content)
		}
		return util.WriteFile(path, content)
	}
	cleaned := stripLegacy(cur)
	head, blocks, tail := fileParts(cleaned)
	head = stripIndexPreamble(head)
	owners := ownersFromBlocks(blocks)
	if len(owners) == 0 && strings.TrimSpace(cleaned) != "" {
		switch instructionConflictChoice(path) {
		case "skip":
			return false
		case "overwrite":
			cleaned = ""
			head, blocks, tail = fileParts(cleaned)
			owners = ownersFromBlocks(blocks)
		}
	}
	if containsOwner(owners, owner) {
		sortOwnersByRegistry(owners)
		want := strings.TrimRight(util.ToklessAgentBody(owners), "\n")
		next := joinFile(head, want, tail)
		if trimLineEnds(next) == trimLineEnds(cur) {
			return false
		}
		return write(next) == nil
	}
	owners = append(owners, owner)
	sortOwnersByRegistry(owners)
	body := strings.TrimRight(util.ToklessAgentBody(owners), "\n")
	return write(joinFile(head, body, tail)) == nil
}

func instructionConflictChoice(path string) string {
	if instructionConflict.skipped[path] {
		return "skip"
	}
	if instructionConflict.autoAppend || instructionConflict.appendAll || !util.IsInteractive() || !util.StdoutIsTTY() || os.Getenv("TOKLESS_TEST") == "1" {
		return "append"
	}
	fmt.Fprintln(os.Stdout)
	fmt.Fprintln(os.Stdout, "  "+util.C.Yellow(util.Sym.Warn)+" "+path+" already has content.")
	switch util.SelectOne("Handle existing instructions", []util.SelectOption{
		{Value: "overwrite", Label: "Overwrite", Hint: "recommended", Selected: true},
		{Value: "append", Label: "Append"},
	}) {
	case "overwrite":
		return "overwrite"
	}
	return "append"
}

// joinManagedBlocks reconstructs the rendered text of existing managed blocks.
func joinManagedBlocks(blocks []managedSection) string {
	var b strings.Builder
	for i, blk := range blocks {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(strings.Join(blk.lines, "\n"))
	}
	return b.String()
}

func sortOwnersByRegistry(owners []string) {
	order := make(map[string]int, len(util.ToklessOwners))
	for i, o := range util.ToklessOwners {
		order[o] = i
	}
	sort.Slice(owners, func(i, j int) bool {
		return order[owners[i]] < order[owners[j]]
	})
}

func removeOwnerInPath(path, cur, owner string) error {
	write := func(content string) error {
		if strings.Contains(cur, "\r\n") {
			content = strings.ReplaceAll(content, "\n", "\r\n")
		}
		if agentPathIsCopilotProject(path) {
			return agents.WriteCopilotProjectFile(path, content)
		}
		return util.WriteFile(path, content)
	}
	cleaned := stripLegacy(cur)
	head, blocks, tail := fileParts(cleaned)
	head = stripIndexPreamble(head)
	owners := ownersFromBlocks(blocks)
	if owner == "principles" && len(owners) == 0 {
		// Only the exact tokless text is ours; the heading is common in user files.
		joined := joinManagedBlocks(blocks)
		body := util.ToklessAgentBody([]string{owner})
		if joined == body {
			// Exact section; any user text is already in tail.
		} else if rest, ours := strings.CutPrefix(joined, body+"\n"); ours {
			tail = append(strings.Split(rest, "\n"), tail...)
		} else {
			return nil
		}
	} else if !containsOwner(owners, owner) {
		return nil
	}
	kept := make([]string, 0, len(owners))
	for _, o := range owners {
		if o != owner {
			kept = append(kept, o)
		}
	}
	sortOwnersByRegistry(kept)
	if len(kept) == 0 {
		trimmed := stripIndexPreamble(head)
		s := joinFile(trimmed, "", tail)
		if strings.TrimSpace(s) == "" {
			if agentPathIsCopilotProject(path) {
				return agents.ClearCopilotProjectFile(path)
			}
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
			return nil
		}
		return write(strings.TrimRight(s, "\n") + "\n")
	}
	body := strings.TrimRight(util.ToklessAgentBody(kept), "\n")
	return write(joinFile(head, body, tail))
}

func agentPathIsCopilotProject(path string) bool {
	root, err := filepath.Abs(agents.IdeProjectRoot())
	if err != nil {
		return false
	}
	clean := filepath.Clean(path)
	return filepath.HasPrefix(clean, root+string(os.PathSeparator))
}

// stripIndexPreamble drops the exact managed overview suffix when the last
// owner is removed. User text is never matched by keywords.
func stripIndexPreamble(head []string) []string {
	end := len(head)
	for end > 0 && strings.TrimSpace(head[end-1]) == "" {
		end--
	}
	trimmed := head[:end]
	for _, preamble := range util.ManagedIndexPreambles() {
		lines := strings.Split(strings.ReplaceAll(preamble, "\r", ""), "\n")
		for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
			lines = lines[:len(lines)-1]
		}
		if len(lines) == 0 || len(trimmed) < len(lines) {
			continue
		}
		start := len(trimmed) - len(lines)
		match := true
		for i, want := range lines {
			if strings.TrimRight(trimmed[start+i], " \t\r") != strings.TrimRight(want, " \t\r") {
				match = false
				break
			}
		}
		if match {
			return trimmed[:start]
		}
	}
	return head
}

func writeOwnerAtPath(path, owner string) {
	cur, _ := util.ReadFileSafe(path)
	writeOwnerInPath(path, cur, owner)
}

func hasOwnerAtPath(path, owner string) bool {
	raw, ok := util.ReadFileSafe(path)
	if !ok {
		return false
	}
	return hasOwnerInRaw(raw, owner)
}

func removeOwnerAtPath(path, owner string) {
	cur, ok := util.ReadFileSafe(path)
	if !ok {
		return
	}
	_ = removeOwnerInPath(path, cur, owner)
}

func hasOwnerInRaw(raw, owner string) bool {
	cleaned := stripLegacy(raw)
	_, blocks, _ := fileParts(cleaned)
	var owned []managedSection
	for _, b := range blocks {
		if b.owner == owner {
			owned = append(owned, b)
		}
	}
	// tokless writes one block per owner; a second block is tampering.
	if len(owned) != 1 {
		return false
	}
	got := trimLineEnds(strings.Join(owned[0].lines, "\n"))
	// Any text tokless shipped in a release is healthy: an older install is
	// refreshed by update, not reported broken. Legacy headings verify only
	// when the body is exactly a managed text; a user section that merely
	// shares a generic heading (e.g. "## Style") must not report healthy.
	for _, text := range util.ManagedSectionTexts(owner) {
		// Swap in the block's own heading so canonical and legacy headings both match.
		if got == trimLineEnds(strings.Join(sectionLines(text, owned[0].lines[0]), "\n")) {
			return true
		}
	}
	return false
}

// trimLineEnds drops trailing spaces, tabs and CRs from each line, so an
// editor that strips whitespace does not change what tokless matches.
func trimLineEnds(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t\r")
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}

// HasOwnerSection reports whether a managed section for owner is present,
// whatever body version it carries. fileParts claims tokless's canonical
// headings unconditionally and legacy/generic headings only on an exact
// managed-text match, so a present block is a section tokless wrote -
// possibly with a stale body from an older release, which is exactly what
// resync refreshes. HasOwner is the stricter health check: it additionally
// requires an intact released managed text (tampered, truncated or duplicated
// blocks fail). Presence gates resync and unwire
// (the WiredAnyFor manifests); it never reports health on its own.
func HasOwnerSection(agent, owner string) bool {
	path := instructionPath(agent)
	if path == "" {
		return false
	}
	return hasOwnerSectionAtPath(path, owner)
}

func hasOwnerSectionAtPath(path, owner string) bool {
	raw, ok := util.ReadFileSafe(path)
	if !ok {
		return false
	}
	return hasOwnerSectionInRaw(raw, owner)
}

func hasOwnerSectionInRaw(raw, owner string) bool {
	cleaned := stripLegacy(raw)
	_, blocks, _ := fileParts(cleaned)
	for _, b := range blocks {
		if b.owner == owner {
			return true
		}
	}
	return false
}

func ownersFromBlocks(blocks []managedSection) []string {
	var out []string
	for _, b := range blocks {
		if b.owner == "principles" || containsOwner(out, b.owner) {
			continue
		}
		out = append(out, b.owner)
	}
	return out
}

func containsOwner(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

// joinFile renders head + body + tail into a single markdown file with a
// single blank line between each region.
func joinFile(head []string, body string, tail []string) string {
	headStr := strings.TrimRight(strings.Join(head, "\n"), "\n")
	tailStr := strings.TrimLeft(strings.Join(tail, "\n"), "\n")
	switch {
	case headStr == "" && body == "" && tailStr == "":
		return ""
	case body == "":
		return joinEmpty(headStr, tailStr)
	case headStr == "" && tailStr == "":
		return body + "\n"
	case headStr == "":
		return body + "\n\n" + tailStr
	case tailStr == "":
		return headStr + "\n\n" + body + "\n"
	default:
		return headStr + "\n\n" + body + "\n\n" + tailStr
	}
}

func joinEmpty(head, tail string) string {
	switch {
	case head == "" && tail == "":
		return ""
	case head == "":
		return tail
	case tail == "":
		return head
	default:
		return head + "\n\n" + tail
	}
}
