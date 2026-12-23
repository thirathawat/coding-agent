package skill

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thirathawat/coding-agent/internal/tool"
)

// load returns the skills of a project with the given SKILL.md files, by the name of the directory.
func load(t *testing.T, files map[string]string) (Skills, error) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, ".claude", "skills", name, "SKILL.md")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	project, err := tool.OpenProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	return Load(project)
}

func mustLoad(t *testing.T, files map[string]string) Skills {
	t.Helper()
	skills, err := load(t, files)
	if err != nil {
		t.Fatal(err)
	}
	return skills
}

const commitSkill = "---\nname: commit\ndescription: >\n  Write a\n  commit\n---\nCommit $ARGUMENTS.\n"

func TestLoad(t *testing.T) {
	skills := mustLoad(t, map[string]string{
		"commit":  commitSkill,
		"windows": "---\r\ndescription: Old\r\n---\r\nOne\r\n---\r\nTwo\r\n",
		"deploy":  "---\ndescription: Deploy\ndisable-model-invocation: true\n---\nDeploy.",
	})
	if got, want := skills.Catalog(), "- commit: Write a commit\n- windows: Old\n"; got != want {
		t.Errorf("Catalog() = %q, want %q", got, want)
	}
	got, want := skills.Expand("/windows"), "One\n---\nTwo"
	if !strings.HasSuffix(got, "\n\n"+want) || !strings.Contains(got, ".claude/skills/windows") {
		t.Errorf("Expand() = %q, want the directory and %q", got, want)
	}
}

// Finder and people put other files next to the skills.
func TestLoadSkipsOtherFiles(t *testing.T) {
	dir := t.TempDir()
	skills := filepath.Join(dir, ".claude", "skills")
	if err := os.MkdirAll(filepath.Join(skills, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skills, ".DS_Store"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	project, err := tool.OpenProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded, err := Load(project); err != nil || len(loaded) != 0 {
		t.Errorf("Load() = %+v, %v, want no skills", loaded, err)
	}
}

func TestLoadLeavesOutLinksToOutside(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "SKILL.md"), []byte(commitSkill), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{".claude/skills", ".claude/skills/commit", ".claude/skills/commit/SKILL.md"} {
		t.Run(link, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, link)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			target := outside
			if filepath.Base(link) == "SKILL.md" {
				target = filepath.Join(outside, "SKILL.md")
			}
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
			project, err := tool.OpenProject(dir)
			if err != nil {
				t.Fatal(err)
			}
			skills, err := Load(project)
			if err == nil || !strings.Contains(err.Error(), "outside the project") || len(skills) != 0 {
				t.Errorf("Load() = %+v, %v, want no skills and an error about the link", skills, err)
			}
		})
	}
}

func TestLoadWithoutSkills(t *testing.T) {
	if skills := mustLoad(t, nil); len(skills) != 0 {
		t.Errorf("Load() = %+v, want no skills", skills)
	}
}

func TestLoadLeavesOutBrokenSkills(t *testing.T) {
	skills, err := load(t, map[string]string{
		"commit":         commitSkill,
		"no-fields":      "Just text",
		"no-end":         "---\ndescription: x\n",
		"invalid":        "---\ndescription: [\n---\n",
		"no-description": "---\nname: x\n---\nText",
	})
	if err == nil {
		t.Fatal("Load() returns no error")
	}
	for _, name := range []string{"no-fields", "no-end", "invalid", "no-description"} {
		if !strings.Contains(err.Error(), filepath.Join(name, "SKILL.md")) {
			t.Errorf("Load() error = %v, want it to name %s", err, name)
		}
	}
	if len(skills) != 1 || skills[0].Name != "commit" {
		t.Errorf("Load() = %+v, want only the skill commit", skills)
	}
}

func TestExpand(t *testing.T) {
	skills := mustLoad(t, map[string]string{
		"all":   "---\ndescription: x\n---\n<$ARGUMENTS>",
		"words": "---\ndescription: x\n---\n<$0|$1|$ARGUMENTS[1]|$7|$HOME>",
		"plain": "---\ndescription: x\n---\nPlain",
	})
	tests := []struct{ prompt, want string }{
		{"/all fix  the $0 bug", "<fix  the $0 bug>"},
		{"/all", "<>"},
		{"/all\nline", "<line>"},
		{"/words a b", "<a|b|b||$HOME>"},
		{"/plain", "Plain"},
		{"/plain a b", "Plain\n\nArguments: a b"},
	}
	for _, test := range tests {
		if got := skills.Expand(test.prompt); !strings.HasSuffix(got, "\n\n"+test.want) {
			t.Errorf("Expand(%q) = %q, want it to end with %q", test.prompt, got, test.want)
		}
	}
	for _, prompt := range []string{"", "all", "/", "/etc/hosts is wrong", "/other", "use /all"} {
		if got := skills.Expand(prompt); got != prompt {
			t.Errorf("Expand(%q) = %q, want no change", prompt, got)
		}
	}
}

func TestTool(t *testing.T) {
	skills := mustLoad(t, map[string]string{
		"commit": commitSkill,
		"deploy": "---\ndescription: Deploy\ndisable-model-invocation: true\n---\nDeploy.",
	})
	action, err := skills.Tool().Plan(json.RawMessage(`{"name":"commit","arguments":"the fix"}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := "Use the skill commit"; action.Summary != want || action.Permission != nil {
		t.Errorf("action = %+v, want the summary %q and no permission", action, want)
	}
	if got, err := action.Run(t.Context()); err != nil || !strings.HasSuffix(got, "\n\nCommit the fix.") {
		t.Errorf("Run() = %q, %v, want the instructions", got, err)
	}
	for _, name := range []string{"other", "deploy"} {
		if _, err := skills.Tool().Plan(json.RawMessage(`{"name":"` + name + `"}`)); err == nil {
			t.Errorf("Plan() accepts the skill %s", name)
		}
	}
}
