package tool

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thirathawat/coding-agent/internal/agent"
)

// plan returns the action for a call of a tool.
func plan(t *testing.T, tool agent.Tool, input map[string]any) (agent.Action, error) {
	t.Helper()
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return tool.Plan(data)
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func TestEditFile(t *testing.T) {
	const before = "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\n"
	project, dir := newProject(t, map[string]string{"numbers": before})
	path := filepath.Join(dir, "numbers")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}

	action, err := plan(t, EditFile(project), map[string]any{"path": "numbers", "old_text": "ve\nsix", "new_text": "VE\n5.5\nsix"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "Edit numbers"; action.Summary != want {
		t.Errorf("summary = %q, want %q", action.Summary, want)
	}
	want := agent.Permission{
		Scope:   "change files in the project",
		Preview: "@@ line 2 @@\n two\n three\n four\n-five\n+fiVE\n+5.5\n six\n seven\n eight\n",
	}
	if action.Permission == nil || *action.Permission != want {
		t.Errorf("permission = %+v, want %+v", action.Permission, want)
	}
	if got := readFile(t, path); got != before {
		t.Errorf("content before Run() = %q, want no change", got)
	}

	if _, err := action.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, want := readFile(t, path), "one\ntwo\nthree\nfour\nfiVE\n5.5\nsix\nseven\neight\nnine\n"; got != want {
		t.Errorf("content = %q, want %q", got, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o755 {
		t.Errorf("mode = %o, want 755", got)
	}
}

func TestWriteFile(t *testing.T) {
	tests := []struct {
		name, path, content, wantPreview string
	}{
		{"new file", "a/b/new", "x\ny\n", "@@ line 1 @@\n+x\n+y\n"},
		{"new empty file", "a/empty", "", ""},
		{"replaced file", "old", "one\n2\nthree", "@@ line 1 @@\n one\n-two\n+2\n three\n\\ No newline at end of file\n"},
		{"newline at the end", "old", "one\ntwo\nthree\n", "@@ line 1 @@\n one\n two\n-three\n\\ No newline at end of file\n+three\n"},
		{"removed content", "old", "", "@@ line 1 @@\n-one\n-two\n-three\n\\ No newline at end of file\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			project, dir := newProject(t, map[string]string{"old": "one\ntwo\nthree"})
			action, err := plan(t, WriteFile(project), map[string]any{"path": test.path, "content": test.content})
			if err != nil {
				t.Fatal(err)
			}
			if want := "Write " + test.path; action.Summary != want {
				t.Errorf("summary = %q, want %q", action.Summary, want)
			}
			if action.Permission == nil || action.Permission.Preview != test.wantPreview {
				t.Errorf("permission = %+v, want the preview %q", action.Permission, test.wantPreview)
			}
			if _, err := action.Run(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, filepath.Join(dir, test.path)); got != test.content {
				t.Errorf("content = %q, want %q", got, test.content)
			}
		})
	}
}

func TestChangeFailures(t *testing.T) {
	project, _ := newProject(t, map[string]string{"text": "a\na\na\nb\n", "binary": "\x00", "dir/file": ""})
	edit := func(path, oldText, newText string) map[string]any {
		return map[string]any{"path": path, "old_text": oldText, "new_text": newText}
	}
	write := func(path, content string) map[string]any { return map[string]any{"path": path, "content": content} }

	tests := []struct {
		name      string
		tool      agent.Tool
		input     map[string]any
		wantError string
	}{
		{"missing text", EditFile(project), edit("text", "c", "d"), "doesn't have old_text"},
		{"repeated text", EditFile(project), edit("text", "a", "d"), "more than once"},
		{"overlapping text", EditFile(project), edit("text", "a\na\n", "d"), "more than once"},
		{"empty text", EditFile(project), edit("text", "", "d"), "old_text is empty"},
		{"same text", EditFile(project), edit("text", "b", "b"), "changes nothing"},
		{"missing file", EditFile(project), edit("nothing", "a", "b"), "no such file"},
		{"same content", WriteFile(project), write("text", "a\na\na\nb\n"), "changes nothing"},
		{"binary file", WriteFile(project), write("binary", "a"), "not a text file"},
		{"directory", WriteFile(project), write("dir", "a"), "not a regular file"},
		{"file as a directory", WriteFile(project), write("text/file", "a"), "not a directory"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := plan(t, test.tool, test.input); err == nil || !strings.Contains(err.Error(), test.wantError) {
				t.Errorf("Plan() error = %v, want one with %q", err, test.wantError)
			}
		})
	}
}

// Without permission, not even an error may say what a file outside the project has.
func TestChangeOutsideHidesContent(t *testing.T) {
	project, _ := newProject(t, nil)
	path := filepath.Join(t.TempDir(), "file")
	writeFile(t, path, "secret")
	tests := []struct {
		name      string
		tool      agent.Tool
		wantError string
	}{
		{"wrong text", EditFile(project), "doesn't have old_text"},
		{"same content", WriteFile(project), "changes nothing"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := map[string]any{"path": path, "old_text": "guess", "new_text": "", "content": "secret"}
			action, err := plan(t, test.tool, input)
			if err != nil || action.Permission == nil {
				t.Fatalf("Plan() = %+v, %v, want an action that needs permission", action, err)
			}
			if !strings.Contains(action.Permission.Preview, test.wantError) {
				t.Errorf("preview = %q, want the error with %q", action.Permission.Preview, test.wantError)
			}
			if _, err := action.Run(t.Context()); err == nil || !strings.Contains(err.Error(), test.wantError) {
				t.Errorf("Run() error = %v, want one with %q", err, test.wantError)
			}
		})
	}
}

// The user can change a file while the agent waits for permission.
func TestChangeKeepsNewerContent(t *testing.T) {
	project, dir := newProject(t, map[string]string{"text": "a\n"})
	for name, tool := range map[string]agent.Tool{"text": EditFile(project), "new": WriteFile(project)} {
		action, err := plan(t, tool, map[string]any{"path": name, "old_text": "a", "new_text": "b", "content": "b"})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		writeFile(t, path, "by the user\n")
		if _, err := action.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "changed in the meantime") {
			t.Errorf("Run() error for %s = %v, want one that says that the file changed", name, err)
		}
		if got := readFile(t, path); got != "by the user\n" {
			t.Errorf("content of %s = %q, want the user's", name, got)
		}
	}
}

