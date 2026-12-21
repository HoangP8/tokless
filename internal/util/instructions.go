package util

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ToklessOwners is render order: meta rules first, then tools.
var ToklessOwners = []string{
	"principles",
	"caveman",
	"ponytail",
	"codegraph",
	"context-mode",
	"projectmem",
}

// SectionsByOwner maps each owner to its heading marker.
var SectionsByOwner = map[string]string{
	"principles":   "## Principles",
	"caveman":      "## Response Style (caveman)",
	"ponytail":     "## Build Discipline (ponytail)",
	"codegraph":    "## Code Index (codegraph)",
	"context-mode": "## Context Tools (context-mode)",
	"projectmem":   "## Project Memory (projectmem)",
}

// CursorProjectRuleSpec describes one checked-in Cursor project rule.
type CursorProjectRuleSpec struct {
	Filename    string
	Description string
	Owner       string
}

var cursorProjectRuleSpecs = []CursorProjectRuleSpec{
	{Filename: "principles.mdc", Description: "This rule guides software work toward simple, correct, and purposeful solutions.", Owner: "principles"},
	{Filename: "response-style.mdc", Description: "This rule provides standards for concise, direct, and technically accurate communication.", Owner: "caveman"},
	{Filename: "build-discipline.mdc", Description: "This rule guides simple, focused implementations that reuse existing solutions and avoid unnecessary work.", Owner: "ponytail"},
	{Filename: "code-index.mdc", Description: "This rule guides codebase exploration through relevant symbols, flows, dependencies, and affected areas.", Owner: "codegraph"},
	{Filename: "context-tools.mdc", Description: "This rule guides efficient context collection, analysis, and retrieval while keeping raw data focused.", Owner: "context-mode"},
	{Filename: "project-memory.mdc", Description: "This rule guides recording project events and decisions in projectmem.", Owner: "projectmem"},
}

// CursorProjectRuleSpecs returns the Cursor project rule specifications.
func CursorProjectRuleSpecs() []CursorProjectRuleSpec {
	return append([]CursorProjectRuleSpec(nil), cursorProjectRuleSpecs...)
}

// CursorProjectRuleContent renders one Cursor project rule from embedded instructions.
func CursorProjectRuleContent(spec CursorProjectRuleSpec) string {
	return "---\ndescription: " + spec.Description + "\nalwaysApply: true\n---\n" + instructionSection(spec.Owner) + "\n"
}

// CursorProjectRuleContents returns every rendering of a rule tokless may
// have written: the current one, then one per distinct historical section
// text for the owner (see ManagedSectionTexts). Stale renderings stay
// recognisable, so they can be updated on install and removed on deselect
// instead of becoming immortal; anything else in the file is user content.
func CursorProjectRuleContents(spec CursorProjectRuleSpec) []string {
	out := []string{CursorProjectRuleContent(spec)}
	for _, section := range ManagedSectionTexts(spec.Owner) {
		content := "---\ndescription: " + spec.Description + "\nalwaysApply: true\n---\n" + section + "\n"
		if !slices.Contains(out, content) {
			out = append(out, content)
		}
	}
	return out
}

