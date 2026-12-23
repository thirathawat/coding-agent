package tool

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/thirathawat/coding-agent/internal/agent"
)

func TestRunCommand(t *testing.T) {
	project, _ := newProject(t, map[string]string{"file": "content\n"})
	tests := []struct{ name, command, want string }{
		{"output in order", "cat file; echo problem >&2; echo more", "content\nproblem\nmore\n"},
		{"ended children", "for i in {1..8}; do (exit 0) >/dev/null 2>&1 & done; echo hi", "hi\n"},
		{"no output", "true", "The command succeeded without output."},
		{"no input", "cat", "The command succeeded without output."},
		{"bash", "[[ abc == a* ]] && echo yes", "yes\n"},
		{"invalid UTF-8", `printf 'a\377b'`, "a\uFFFDb"},
		{"long output", "yes 1234567 | head -n 10000", strings.Repeat("1234567\n", 1250) +
			"\n[50000 bytes are left out]\n" + strings.Repeat("1234567\n", 2500)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := use(t, RunCommand(project), map[string]any{"command": test.command})
			if err != nil || got != test.want {
				t.Errorf("result = %.200q (%d bytes), %v, want %.200q (%d bytes)", got, len(got), err, test.want, len(test.want))
			}
		})
	}
}

func TestRunCommandFailures(t *testing.T) {
	project, _ := newProject(t, nil)
	tests := []struct {
		name  string
		input map[string]any
		want  string
	}{
		{"exit status", map[string]any{"command": "echo no; exit 3"}, "no\n[exit status 3]"},
		{"signal", map[string]any{"command": "kill -9 $$"}, "[signal: killed]"},
		{"empty command", map[string]any{"command": " "}, "the command is empty"},
		{"long timeout", map[string]any{"command": "true", "timeout_seconds": 601}, "timeout_seconds must be from 1 to 600"},
		{"negative timeout", map[string]any{"command": "true", "timeout_seconds": -1}, "timeout_seconds must be from 1 to 600"},
		{
			"timeout", map[string]any{"command": "echo start; sleep 60", "timeout_seconds": 1},
			"start\n[stopped after 1s. Set timeout_seconds for a longer command]",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := use(t, RunCommand(project), test.input)
			if err == nil || err.Error() != test.want {
				t.Errorf("result = %q, %v, want the error %q", got, err, test.want)
			}
		})
	}
}

func TestRunCommandPermission(t *testing.T) {
	project, _ := newProject(t, nil)
	tests := []struct{ command, preview string }{
		{"go test ./...", ""},
		{"cat <<E\nhi\nE", "cat <<E\nhi\nE"},
	}
	for _, test := range tests {
		action, err := plan(t, RunCommand(project), map[string]any{"command": test.command})
		if err != nil {
			t.Fatal(err)
		}
		if want := "Run " + test.command; action.Summary != want {
			t.Errorf("summary = %q, want %q", action.Summary, want)
		}
		want := agent.Permission{Scope: "run this command: " + test.command, Preview: test.preview}
		if action.Permission == nil || *action.Permission != want {
			t.Errorf("permission = %+v, want %+v", action.Permission, want)
		}
	}
}

// Every process that a command starts ends with it, also when the command ignores the request to stop.
func TestRunCommandLeavesNoProcesses(t *testing.T) {
	tests := []struct {
		name, command string
		isInterrupted bool
	}{
		{"background process", "sleep 60 & echo $! > pid", false},
		{"interrupted", "sleep 60 & echo $! > pid; wait", true},
		{"interrupted but stubborn", "trap '' TERM; (while :; do sleep 0.1; done) & echo $! > pid; wait; wait", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			project, dir := newProject(t, nil)
			action, err := plan(t, RunCommand(project), map[string]any{"command": test.command})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := action.Run(ctx)
				done <- err
			}()

			pid := waitForPID(t, filepath.Join(dir, "pid"))
			if test.isInterrupted {
				cancel()
			}
			select {
			case err := <-done:
				if errors.Is(err, context.Canceled) != test.isInterrupted {
					t.Errorf("Run() error = %v, want context.Canceled: %t", err, test.isInterrupted)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("Run() doesn't return")
			}
			waitUntilGone(t, pid)
		})
	}
}

func waitForPID(t *testing.T, path string) int {
	t.Helper()
	for range 1000 {
		content, err := os.ReadFile(path)
		if err == nil && strings.HasSuffix(string(content), "\n") {
			pid, err := strconv.Atoi(strings.TrimSpace(string(content)))
			if err != nil {
				t.Fatal(err)
			}
			return pid
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the command doesn't start")
	return 0
}

func waitUntilGone(t *testing.T, pid int) {
	t.Helper()
	for range 500 {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("process %d is still running", pid)
}
