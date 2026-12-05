package skills

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/duinch-ai/agent-runtime/pkg/types"
)

var stagedSkillsMap = map[types.AgentRuntimeID]string{
	types.RuntimeClaudeCode:  filepath.Join("claude-plugin", "skills"),
	types.RuntimeCodex:       "codex-skills",
	types.RuntimeOpenCode:    "opencode-skills",
	types.RuntimeAntigravity: "skills",
}

func StagedSkillsRoot(runtime types.AgentRuntimeID, privateDir string) string {
	if sub, ok := stagedSkillsMap[runtime]; ok {
		return filepath.Join(privateDir, sub)
	}
	return filepath.Join(privateDir, "skills")
}

func StageSkills(directories []string, target string) ([]string, error) {
	if err := os.MkdirAll(target, 0o700); err != nil {
		return nil, err
	}
	var staged []string
	seen := make(map[string]bool)
	for _, dir := range directories {
		name := filepath.Base(dir)
		if name == "" || name == "." || name == "/" || seen[name] {
			continue
		}
		info, err := os.Lstat(filepath.Join(dir, "SKILL.md"))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		seen[name] = true
		realDir, err := filepath.EvalSymlinks(dir)
		if err != nil {
			continue
		}
		if err := copyDirNoSymlinks(realDir, filepath.Join(target, name)); err != nil {
			return staged, err
		}
		staged = append(staged, name)
	}
	return staged, nil
}

func copyDirNoSymlinks(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return copyFile(p, target)
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func SkillFolders(root string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, filepath.Join(root, e.Name()))
		}
	}
	return out
}

type MentionRange struct {
	Start int
	End   int
	Name  string
}

var skillTokenRe = regexp.MustCompile(`\$([a-zA-Z0-9][a-zA-Z0-9._-]*)`)

func SkillMentionRanges(text string, available []string) []MentionRange {
	avail := make(map[string]bool, len(available))
	for _, n := range available {
		avail[n] = true
	}
	var out []MentionRange
	for _, loc := range skillTokenRe.FindAllStringSubmatchIndex(text, -1) {
		start, end := loc[0], loc[1]
		if start > 0 && !isSpaceByte(text[start-1]) {
			continue
		}
		name := text[loc[2]:loc[3]]
		// Trim trailing dot if followed by end or whitespace.
		if strings.HasSuffix(name, ".") && (end == len(text) || isSpaceByte(text[end])) {
			name = strings.TrimSuffix(name, ".")
			end--
		}
		if end < len(text) && !isMentionTerminator(text[end]) {
			continue
		}
		if avail[name] {
			out = append(out, MentionRange{Start: start, End: end, Name: name})
		}
	}
	return out
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func isMentionTerminator(b byte) bool {
	return isSpaceByte(b) || strings.ContainsRune(",!?;:)]}", rune(b))
}

func InvokedSkills(text string, available []string) []string {
	var out []string
	for _, r := range SkillMentionRanges(text, available) {
		if !slices.Contains(out, r.Name) {
			out = append(out, r.Name)
		}
	}
	return out
}

func SkillInstruction(names []string) string {
	return "Load and follow these Skills before you answer: " + strings.Join(names, ", ") + "."
}

var mentionableRe = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9._-]*[a-zA-Z0-9_-])?$`)

type projectSkillRoots struct {
	skills   []string
	commands []string
}

var projectSkillMap = map[types.AgentRuntimeID]projectSkillRoots{
	types.RuntimeClaudeCode:  {skills: []string{".claude/skills"}, commands: []string{".claude/commands"}},
	types.RuntimeCodex:       {skills: []string{".agents/skills", ".codex/skills"}},
	types.RuntimeOpenCode:    {skills: []string{".opencode/skills", ".opencode/skill", ".claude/skills", ".agents/skills"}},
	types.RuntimeAntigravity: {skills: []string{".gemini/skills", ".agents/skills"}},
}

func LoadProjectSkills(runtime types.AgentRuntimeID, workspacePath string) []types.ProjectSkill {
	roots, ok := projectSkillMap[runtime]
	if !ok {
		return nil
	}
	var found []types.ProjectSkill
	seen := make(map[string]bool)
	for _, r := range roots.skills {
		dir := filepath.Join(workspacePath, r)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
				if sk, ok := readSkillFile(filepath.Join(dir, e.Name(), "SKILL.md"), e.Name(), false); ok && !seen[sk.Name] {
					seen[sk.Name] = true
					found = append(found, sk)
				}
			}
		}
	}
	for _, r := range roots.commands {
		dir := filepath.Join(workspacePath, r)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
				fallback := strings.TrimSuffix(e.Name(), ".md")
				if sk, ok := readSkillFile(filepath.Join(dir, e.Name()), fallback, true); ok && !seen[sk.Name] {
					seen[sk.Name] = true
					found = append(found, sk)
				}
			}
		}
	}
	return found
}

func readSkillFile(file, fallbackName string, isCommand bool) (types.ProjectSkill, bool) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return types.ProjectSkill{}, false
	}
	fm, body := parseSimpleFrontmatter(string(raw))
	name := fallbackName
	if !isCommand && fm["name"] != "" {
		name = strings.TrimSpace(fm["name"])
	}
	if !mentionableRe.MatchString(name) || strings.EqualFold(fm["user-invocable"], "false") {
		return types.ProjectSkill{}, false
	}
	desc := strings.TrimSpace(fm["description"])
	if desc == "" && isCommand {
		for _, line := range strings.Split(body, "\n") {
			if t := strings.TrimSpace(line); t != "" {
				desc = t
				break
			}
		}
	}
	return types.ProjectSkill{
		Name:        name,
		Description: desc,
		File:        file,
		UserOnly:    strings.EqualFold(fm["disable-model-invocation"], "true"),
	}, true
}

func parseSimpleFrontmatter(content string) (map[string]string, string) {
	fm := make(map[string]string)
	if !strings.HasPrefix(content, "---\n") && !strings.HasPrefix(content, "---\r\n") {
		return fm, content
	}
	rest := content[4:]
	if strings.HasPrefix(content, "---\r\n") {
		rest = content[5:]
	}
	idx := strings.Index(rest, "\n---")
	if idx < 0 {
		return fm, content
	}
	header := rest[:idx]
	body := rest[idx+4:]
	for _, line := range strings.Split(header, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		v = strings.Trim(v, `"'`)
		fm[strings.TrimSpace(k)] = v
	}
	return fm, body
}