// InstallCursorProjectRules installs Cursor rules in workspace, never overwriting
// existing files.
// A non-nil add marks an additive run: its tools count as selected and no existing rule is removed.
func InstallCursorProjectRules(workspace string, dryRun bool, add []string) (bool, error) {
	if workspace == "" {
		return false, fmt.Errorf("Cursor project rules require non-empty workspace")
	}
	info, err := os.Stat(workspace)
	if err != nil {
		return false, fmt.Errorf("stat Cursor workspace: %w", err)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("Cursor workspace is not a directory: %s", workspace)
	}
	if dryRun {
		return true, nil
	}
	rulesDir := filepath.Join(workspace, ".cursor", "rules")
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		return false, fmt.Errorf("create Cursor rules directory: %w", err)
	}
	selected := IsToolSelected
	if add != nil && LoadSelection() == nil {
		// A missing selection counts every tool as selected; an additive run writes only its own rules.
		selected = func(string) bool { return false }
	}
	for _, spec := range cursorProjectRuleSpecs {
		path := filepath.Join(rulesDir, spec.Filename)
		known := CursorProjectRuleContents(spec)
		if !selected(spec.Owner) && !slices.Contains(add, spec.Owner) {
			if add != nil {
				continue
			}
			if current, err := os.ReadFile(path); err == nil && slices.Contains(known, string(current)) {
				if err := os.Remove(path); err != nil {
					return false, fmt.Errorf("remove Cursor rule %s: %w", spec.Filename, err)
				}
			}
			continue
		}
		// Symlinks, dangling included: never write through one.
		if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if current, err := os.ReadFile(path); err == nil {
			if string(current) == known[0] || !slices.Contains(known, string(current)) {
				// Current rendering, or a file tokless did not write: keep.
				continue
			}
			// A rendering from an older release: update it in place.
			if err := os.WriteFile(path, []byte(known[0]), 0o644); err != nil {
				return false, fmt.Errorf("update Cursor rule %s: %w", spec.Filename, err)
			}
			continue
		} else if _, statErr := os.Stat(path); statErr == nil {
			// Exists but unreadable: never overwrite.
			continue
		}
		if err := createCursorRuleFile(path, CursorProjectRuleContent(spec)); err != nil {
			if os.IsExist(err) {
				// Appeared after the check above (or a symlink was
				// planted): never overwrite, never follow.
				continue
			}
			return false, fmt.Errorf("write Cursor rule %s: %w", spec.Filename, err)
		}
	}
	return true, nil
}

