package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var searchedFiles = map[string]string{
	".gitignore":       "ignored\n",
	"copy/.git/config": "",
	"main.go":          "package main\n\nfunc main() { run() }\n",
	"internal/run.go":  "package internal\n\nfunc run() {}\r\n",
	"ไทย.md":           "run\n",
	"ignored/run.go":   "func run() {}\n",
	"internal/data.db": "run\x00\n",
}

// TestMain keeps the user's Git configuration, such as ignored files, out of the tests.
func TestMain(m *testing.M) {
	for _, name := range []string{"GIT_CONFIG_GLOBAL", "XDG_CONFIG_HOME"} {
		if err := os.Setenv(name, os.DevNull); err != nil {
			panic(err)
		}
	}
	os.Exit(m.Run())
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = dir
	command.Env = gitEnvironment()
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
	return string(output)
}

func TestFindFiles(t *testing.T) {
	project, dir := newProject(t, searchedFiles)
	symlink(t, t.TempDir(), filepath.Join(dir, "outside"))

	tests := []struct{ pattern, want string }{
		{`\.go$`, "ignored/run.go\ninternal/run.go\nmain.go\n"},
		{"^internal/", "internal/data.db\ninternal/run.go\n"},
		{"config|outside", "No files match."},
	}
	for _, test := range tests {
		got, err := use(t, FindFiles(project), map[string]any{"pattern": test.pattern})
		if err != nil || got != test.want {
			t.Errorf("files that match %q = %q, %v, want %q", test.pattern, got, err, test.want)
		}
	}
}

func TestSearchText(t *testing.T) {
	project, _ := newProject(t, searchedFiles)
	const skipped = "[Files that couldn't be read as text: 1]"

	tests := []struct {
		name  string
		input map[string]any
		want  string
	}{
		{
			"all files", map[string]any{"pattern": `\brun\b`},
			"ignored/run.go:1: func run() {}\ninternal/run.go:3: func run() {}\nmain.go:3: func main() { run() }\nไทย.md:1: run\n" + skipped,
		},
		{"some files", map[string]any{"pattern": "run", "files": `\.md$`}, "ไทย.md:1: run\n"},
		{"end of line", map[string]any{"pattern": `\{\}$`, "files": "internal"}, "internal/run.go:3: func run() {}\n" + skipped},
		{"nothing", map[string]any{"pattern": "RUN"}, "No lines match.\n" + skipped},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := use(t, SearchText(project), test.input)
			if err != nil || got != test.want {
				t.Errorf("result = %q, %v, want %q", got, err, test.want)
			}
		})
	}
}

// The README warns about this.
func TestSearchFindsSecretsThatGitDoesNotIgnore(t *testing.T) {
	project, _ := newProject(t, map[string]string{".env": "KEY=1\n"})
	got, err := use(t, SearchText(project), map[string]any{"pattern": "KEY"})
	if want := ".env:1: KEY=1\n"; err != nil || got != want {
		t.Errorf("result = %q, %v, want %q", got, err, want)
	}
}

func TestSearchInRepository(t *testing.T) {
	files := map[string]string{"repository/sub/new.go": "run\n", "repository/other.go": "run\n"}
	for name, content := range searchedFiles {
		files["repository/sub/"+name] = content
	}
	_, dir := newProject(t, files)
	runGit(t, filepath.Join(dir, "repository"), "init", "-q")
	runGit(t, filepath.Join(dir, "repository"), "add", "sub/main.go", "sub/ไทย.md")
	project, err := OpenProject(filepath.Join(dir, "repository", "sub"))
	if err != nil {
		t.Fatal(err)
	}

	got, err := use(t, FindFiles(project), map[string]any{"pattern": ""})
	if want := ".gitignore\ninternal/data.db\ninternal/run.go\nmain.go\nnew.go\nไทย.md\n"; err != nil || got != want {
		t.Errorf("files = %q, %v, want %q", got, err, want)
	}
}

// Git itself never adds such a path, but a project can come with any index.
func TestSearchLeavesOutTrackedPathsToOutside(t *testing.T) {
	_, dir := newProject(t, map[string]string{"secret": "", "repository/aa/secret": "", "repository/file": ""})
	repository := filepath.Join(dir, "repository")
	runGit(t, repository, "init", "-q")
	runGit(t, repository, "add", ".")
	index := filepath.Join(repository, ".git", "index")
	content, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(content), "aa/secret", "../secret", 1)
	if changed == string(content) {
		t.Fatal("the index doesn't have the path aa/secret")
	}
	writeFile(t, index, changed)
	project, err := OpenProject(repository)
	if err != nil {
		t.Fatal(err)
	}

	got, err := use(t, FindFiles(project), map[string]any{"pattern": ""})
	if want := "aa/secret\nfile\n"; err != nil || got != want {
		t.Errorf("files = %q, %v, want %q", got, err, want)
	}
}

