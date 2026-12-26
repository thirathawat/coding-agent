package main

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/thirathawat/coding-agent/internal/claudetest"
	"github.com/thirathawat/coding-agent/internal/printable"
)

// result is what a run of the command leaves behind.
type result struct {
	status         int
	stdout, stderr string
}

// runCommand runs the command, connected to a server with the given replies.
func runCommand(t *testing.T, server *claudetest.Server, args ...string) result {
	t.Helper()
	connect(t, server)
	var stdout, stderr bytes.Buffer
	status := run(t.Context(), args, &stdout, &stderr)
	return result{status, stdout.String(), stderr.String()}
}

// connect makes the command use server instead of the real API.
func connect(t *testing.T, server *claudetest.Server) {
	t.Helper()
	t.Setenv("ANTHROPIC_BASE_URL", server.URL)
	t.Setenv("ANTHROPIC_API_KEY", "test-key")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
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

func TestPromptOption(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	server := claudetest.NewServer(t, claudetest.Reply{Text: "It's a test."})

	got := runCommand(t, server, "-p", "What is this?")
	if want := (result{0, "It's a test.\n", ""}); got != want {
		t.Errorf("result = %+v, want %+v", got, want)
	}
	request := server.Requests()[0]
	if request.Model != "claude-opus-5-6" {
		t.Errorf("model = %s, want claude-opus-5-6", request.Model)
	}
	if got := request.Messages[0].Content[0].Text; got != "What is this?" {
		t.Errorf("prompt = %q, want the one of the option", got)
	}
	if !strings.Contains(request.System[0].Text, dir) {
		t.Errorf("system = %q, want the directory %s", request.System[0].Text, dir)
	}
	if got := request.Header.Get("Authorization"); got != "Bearer test-key" {
		t.Errorf("API key = %q, want the one of the environment", got)
	}
}

func TestPromptWithTools(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "notes\x1b", "Buy milk.\n")
	server := claudetest.NewServer(t,
		claudetest.Reply{
			Text: "Let me see.",
			ToolCalls: []claudetest.ToolCall{
				{ID: "a", Name: "read_file", Input: `{"path":"notes\u001b"}`},
				{ID: "b", Name: "find_files", Input: `{"pattern":"^n"}`},
				{ID: "c", Name: "search_text", Input: `{"pattern":"milk"}`},
			},
		},
		claudetest.Reply{Text: "You need \x1b[1mmilk."})

	got := runCommand(t, server, "-p", "What do I need?")
	want := result{
		0, "You need \\x1b[1mmilk.\n",
		"* Read notes\\x1b\n* Find files that match ^n\n* Search for milk\n",
	}
	if got != want {
		t.Errorf("result = %+v, want %+v", got, want)
	}
	var results []string
	for _, block := range server.Requests()[1].Messages[2].Content {
		results = append(results, block.Content[0].Text)
	}
	if want := []string{"1\tBuy milk.\n", "notes\x1b\n", "notes\x1b:1: Buy milk.\n"}; !slices.Equal(results, want) {
		t.Errorf("tool results = %q, want %q", results, want)
	}
}

func TestModelOption(t *testing.T) {
	server := claudetest.NewServer(t, claudetest.Reply{Text: "ok"})
	if got := runCommand(t, server, "-model", "claude-haiku-5-5", "-p", "hi"); got.status != 0 {
		t.Fatalf("result = %+v, want status 0", got)
	}
	if got := server.Requests()[0].Model; got != "claude-haiku-5-5" {
		t.Errorf("model = %s, want claude-haiku-5-5", got)
	}
}

func TestFailures(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantStatus int
		wantStderr string
	}{
		{"unknown option", []string{"-x"}, 2, "-x"},
		{"argument without an option", []string{"-p", "hi", "there"}, 2, "there"},
		{"empty prompt", []string{"-p", " "}, 2, "prompt"},
		{"no terminal", nil, 1, "with -p"},
		{"no questions to skip", []string{"-yes"}, 2, "-yes only works with -p"},
		{"rejected API key", []string{"-p", "hi"}, 1, "ANTHROPIC_API_KEY"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := claudetest.NewServer(t, claudetest.Reply{Status: 401})
			got := runCommand(t, server, test.args...)
			if got.status != test.wantStatus || !strings.Contains(got.stderr, test.wantStderr) || got.stdout != "" {
				t.Errorf("result = %+v, want status %d and %q in stderr", got, test.wantStatus, test.wantStderr)
			}
		})
	}
}

func TestInterruptedPrompt(t *testing.T) {
	server := claudetest.NewServer(t, claudetest.Reply{Text: "ok"})
	connect(t, server)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stdout, stderr bytes.Buffer
	if got := run(ctx, []string{"-p", "hi"}, &stdout, &stderr); got != 130 {
		t.Errorf("run() = %d, want 130", got)
	}
}