// createCursorRuleFile creates path with content, failing with an IsExist
// error if anything already sits at path. O_EXCL does not follow a symlink
// planted at path, dangling included. A write error removes the partial
// file; a crash mid-write does not, and later runs skip that rule.
func createCursorRuleFile(path, content string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

var legacySectionsByOwner = map[string][]string{
	"principles":   {"## 1. Principles", "## Principles (craft) →", "## Principles (craft)"},
	"caveman":      {"## 2. Response Style", "## Response Style", "## Style", "## Caveman Style", "## Caveman", "## Voice (caveman)", "## Response Style (caveman)"},
	"ponytail":     {"## 3. Build Discipline", "## Build Discipline", "## Build Less", "## Ponytail", "## Ponytail: Build Less", "## Reuse Ladder (ponytail)", "## Lazy Ladder (ponytail)", "## Build Discipline (ponytail)"},
	"codegraph":    {"## 4. Code Search", "## Codegraph", "## Codegraph — MUST USE FOR CODE", "## Code Index (codegraph)"},
	"context-mode": {"## 5. Context Control", "## Context Tools", "## Context Tools — MUST USE FOR DATA", "## Context Tools (context-mode)"},
}

func SectionPresent(body, owner string) bool {
	for _, marker := range SectionMarkers(owner) {
		if strings.Contains(body, marker) {
			return true
		}
	}
	return false
}

func SectionMarkers(owner string) []string {
	marker, ok := SectionsByOwner[owner]
	if !ok {
		return nil
	}
	markers := []string{marker}
	markers = append(markers, legacySectionsByOwner[owner]...)
	return markers
}

//go:embed agent_instructions.md
var agentInstructionsTemplate string

func instructionIndexSection() string {
	return instructionPreambleIn(agentInstructionsTemplate)
}

func instructionPreambleIn(template string) string {
	body := strings.TrimRight(strings.ReplaceAll(template, "\r\n", "\n"), "\n")
	idx := strings.Index(body, "\n## ")
	if idx < 0 {
		return body
	}
	return body[:idx]
}

// legacyV03IndexPreamble is the overview text shipped before the skills/tools split.
const legacyV03IndexPreamble = `# Agent Instructions

Apply on every coding task:

- **Principles** — think, simplify, edit surgically, verify.
- **Response Style (caveman)** — terse prose, full technical accuracy.
- **Build Discipline (ponytail)** — reuse first, write only what must exist.
- **Code Index (codegraph)** — one call for structure, flows, dependencies.
- **Context Tools (context-mode)** — keep raw bytes out, derive answers in-sandbox.`

// ManagedIndexPreambles returns every exact overview preamble tokless has written.
func ManagedIndexPreambles() []string {
	out := []string{instructionIndexSection()}
	entries, _ := instructionsHistory.ReadDir("instructions_history")
	for _, e := range entries {
		raw, _ := instructionsHistory.ReadFile("instructions_history/" + e.Name())
		if s := instructionPreambleIn(string(raw)); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if !slices.Contains(out, legacyV03IndexPreamble) {
		out = append(out, legacyV03IndexPreamble)
	}
	return out
}

// ManagedSectionText returns the exact rendered section for an owner.
func ManagedSectionText(owner string) string {
	return instructionSection(owner)
}

// instructionsHistory holds each distinct agent_instructions.md a release shipped.
//
//go:embed instructions_history/*.md
var instructionsHistory embed.FS

// ManagedSectionTexts returns the current section text for owner, then every
// distinct text a released version wrote, so older blocks still match exactly.
func ManagedSectionTexts(owner string) []string {
	out := []string{instructionSection(owner)}
	entries, _ := instructionsHistory.ReadDir("instructions_history")
	for _, e := range entries {
		raw, _ := instructionsHistory.ReadFile("instructions_history/" + e.Name())
		if s := sectionIn(string(raw), owner); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func instructionSection(owner string) string {
	return sectionIn(agentInstructionsTemplate, owner)
}

// sectionIn extracts owner's section from one agent_instructions.md text.
func sectionIn(template, owner string) string {
	marker := SectionsByOwner[owner]
	if marker == "" {
		return ""
	}
	body := strings.TrimRight(strings.ReplaceAll(template, "\r\n", "\n"), "\n")
	start := strings.Index(body, marker)
	if start < 0 {
		return ""
	}
	if start > 0 {
		start = strings.LastIndex(body[:start], "\n") + 1
	}
	rest := body[start:]
	if idx := strings.Index(rest[1:], "\n## "); idx >= 0 {
		return strings.TrimRight(rest[:idx+1], "\n")
	}
	return strings.TrimRight(rest, "\n")
}

func normalizedAgentInstructions() string {
	return strings.ReplaceAll(agentInstructionsTemplate, "\r\n", "\n")
}

// ToklessAgentBody renders the full markdown body for the given owners.
func ToklessAgentBody(owners []string) string {
	var b strings.Builder

	if len(owners) >= 2 {
		b.WriteString(instructionIndexSection())
		b.WriteString("\n")
	}
	if len(owners) > 0 {
		b.WriteString(instructionSection("principles"))
		b.WriteString("\n\n")
	}
	if hasOwner(owners, "caveman") {
		b.WriteString(instructionSection("caveman"))
		b.WriteString("\n\n")
	}
	if hasOwner(owners, "ponytail") {
		b.WriteString(instructionSection("ponytail"))
		b.WriteString("\n\n")
	}
	if hasOwner(owners, "codegraph") {
		b.WriteString(instructionSection("codegraph"))
		b.WriteString("\n\n")
	}
	if hasOwner(owners, "context-mode") {
		b.WriteString(instructionSection("context-mode"))
		b.WriteString("\n\n")
	}
	if hasOwner(owners, "projectmem") {
		b.WriteString(instructionSection("projectmem"))
		b.WriteString("\n\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// TokenizeBody infers active owners from section headings present in body.
func TokenizeBody(body string) []string {
	var out []string
	for _, owner := range ToklessOwners {
		if SectionPresent(body, owner) {
			out = append(out, owner)
		}
	}
	return out
}

func hasOwner(owners []string, want string) bool {
	for _, o := range owners {
		if o == want {
			return true
		}
	}
	return false
}
