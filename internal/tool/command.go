package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/thirathawat/coding-agent/internal/agent"
)

const (
	defaultTimeoutSeconds = 120
	maxTimeoutSeconds     = 600
	// stopDelay is how long a command can clean up after the request to stop.
	stopDelay = 2 * time.Second
)

// RunCommand returns the tool that runs commands in the shell.
func RunCommand(project Project) agent.Tool {
	return agent.Tool{
		Name: "run_command",
		Description: "Run a command with bash in the directory of the project, and return its output. " +
			"The command has no input and no terminal. Each call starts a new shell. " +
			"Background processes are stopped when the command ends.",
		Parameters: []agent.Parameter{
			{Name: "command", Type: agent.String, Description: "Command to run", IsRequired: true},
			{
				Name: "timeout_seconds",
				Type: agent.Integer,
				Description: fmt.Sprintf("After how many seconds to stop the command. The default is %d, and the maximum is %d",
					defaultTimeoutSeconds, maxTimeoutSeconds),
			},
		},
		Plan: func(input json.RawMessage) (agent.Action, error) {
			arguments := struct {
				Command        string `json:"command"`
				TimeoutSeconds int    `json:"timeout_seconds"`
			}{TimeoutSeconds: defaultTimeoutSeconds}
			if err := json.Unmarshal(input, &arguments); err != nil {
				return agent.Action{}, err
			}
			if strings.TrimSpace(arguments.Command) == "" {
				return agent.Action{}, errors.New("the command is empty")
			}
			if arguments.TimeoutSeconds < 1 || arguments.TimeoutSeconds > maxTimeoutSeconds {
				return agent.Action{}, fmt.Errorf("timeout_seconds must be from 1 to %d", maxTimeoutSeconds)
			}

			permission := agent.Permission{Scope: "run this command: " + arguments.Command}
			if strings.Contains(arguments.Command, "\n") {
				permission.Preview = arguments.Command
			}
			return agent.Action{
				Summary:    "Run " + arguments.Command,
				Permission: &permission,
				Run: func(ctx context.Context) (string, error) {
					return project.runCommand(ctx, arguments.Command, time.Duration(arguments.TimeoutSeconds)*time.Second)
				},
			}, nil
		},
	}
}

func (p Project) runCommand(ctx context.Context, line string, timeout time.Duration) (string, error) {
	limited, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var output limitedOutput
	command := exec.CommandContext(limited, "bash", "-c", line)
	command.Dir = p.root
	command.Stdout = &output
	command.Stderr = &output
	// In a session of its own, the command can't read from the user's terminal. All its processes can be stopped
	// together, except for those that leave its process group.
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGTERM) }
	command.WaitDelay = stopDelay
	if err := command.Start(); err != nil {
		return "", err
	}
	err := command.Wait()
	// This stops processes in the background. It fails if there are none, which depends on the system.
	//nolint:errcheck // There is nothing else to try, and the output of the command is still useful.
	syscall.Kill(-command.Process.Pid, syscall.SIGKILL)

	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case limited.Err() != nil:
		return "", fmt.Errorf("%s[stopped after %v. Set timeout_seconds for a longer command]", output.withFinalNewline(), timeout)
	case errors.As(err, &exit):
		return "", fmt.Errorf("%s[%v]", output.withFinalNewline(), exit)
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		return "", err
	}
	if text := output.String(); text != "" {
		return text, nil
	}
	return "The command succeeded without output.", nil
}
