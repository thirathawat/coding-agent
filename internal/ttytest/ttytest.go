// Package ttytest runs programs in a pseudo-terminal for tests.
package ttytest

import (
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const timeout = 10 * time.Second

// Terminal is the user's side of a pseudo-terminal that runs a program.
type Terminal struct {
	control *os.File
	command *exec.Cmd

	mu     sync.Mutex
	output strings.Builder
	// read is the length of the output that WaitFor has already passed.
	read int
}

// Start runs a command as the session leader of a new terminal with 80 columns. The program is killed
// when the test ends.
func Start(t *testing.T, command *exec.Cmd) *Terminal {
	t.Helper()
	control, program := openPair(t)
	if err := unix.IoctlSetWinsize(int(program.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 24, Col: 80}); err != nil {
		t.Fatal(err)
	}
	command.Stdin, command.Stdout, command.Stderr = program, program, program
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	if err := program.Close(); err != nil {
		t.Fatal(err)
	}
	terminal := &Terminal{control: control, command: command}
	done := make(chan struct{})
	go func() {
		defer close(done)
		terminal.readOutput()
	}()
	t.Cleanup(func() {
		if command.ProcessState == nil {
			if err := command.Process.Kill(); err != nil {
				t.Error(err)
			}
			terminal.Wait(t)
		}
		if err := control.Close(); err != nil {
			t.Error(err)
		}
		<-done
	})
	return terminal
}

// openPair opens a new pseudo-terminal and returns the user's side and the program's side.
func openPair(t *testing.T) (control, program *os.File) {
	t.Helper()
	control, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	path, err := unlock(control)
	if err != nil {
		t.Fatal(err)
	}
	program, err = os.OpenFile(path, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	return control, program
}

// readOutput collects the output until the terminal closes, which systems report in different ways.
func (terminal *Terminal) readOutput() {
	buffer := make([]byte, 4096)
	for {
		n, err := terminal.control.Read(buffer)
		terminal.mu.Lock()
		terminal.output.Write(buffer[:n])
		terminal.mu.Unlock()
		if err != nil {
			return
		}
	}
}

// Type sends keys to the program.
func (terminal *Terminal) Type(t *testing.T, keys string) {
	t.Helper()
	if _, err := terminal.control.WriteString(keys); err != nil {
		t.Fatal(err)
	}
}

// WaitFor waits until the program writes text, and returns the output before it since the last call.
func (terminal *Terminal) WaitFor(t *testing.T, text string) string {
	t.Helper()
	for deadline := time.Now().Add(timeout); ; time.Sleep(5 * time.Millisecond) {
		terminal.mu.Lock()
		output := terminal.output.String()[terminal.read:]
		before, _, found := strings.Cut(output, text)
		if found {
			terminal.read += len(before) + len(text)
		}
		terminal.mu.Unlock()
		if found {
			return before
		}
		if time.Now().After(deadline) {
			t.Fatalf("the terminal never showed %q; it showed %q", text, output)
		}
	}
}

// Signal sends a signal to the program.
func (terminal *Terminal) Signal(t *testing.T, signal os.Signal) {
	t.Helper()
	if err := terminal.command.Process.Signal(signal); err != nil {
		t.Fatal(err)
	}
}

// Wait waits until the program ends and returns its exit status.
func (terminal *Terminal) Wait(t *testing.T) int {
	t.Helper()
	timer := time.AfterFunc(timeout, func() {
		if err := terminal.command.Process.Kill(); err == nil {
			t.Error("the program did not end")
		}
	})
	defer timer.Stop()
	if err := terminal.command.Wait(); err != nil && terminal.command.ProcessState == nil {
		t.Fatal(err)
	}
	return terminal.command.ProcessState.ExitCode()
}
