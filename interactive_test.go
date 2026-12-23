package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/thirathawat/coding-agent/internal/claudetest"
	"github.com/thirathawat/coding-agent/internal/ttytest"
)

// runMainVariable makes the test program run the command instead of the tests.
const runMainVariable = "CODING_AGENT_RUN_MAIN"

const (
	controlC = "\x03"
	controlD = "\x04"

	question = "Allow? [y/a/N] "
)

func TestMain(m *testing.M) {
	if os.Getenv(runMainVariable) != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

// startInteractive starts the command in dir, in a terminal, and waits for its first prompt.
func startInteractive(t *testing.T, server *claudetest.Server, dir string) *ttytest.Terminal {
	t.Helper()
	terminal := ttytest.Start(t, newCommand(server, dir))
	waitForPrompt(t, terminal)
	return terminal
}

func newCommand(server *claudetest.Server, dir string, args ...string) *exec.Cmd {
	command := exec.Command(os.Args[0], args...)
	command.Dir = dir
	command.Env = []string{
		runMainVariable + "=1", "PATH=" + os.Getenv("PATH"), "HOME=" + dir, "TERM=xterm",
		"ANTHROPIC_BASE_URL=" + server.URL, "ANTHROPIC_API_KEY=test-key", "GORACE=atexit_sleep_ms=0",
	}
	return command
}

// wrapInShell makes command run script in a shell, where $0 is the original program.
func wrapInShell(command *exec.Cmd, script string) {
	command.Args = []string{"sh", "-c", script, command.Path}
	command.Path = "/bin/sh"
}

var controlSequence = regexp.MustCompile(`\x1b\[[?0-9;]*[A-Za-z]`)

// waitForPrompt returns the output before the next prompt.
func waitForPrompt(t *testing.T, terminal *ttytest.Terminal) string {
	t.Helper()
	return waitForInput(t, terminal, "> ")
}

// waitForInput returns the output before the command reads the next line, without control characters.
func waitForInput(t *testing.T, terminal *ttytest.Terminal, prompt string) string {
	t.Helper()
	output := terminal.WaitFor(t, "\x1b[?2004h")
	terminal.WaitFor(t, "\x1b[J"+prompt)
	return strings.ReplaceAll(controlSequence.ReplaceAllString(output, ""), "\r", "")
}

func wantOutput(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, text := range want {
		if !strings.Contains(got, text) {
			t.Errorf("the terminal shows\n%s\nwant it to have %q", got, text)
		}
	}
}

func TestInteractiveConversation(t *testing.T) {
	server := claudetest.NewServer(t, claudetest.Reply{Text: "Hello!\x1b[2J"}, claudetest.Reply{Text: "Bye."})
	terminal := startInteractive(t, server, t.TempDir())

	terminal.Signal(t, os.Interrupt)
	terminal.Type(t, "\x1b[200~first\rline\x1b[201~\r")
	wantOutput(t, waitForPrompt(t, terminal), "Thinking...", `Hello!\x1b[2J`+"\n")
	terminal.Type(t, " \r")
	waitForPrompt(t, terminal)
	terminal.Type(t, "\x1b[A!\r")
	wantOutput(t, waitForPrompt(t, terminal), "Bye.\n")
	terminal.Type(t, controlD)
	if got := terminal.Wait(t); got != 0 {
		t.Errorf("exit status = %d, want 0", got)
	}

	messages := server.Requests()[1].Messages
	if got, want := messages[0].Content[0].Text, "first\nline"; got != want {
		t.Errorf("first prompt = %q, want %q", got, want)
	}
	if got, want := messages[2].Content[0].Text, "first\nline!"; got != want {
		t.Errorf("second prompt = %q, want %q", got, want)
	}
}

func TestInteractiveApproval(t *testing.T) {
	write := func(id, content string) claudetest.Reply {
		return claudetest.Reply{ToolCalls: []claudetest.ToolCall{
			{ID: id, Name: "write_file", Input: `{"path":"file","content":"` + content + `\n"}`},
		}}
	}
	server := claudetest.NewServer(t,
		write("1", "one"), write("2", "two"), write("3", "three"), write("4", "four"), write("5", "five"), claudetest.Reply{Text: "Done."})
	dir := t.TempDir()
	terminal := startInteractive(t, server, dir)
	path := filepath.Join(dir, "file")

	terminal.Type(t, "write\r")
	wantOutput(t, waitForInput(t, terminal, question), "Claude wants to: Write file", "+one", "change files in the project")
	terminal.Type(t, "y\r")
	wantOutput(t, waitForInput(t, terminal, question), "* Write file", "-one\n+two")
	terminal.Type(t, "\r")
	wantOutput(t, waitForInput(t, terminal, question), "-one\n+three")
	terminal.Type(t, "yes\r")
	wantOutput(t, waitForInput(t, terminal, question), "-one\n+four")
	terminal.Type(t, "a\r")
	wantOutput(t, waitForPrompt(t, terminal), "* Write file", "Done.")

	content, err := os.ReadFile(path)
	if err != nil || string(content) != "five\n" {
		t.Errorf("content = %q, %v, want five", content, err)
	}
	if result := server.Requests()[2].Messages[4].Content[0]; !result.IsError {
		t.Errorf("result of the denied call = %+v, want an error", result)
	}
}

// Text that arrives before a question must not answer it.
func TestInteractiveIgnoresEarlyAnswers(t *testing.T) {
	command := claudetest.ToolCall{ID: "1", Name: "run_command", Input: `{"command":"echo started; sleep 1"}`}
	server := claudetest.NewServer(t,
		claudetest.Reply{ToolCalls: []claudetest.ToolCall{command, {ID: "2", Name: "run_command", Input: `{"command":"touch early"}`}}},
		claudetest.Reply{Text: "Done."})
	dir := t.TempDir()
	terminal := startInteractive(t, server, dir)

	terminal.Type(t, "go\r")
	waitForInput(t, terminal, question)
	terminal.Type(t, "y\r")
	terminal.WaitFor(t, "* Run")
	terminal.Type(t, "y\r")
	waitForInput(t, terminal, question)
	terminal.Type(t, "\r")
	waitForPrompt(t, terminal)
	if _, err := os.Stat(filepath.Join(dir, "early")); err == nil {
		t.Error("the early answer allowed the command")
	}
}

func TestInteractiveInterrupts(t *testing.T) {
	server := claudetest.NewServer(t,
		claudetest.Reply{Text: "Well", Hang: true},
		claudetest.Reply{ToolCalls: []claudetest.ToolCall{{ID: "1", Name: "run_command", Input: `{"command":"sleep 60"}`}}},
		claudetest.Reply{ToolCalls: []claudetest.ToolCall{{ID: "2", Name: "run_command", Input: `{"command":"sleep 60"}`}}},
		claudetest.Reply{ToolCalls: []claudetest.ToolCall{{ID: "3", Name: "run_command", Input: `{"command":"sleep 60"}`}}},
		claudetest.Reply{Text: "Back."})
	terminal := startInteractive(t, server, t.TempDir())

	terminal.Type(t, "draft"+controlC)
	waitForPrompt(t, terminal)
	terminal.Type(t, "one\r")
	terminal.WaitFor(t, "Well")
	terminal.Type(t, controlC)
	wantOutput(t, waitForPrompt(t, terminal), "Interrupted.")
	terminal.Type(t, "two\r")
	waitForInput(t, terminal, question)
	terminal.Type(t, controlC)
	wantOutput(t, waitForPrompt(t, terminal), "Interrupted.")
	terminal.Type(t, "three\r")
	waitForInput(t, terminal, question)
	terminal.Type(t, controlD)
	wantOutput(t, waitForPrompt(t, terminal), "Interrupted.")
	terminal.Type(t, "four\r")
	waitForInput(t, terminal, question)
	terminal.Type(t, "y\r")
	terminal.WaitFor(t, "* Run")
	terminal.Type(t, controlC)
	wantOutput(t, waitForPrompt(t, terminal), "Interrupted.")
	terminal.Type(t, "five\r")
	wantOutput(t, waitForPrompt(t, terminal), "Back.")
}

func TestInteractiveSkill(t *testing.T) {
	server := claudetest.NewServer(t, claudetest.Reply{Text: "Hi Ann."})
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".claude", "skills", "greet", "SKILL.md"), "---\ndescription: Greet\n---\nSay hi to $0.")
	writeFile(t, filepath.Join(dir, ".claude", "skills", "broken", "SKILL.md"), "")
	terminal := ttytest.Start(t, newCommand(server, dir))
	wantOutput(t, waitForPrompt(t, terminal), ".claude/skills/broken/SKILL.md")
	terminal.Type(t, "/greet Ann\r")
	wantOutput(t, waitForPrompt(t, terminal), "Hi Ann.")
	if prompt := server.Requests()[0].Messages[0].Content[0].Text; !strings.HasSuffix(prompt, "Say hi to Ann.") {
		t.Errorf("prompt = %q, want the instructions of the skill", prompt)
	}
}

