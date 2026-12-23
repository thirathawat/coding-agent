package tool

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/thirathawat/coding-agent/internal/agent"
)

// newProject returns a project with the given files, by path.
func newProject(t *testing.T, files map[string]string) (project Project, dir string) {
	t.Helper()
	dir = t.TempDir()
	for name, content := range files {
		writeFile(t, filepath.Join(dir, name), content)
	}
	project, err := OpenProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	return project, dir
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

// use plans a call of a tool and runs it.
func use(t *testing.T, tool agent.Tool, input map[string]any) (string, error) {
	t.Helper()
	for name := range input {
		if !slices.ContainsFunc(tool.Parameters, func(p agent.Parameter) bool { return p.Name == name }) {
			t.Errorf("Claude doesn't know the parameter %s of %s", name, tool.Name)
		}
	}
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	action, err := tool.Plan(data)
	if err != nil {
		return "", err
	}
	return action.Run(t.Context())
}

func numberedLines(first, last int) string {
	var lines strings.Builder
	for i := first; i <= last; i++ {
		fmt.Fprintf(&lines, "%d\tline %d\n", i, i)
	}
	return lines.String()
}

func TestReadFile(t *testing.T) {
	var long strings.Builder
	for i := range 2500 {
		fmt.Fprintf(&long, "line %d\n", i+1)
	}
	project, dir := newProject(t, map[string]string{
		"main.go":         "package main\n\nfunc main() {}\n",
		"sub/no newline":  "สวัสดี",
		"windows.txt":     "one\r\ntwo\r\n",
		"empty":           "",
		"long":            long.String(),
		"sub/linked file": "linked\n",
	})
	symlink(t, "sub", filepath.Join(dir, "link"))

	tests := []struct {
		name  string
		input map[string]any
		want  string
	}{
		{"whole file", map[string]any{"path": "main.go"}, "1\tpackage main\n2\t\n3\tfunc main() {}\n"},
		{"absolute path", map[string]any{"path": filepath.Join(dir, "sub", "no newline")}, "1\tสวัสดี\n"},
		{"link in the project", map[string]any{"path": "link/linked file"}, "1\tlinked\n"},
		{"Windows line ends", map[string]any{"path": "windows.txt"}, "1\tone\r\n2\ttwo\r\n"},
		{"empty file", map[string]any{"path": "empty"}, "The file is empty."},
		{
			"start of a long file", map[string]any{"path": "long"},
			numberedLines(1, 2000) + "[The file has 2500 lines. Continue at line 2001.]",
		},
		{"rest of a long file", map[string]any{"path": "long", "first_line": 2001}, numberedLines(2001, 2500)},
		{
			"some lines", map[string]any{"path": "long", "first_line": 3, "line_count": 2},
			numberedLines(3, 4) + "[The file has 2500 lines. Continue at line 5.]",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := use(t, ReadFile(project), test.input)
			if err != nil || got != test.want {
				t.Errorf("result = %q, %v, want %q", got, err, test.want)
			}
		})
	}
}

func TestReadFileLimitsBytes(t *testing.T) {
	line := strings.Repeat("ก", 10_000) + "\n"
	project, _ := newProject(t, map[string]string{"wide": strings.Repeat(line, 10)})

	got, err := use(t, ReadFile(project), map[string]any{"path": "wide"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "1\t" + line + "2\t" + line + "3\t" + line + "[The file has 10 lines. Continue at line 4.]"; got != want {
		t.Errorf("result has %d bytes and ends with %q, want 3 lines", len(got), got[max(0, len(got)-60):])
	}
}

func TestReadFileFailures(t *testing.T) {
	project, dir := newProject(t, map[string]string{
		"binary":   "a\x00b",
		"latin1":   "caf\xe9",
		"text":     "one\ntwo\n",
		"wide":     strings.Repeat("a", 200_000),
		"sub/file": "",
	})
	outside := filepath.Join(t.TempDir(), "secret")
	writeFile(t, outside, "secret")
	symlink(t, outside, filepath.Join(dir, "link"))
	symlink(t, "nowhere", filepath.Join(dir, "broken"))
	if err := os.Truncate(filepath.Join(dir, "sub", "file"), 11<<20); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name      string
		input     map[string]any
		wantError string
	}{
		{"missing file", map[string]any{"path": "nothing"}, "no such file"},
		{"directory", map[string]any{"path": "sub"}, "is not a regular file"},
		{"device", map[string]any{"path": "/dev/zero"}, "outside the project"},
		{"binary file", map[string]any{"path": "binary"}, "is not a text file"},
		{"other encoding", map[string]any{"path": "latin1"}, "is not a text file"},
		{"huge file", map[string]any{"path": "sub/file"}, "is too large"},
		{"huge line", map[string]any{"path": "wide"}, "line 1 is too long"},
		{"line after the end", map[string]any{"path": "text", "first_line": 3}, "has only 2 lines"},
		{"line before the start", map[string]any{"path": "text", "first_line": -1}, "first_line"},
		{"no lines", map[string]any{"path": "text", "line_count": -1}, "line_count"},
		{"wrong type", map[string]any{"path": 1}, "path"},
		{"path outside the project", map[string]any{"path": "../x"}, "outside the project"},
		{"absolute path outside", map[string]any{"path": outside}, "outside the project"},
		{"link to outside", map[string]any{"path": "link"}, "outside the project"},
		{"broken link", map[string]any{"path": "broken"}, "broken link"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := use(t, ReadFile(project), test.input)
			if err == nil || !strings.Contains(err.Error(), test.wantError) {
				t.Errorf("result = %.50q, %v, want an error with %q", got, err, test.wantError)
			}
		})
	}
}

func TestReadIgnoredFile(t *testing.T) {
	project, dir := newProject(t, map[string]string{".gitignore": ".env\n", ".env": "PORT=1\n"})
	runGit(t, dir, "init", "-q")
	if got, err := use(t, ReadFile(project), map[string]any{"path": ".env"}); err != nil || got != "1\tPORT=1\n" {
		t.Errorf("result = %q, %v, want the content", got, err)
	}
}

// Between the plan and the action, a link can appear on the path.
func TestReadFileFollowsNoNewLinks(t *testing.T) {
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "file"), "secret")
	project, dir := newProject(t, map[string]string{"dir/file": "text"})
	action, err := ReadFile(project).Plan(json.RawMessage(`{"path":"dir/file"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "dir")); err != nil {
		t.Fatal(err)
	}
	symlink(t, outside, filepath.Join(dir, "dir"))
	if got, err := action.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "changed in the meantime") {
		t.Errorf("Run() = %q, %v, want an error that says that the path changed", got, err)
	}
}

func TestReadFileSummary(t *testing.T) {
	project, dir := newProject(t, map[string]string{"sub/main.go": ""})
	action, err := ReadFile(project).Plan(json.RawMessage(`{"path":"` + dir + `/sub/../sub/main.go"}`))
	if want := "Read sub/main.go"; err != nil || action.Summary != want {
		t.Errorf("summary = %q, %v, want %q", action.Summary, err, want)
	}
}