func TestPermissionScopes(t *testing.T) {
	project, dir := newProject(t, map[string]string{"text": "a\n", ".git/config": "a\n", "sub/.GIT/hooks/x": "a\n"})
	outside := t.TempDir()
	outside, err := filepath.EvalSymlinks(outside)
	if err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outside, "file")
	writeFile(t, outsideFile, "a\n")
	symlink(t, outsideFile, filepath.Join(dir, "link"))

	const inProject = "change files in the project"
	tests := []struct {
		name  string
		tool  agent.Tool
		path  string
		scope string
	}{
		{"read in the project", ReadFile(project), "text", ""},
		{"read outside", ReadFile(project), outsideFile, "read files in " + outside},
		{"read through a link", ReadFile(project), "link", "read files in " + outside},
		{"edit in the project", EditFile(project), "text", inProject},
		{"write in the project", WriteFile(project), "new/file", inProject},
		{"edit outside", EditFile(project), outsideFile, "change " + outsideFile},
		{"write through a link", WriteFile(project), "link", "change " + outsideFile},
		// Git runs programs that these files name.
		{"Git configuration", EditFile(project), ".git/config", "change .git/config"},
		{"nested Git hook", WriteFile(project), "sub/.GIT/hooks/x", "change sub/.GIT/hooks/x"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := map[string]any{"path": test.path, "old_text": "a", "new_text": "b", "content": "b\n"}
			action, err := plan(t, test.tool, input)
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			if action.Permission != nil {
				got = action.Permission.Scope
			}
			if got != test.scope {
				t.Errorf("scope = %q, want %q", got, test.scope)
			}
		})
	}
}

func TestPlanWritesNothing(t *testing.T) {
	project, dir := newProject(t, nil)
	if _, err := plan(t, WriteFile(project), map[string]any{"path": "a/b", "content": ""}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Stat() error = %v, want no directory", err)
	}
}