func TestInteractiveError(t *testing.T) {
	server := claudetest.NewServer(t, claudetest.Reply{Status: 401}, claudetest.Reply{Text: "Now it works."})
	terminal := startInteractive(t, server, t.TempDir())
	terminal.Type(t, "one\r")
	wantOutput(t, waitForPrompt(t, terminal), "refused by the test", "ANTHROPIC_API_KEY")
	terminal.Type(t, "two\r")
	wantOutput(t, waitForPrompt(t, terminal), "Now it works.")
}

func TestInteractiveTerminates(t *testing.T) {
	writeCall := claudetest.ToolCall{ID: "1", Name: "write_file", Input: `{"path":"file","content":""}`}
	tests := []struct {
		name  string
		reply claudetest.Reply
		// prompt is empty to stay at the prompt.
		prompt string
		// waitFor is what the command shows before the signal.
		waitFor string
		// isReading is set if the signal comes while the command reads a line.
		isReading bool
	}{
		{"during a reply", claudetest.Reply{Text: "Well", Hang: true}, "go\r", "Well", false},
		{"during a question", claudetest.Reply{ToolCalls: []claudetest.ToolCall{writeCall}}, "go\r", question, true},
		{"at the prompt", claudetest.Reply{}, "", "", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			command := newCommand(claudetest.NewServer(t, test.reply), t.TempDir())
			// This path is another device than the terminal itself, and macOS can't poll it.
			wrapInShell(command, `exec "$0" </dev/tty`)
			terminal := ttytest.Start(t, command)
			waitForPrompt(t, terminal)
			terminal.Type(t, test.prompt)
			terminal.WaitFor(t, test.waitFor)
			terminal.Signal(t, syscall.SIGTERM)
			if got := terminal.Wait(t); got != statusInterrupted {
				t.Errorf("exit status = %d, want %d", got, statusInterrupted)
			}
			if test.isReading {
				terminal.WaitFor(t, "\x1b[?2004l")
			}
		})
	}
}