// Without Git's answer, the tools can't know which files it ignores.
func TestSearchInBrokenRepository(t *testing.T) {
	project, dir := newProject(t, map[string]string{".gitignore": ".env\n", ".env": "SECRET=1\n"})
	runGit(t, dir, "init", "-q")
	writeFile(t, filepath.Join(dir, ".git", "index"), "broken")

	got, err := use(t, SearchText(project), map[string]any{"pattern": "SECRET"})
	if err == nil || !strings.Contains(err.Error(), "index file") {
		t.Errorf("result = %q, %v, want the error of Git", got, err)
	}

	t.Setenv("PATH", "")
	got, err = use(t, SearchText(project), map[string]any{"pattern": "SECRET"})
	if !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("result without Git = %q, %v, want exec.ErrNotFound", got, err)
	}
}

// Git still lists a tracked file after a link replaces its directory.
func TestSearchStaysInTheRepository(t *testing.T) {
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "file"), "secret\n")
	project, dir := newProject(t, map[string]string{"dir/file": "text\n"})
	runGit(t, dir, "init", "-q")
	runGit(t, dir, "add", ".")
	if err := os.RemoveAll(filepath.Join(dir, "dir")); err != nil {
		t.Fatal(err)
	}
	symlink(t, outside, filepath.Join(dir, "dir"))

	got, err := use(t, SearchText(project), map[string]any{"pattern": "secret"})
	if want := "No lines match.\n"; err != nil || got != want {
		t.Errorf("result = %q, %v, want %q", got, err, want)
	}
}

func TestSearchLeavesOutNestedRepositories(t *testing.T) {
	project, dir := newProject(t, map[string]string{
		"file":              "SECRET\n",
		"app/.git/HEAD":     "",
		"app/.env":          "SECRET\n",
		"worktree/.git":     "gitdir: elsewhere\n",
		"worktree/sub/.env": "SECRET\n",
		"valid/.env":        "SECRET\n",
	})
	runGit(t, filepath.Join(dir, "valid"), "init", "-q")
	for _, name := range []string{"without a repository", "in a repository"} {
		got, err := use(t, SearchText(project), map[string]any{"pattern": "SECRET"})
		if want := "file:1: SECRET\n"; err != nil || got != want {
			t.Errorf("result %s = %q, %v, want %q", name, got, err, want)
		}
		got, err = use(t, FindFiles(project), map[string]any{"pattern": ""})
		if want := "file\n"; err != nil || got != want {
			t.Errorf("files %s = %q, %v, want %q", name, got, err, want)
		}
		runGit(t, dir, "init", "-q")
	}
}

// The configuration of a repository can name programs, which must not run without permission.
func TestSearchRunsNoPrograms(t *testing.T) {
	tests := []struct {
		name  string
		setUp func(t *testing.T, dir, program string)
	}{
		{"file system monitor", func(t *testing.T, dir, program string) {
			t.Helper()
			runGit(t, dir, "config", "core.fsmonitor", program)
		}},
		{"missing objects", func(t *testing.T, dir, program string) {
			t.Helper()
			runGit(t, dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-qm", "test")
			runGit(t, dir, "sparse-checkout", "set", "--cone", "--sparse-index", "kept")
			tree := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD:left"))
			if err := os.Remove(filepath.Join(dir, ".git", "objects", tree[:2], tree[2:])); err != nil {
				t.Fatal(err)
			}
			runGit(t, dir, "config", "core.repositoryFormatVersion", "1")
			runGit(t, dir, "config", "extensions.partialClone", "origin")
			runGit(t, dir, "config", "remote.origin.url", dir)
			runGit(t, dir, "config", "remote.origin.promisor", "true")
			runGit(t, dir, "config", "remote.origin.uploadpack", program)
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			project, dir := newProject(t, map[string]string{"kept/a": "a\n", "left/b": "b\n"})
			runGit(t, dir, "init", "-q")
			runGit(t, dir, "add", ".")
			outside := t.TempDir()
			program, marker := filepath.Join(outside, "program"), filepath.Join(outside, "marker")
			writeFile(t, program, "#!/bin/sh\ntouch '"+marker+"'\n")
			if err := os.Chmod(program, 0o755); err != nil {
				t.Fatal(err)
			}
			test.setUp(t, dir, program)

			got, err := use(t, FindFiles(project), map[string]any{"pattern": ""})
			t.Logf("result = %q, %v", got, err)
			if _, err := os.Stat(marker); err == nil {
				t.Error("the program of the repository ran")
			}
		})
	}
}

func TestSearchIgnoresGitVariables(t *testing.T) {
	_, other := newProject(t, map[string]string{".env": ""})
	runGit(t, other, "init", "-q")
	runGit(t, other, "add", ".env")
	project, dir := newProject(t, map[string]string{".env": "SECRET\n", "file": ""})
	runGit(t, dir, "init", "-q")
	writeFile(t, filepath.Join(dir, ".git", "info", "exclude"), ".env\n")

	for name, value := range map[string]string{
		"GIT_DIR":        filepath.Join(other, ".git"),
		"GIT_WORK_TREE":  other,
		"GIT_INDEX_FILE": filepath.Join(other, ".git", "index"),
		"GIT_COMMON_DIR": filepath.Join(other, ".git"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, value)
			got, err := use(t, FindFiles(project), map[string]any{"pattern": ""})
			if want := "file\n"; err != nil || got != want {
				t.Errorf("files = %q, %v, want %q", got, err, want)
			}
		})
	}
}