// The SDK logs its warnings.
func TestLogGoesToStderr(t *testing.T) {
	server := claudetest.NewServer(t, claudetest.Reply{Text: "ok"})
	connect(t, server)
	var stdout, stderr bytes.Buffer
	if status := run(t.Context(), []string{"-p", "hi"}, &stdout, &stderr); status != 0 {
		t.Errorf("status = %d, want 0", status)
	}
	log.Print("warning\x1b[2J")
	if got, want := stderr.String(), `warning\x1b[2J`; !strings.Contains(got, want) {
		t.Errorf("stderr = %q, want it to have %q", got, want)
	}
}

func TestErrorsArePrintable(t *testing.T) {
	refusal := claudetest.Reply{StopReason: "refusal", Explanation: "No\x1b[2K"}
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"unknown option", []string{"-\x1b[2Kx"}, `-\x1b[2Kx`},
		{"unexpected argument", []string{"-p", "hi", "a\u3164b"}, `a\u3164b`},
		{"refusal", []string{"-p", "hi"}, `No\x1b[2K`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := runCommand(t, claudetest.NewServer(t, refusal), test.args...).stderr
			if !strings.Contains(got, test.want) || got != printable.Text(got) {
				t.Errorf("stderr = %q, want it to have %q without control characters", got, test.want)
			}
		})
	}
}

func TestYesOption(t *testing.T) {
	const input = `{"command":"echo done > result"}`
	tests := []struct {
		name     string
		args     []string
		stderr   string
		isResult bool
	}{
		{"without", nil, "* Not allowed without -yes: Run echo done > result\n", false},
		{"with", []string{"-yes"}, "* Run echo done > result\n", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			server := claudetest.NewServer(t,
				claudetest.Reply{ToolCalls: []claudetest.ToolCall{{ID: "a", Name: "run_command", Input: input}}},
				claudetest.Reply{Text: "ok"})
			got := runCommand(t, server, append(test.args, "-p", "go")...)
			if want := (result{0, "ok\n", test.stderr}); got != want {
				t.Errorf("result = %+v, want %+v", got, want)
			}
			if _, err := os.Stat("result"); (err == nil) != test.isResult {
				t.Errorf("Stat(result) error = %v, want the file: %t", err, test.isResult)
			}
		})
	}
}

func TestProjectGuidance(t *testing.T) {
	t.Chdir(t.TempDir())
	files := map[string]string{
		"AGENTS.md":                      "Use tabs.",
		".claude/skills/greet/SKILL.md":  "---\ndescription: Greet somebody\n---\nSay hi to $0.",
		".claude/skills/broken/SKILL.md": "",
	}
	for path, content := range files {
		writeFile(t, path, content)
	}
	server := claudetest.NewServer(t,
		claudetest.Reply{ToolCalls: []claudetest.ToolCall{{ID: "a", Name: "load_skill", Input: `{"name":"greet","arguments":"Bo"}`}}},
		claudetest.Reply{Text: "ok"})

	got := runCommand(t, server, "-p", "/greet Ann")
	if got.status != 0 || !strings.Contains(got.stderr, "broken") || !strings.HasSuffix(got.stderr, "* Use the skill greet\n") {
		t.Errorf("result = %+v, want a warning about the broken skill", got)
	}
	requests := server.Requests()
	for _, want := range []string{"Use tabs.", "- greet: Greet somebody", "load it with load_skill"} {
		if system := requests[0].System[0].Text; !strings.Contains(system, want) {
			t.Errorf("system = %q, want it to have %q", system, want)
		}
	}
	if prompt := requests[0].Messages[0].Content[0].Text; !strings.HasSuffix(prompt, "Say hi to Ann.") {
		t.Errorf("prompt = %q, want the instructions of the skill", prompt)
	}
	if result := requests[1].Messages[2].Content[0].Content[0].Text; !strings.HasSuffix(result, "Say hi to Bo.") {
		t.Errorf("result = %q, want the instructions of the skill", result)
	}
}

// A project must not send files from outside of it without permission.
func TestGuidanceOutsideTheProject(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "secret")
	writeFile(t, outside, "secret")
	t.Chdir(t.TempDir())
	if err := os.Symlink(outside, "AGENTS.md"); err != nil {
		t.Fatal(err)
	}
	server := claudetest.NewServer(t)
	got := runCommand(t, server, "-p", "hi")
	if got.status != 1 || !strings.Contains(got.stderr, "outside the project") || len(server.Requests()) > 0 {
		t.Errorf("result = %+v after %d requests, want an error before the first one", got, len(server.Requests()))
	}
}