// A serial console can know its columns but not its rows.
func TestInteractiveWithoutRows(t *testing.T) {
	command := newCommand(claudetest.NewServer(t), t.TempDir())
	wrapInShell(command, `stty rows 0 cols 40; exec "$0"`)
	terminal := ttytest.Start(t, command)
	waitForPrompt(t, terminal)
	terminal.Type(t, strings.Repeat("a", 45))
	terminal.WaitFor(t, "\x1b[1A")
}

// Commands such as nohup start a program with this signal ignored.
func TestPromptKeepsIgnoringHangup(t *testing.T) {
	call := claudetest.ToolCall{ID: "1", Name: "run_command", Input: `{"command":"sleep 1"}`}
	server := claudetest.NewServer(t, claudetest.Reply{ToolCalls: []claudetest.ToolCall{call}}, claudetest.Reply{Text: "ok"})
	command := newCommand(server, t.TempDir())
	wrapInShell(command, `trap "" HUP; exec "$0" -yes -p go`)
	terminal := ttytest.Start(t, command)
	terminal.WaitFor(t, "* Run")
	terminal.Signal(t, syscall.SIGHUP)
	if got := terminal.Wait(t); got != 0 {
		t.Errorf("exit status = %d, want 0", got)
	}
}

func TestPromptTerminates(t *testing.T) {
	for _, signal := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT} {
		t.Run(signal.String(), func(t *testing.T) {
			call := claudetest.ToolCall{ID: "1", Name: "run_command", Input: `{"command":"sleep 60"}`}
			server := claudetest.NewServer(t, claudetest.Reply{ToolCalls: []claudetest.ToolCall{call}})
			terminal := ttytest.Start(t, newCommand(server, t.TempDir(), "-yes", "-p", "go"))
			terminal.WaitFor(t, "* Run")
			terminal.Signal(t, signal)
			if got := terminal.Wait(t); got != statusInterrupted {
				t.Errorf("exit status = %d, want %d", got, statusInterrupted)
			}
		})
	}
}