// Git lists a file with a conflict once for each version.
func TestFindFilesWithConflict(t *testing.T) {
	project, dir := newProject(t, nil)
	runGit(t, dir, "init", "-q")
	writeTree := func(content string) string {
		writeFile(t, filepath.Join(dir, "file"), content)
		runGit(t, dir, "add", "file")
		return strings.TrimSpace(runGit(t, dir, "write-tree"))
	}
	// The index has to match ours, so it's written last.
	base, theirs, ours := writeTree("base"), writeTree("theirs"), writeTree("ours")
	runGit(t, dir, "read-tree", "-i", "-m", base, ours, theirs)

	got, err := use(t, FindFiles(project), map[string]any{"pattern": ""})
	if want := "file\n"; err != nil || got != want {
		t.Errorf("files = %q, %v, want %q", got, err, want)
	}
}

func TestFindFilesSkipsUnreadableDirectories(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can read all directories")
	}
	project, dir := newProject(t, map[string]string{"file": "", "closed/file": ""})
	closed := filepath.Join(dir, "closed")
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(closed, 0o755); err != nil {
			t.Error(err)
		}
	})
	got, err := use(t, FindFiles(project), map[string]any{"pattern": ""})
	if want := "file\n"; err != nil || got != want {
		t.Errorf("files = %q, %v, want %q", got, err, want)
	}
}

func TestSearchLimits(t *testing.T) {
	files := map[string]string{"binary": "\x00", "text": strings.Repeat("match "+strings.Repeat("ก", 1000)+"\n", 300)}
	for i := range 600 {
		files[fmt.Sprintf("many/%03d", i)] = ""
	}
	project, _ := newProject(t, files)

	got, err := use(t, SearchText(project), map[string]any{"pattern": "match"})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(got, "\n")
	if want := "text:1: match " + strings.Repeat("ก", 294) + "..."; lines[0] != want {
		t.Errorf("first line = %q, want %q", lines[0], want)
	}
	wantNotes := []string{"[There are more. Use a narrower pattern.]", "[Files that couldn't be read as text: 1]"}
	if notes := lines[min(200, len(lines)):]; !slices.Equal(notes, wantNotes) {
		t.Errorf("the lines after 200 matches = %q, want %q", notes, wantNotes)
	}

	got, err = use(t, FindFiles(project), map[string]any{"pattern": "many"})
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(got, "\n"); len(lines) != 501 || !strings.HasPrefix(lines[500], "[There are more.") {
		t.Errorf("result has %d lines, want 500 files and a note", len(lines))
	}
}

func TestSearchFailures(t *testing.T) {
	project, _ := newProject(t, searchedFiles)
	if _, err := use(t, FindFiles(project), map[string]any{"pattern": "("}); err == nil {
		t.Error("FindFiles accepts an invalid pattern")
	}
	if _, err := use(t, SearchText(project), map[string]any{"pattern": "a", "files": "("}); err == nil {
		t.Error("SearchText accepts an invalid pattern for files")
	}

	action, err := SearchText(project).Plan(json.RawMessage(`{"pattern":"run"}`))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := action.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Run() error = %v, want context.Canceled", err)
	}
}
