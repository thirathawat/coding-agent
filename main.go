// Command coding-agent is a coding assistant for the terminal.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/thirathawat/coding-agent/internal/agent"
	"github.com/thirathawat/coding-agent/internal/terminal"
	"github.com/thirathawat/coding-agent/internal/tool"
)

// The exit statuses of the command, apart from 0.
const (
	statusError       = 1
	statusUsage       = 2
	statusInterrupted = 130
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

// run runs the command and returns its exit status.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	stderr = terminal.Writer{Output: stderr}
	options, err := parseOptions(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		return statusUsage
	}

	err = answerPrompt(ctx, options, stdout, stderr)
	if ctx.Err() != nil {
		return statusInterrupted
	}
	if err != nil {
		fmt.Fprintf(stderr, "coding-agent: %v\n", err)
		return statusError
	}
	return 0
}

type options struct {
	prompt string
	model  string
}

// parseOptions reports errors to stderr itself.
func parseOptions(args []string, stderr io.Writer) (options, error) {
	var parsed options
	flags := flag.NewFlagSet("coding-agent", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&parsed.prompt, "p", "", "answer this `prompt` and exit")
	flags.StringVar(&parsed.model, "model", anthropic.ModelClaudeOpus5_6, "`ID` of the Claude model")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}

	var err error
	switch {
	case flags.NArg() > 0:
		err = fmt.Errorf("unexpected argument %q: put a prompt with spaces in quotation marks", flags.Arg(0))
	case strings.TrimSpace(parsed.prompt) == "":
		err = errors.New("the prompt is empty: set it with -p")
	}
	if err != nil {
		fmt.Fprintf(stderr, "coding-agent: %v\n", err)
	}
	return parsed, err
}

// answerPrompt writes the answer to stdout, and what the agent does to stderr.
func answerPrompt(ctx context.Context, options options, stdout, stderr io.Writer) error {
	dir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("find the current directory: %w", err)
	}
	project, err := tool.OpenProject(dir)
	if err != nil {
		return err
	}
	assistant := agent.Agent{
		Client:       anthropic.NewClient(),
		Model:        options.model,
		Instructions: instructions(dir),
		Tools:        []agent.Tool{tool.ReadFile(project), tool.FindFiles(project), tool.SearchText(project)},
		Observer:     progress{stderr},
	}
	answer, err := assistant.Send(ctx, options.prompt)
	var apiError *anthropic.Error
	if errors.As(err, &apiError) && apiError.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("%w\nSet the environment variable ANTHROPIC_API_KEY to a valid key", err)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, terminal.Printable(answer))
	return err
}

func instructions(dir string) string {
	return fmt.Sprintf(`You are a coding assistant that works in the user's terminal.

The project is in the directory %s, on %s. Paths can be relative to that directory.

Read the code that a change depends on before you make the change, and follow its conventions. Do what the user asks, without unrelated changes. After a change, run the project's own checks if there are any.

If the user declines an action, don't try to reach the same result in another way. Ask what to do instead.

Your answers are shown as plain text in a terminal, so keep them short and don't use Markdown tables or headings. Say what you changed and what you couldn't check. Answer in the language of the user.`, dir, runtime.GOOS)
}

// progress shows only the actions of the agent, because the answer is printed when it's complete.
type progress struct{ output io.Writer }

func (p progress) ShowText(string) {}

func (p progress) ShowCall(summary string) {
	fmt.Fprintf(p.output, "* %s\n", terminal.PrintableLine(summary))
}
