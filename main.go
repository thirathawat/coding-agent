// Command coding-agent is a coding assistant for the terminal.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/thirathawat/coding-agent/internal/agent"
	"github.com/thirathawat/coding-agent/internal/printable"
	"github.com/thirathawat/coding-agent/internal/skill"
	"github.com/thirathawat/coding-agent/internal/terminal"
	"github.com/thirathawat/coding-agent/internal/tool"
)

// The exit statuses of the command, apart from 0.
const (
	statusError       = 1
	statusUsage       = 2
	statusInterrupted = 130
)

// guidanceFile has the project's own instructions for coding agents.
const guidanceFile = "AGENTS.md"

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

// run runs the command and returns its exit status.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	stderr = printable.Writer{Output: stderr}
	log.SetOutput(stderr)
	options, err := parseOptions(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		return statusUsage
	}

	endSignals := []os.Signal{syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) {
		endSignals = append(endSignals, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(ctx, endSignals...)
	defer stop()
	if options.isInteractive {
		err = chat(ctx, options)
	} else {
		err = answerPrompt(ctx, options, stdout, stderr)
	}
	if errors.Is(err, context.Canceled) {
		return statusInterrupted
	}
	if err != nil {
		fmt.Fprintf(stderr, "coding-agent: %v\n", err)
		return statusError
	}
	return 0
}

type options struct {
	model string
	// isInteractive is set without a prompt in the arguments.
	isInteractive bool
	prompt        string
	// allowsAll lets the agent act without permission.
	allowsAll bool
}

// parseOptions reports errors to stderr itself.
func parseOptions(args []string, stderr io.Writer) (options, error) {
	parsed := options{isInteractive: true}
	flags := flag.NewFlagSet("coding-agent", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&parsed.prompt, "p", "", "answer this `prompt` and exit, instead of a conversation")
	flags.StringVar(&parsed.model, "model", anthropic.ModelClaudeOpus5_6, "`ID` of the Claude model")
	flags.BoolVar(&parsed.allowsAll, "yes", false, "with -p, change files and run commands without asking")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	flags.Visit(func(given *flag.Flag) {
		if given.Name == "p" {
			parsed.isInteractive = false
		}
	})

	var err error
	switch {
	case flags.NArg() > 0:
		err = fmt.Errorf("unexpected argument %q: put a prompt with spaces in quotation marks", flags.Arg(0))
	case !parsed.isInteractive && strings.TrimSpace(parsed.prompt) == "":
		err = errors.New("the prompt is empty")
	case parsed.isInteractive && parsed.allowsAll:
		err = errors.New("-yes only works with -p")
	}
	if err != nil {
		fmt.Fprintf(stderr, "coding-agent: %v\n", err)
	}
	return parsed, err
}

// answerPrompt writes the answer to stdout, and what the agent does to stderr.
func answerPrompt(ctx context.Context, options options, stdout, stderr io.Writer) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	workspace, err := openWorkspace()
	if err != nil {
		return err
	}
	if workspace.warning != nil {
		fmt.Fprintf(stderr, "coding-agent: %v\n", workspace.warning)
	}
	assistant := workspace.newAgent(options.model, progress{stderr, options.allowsAll})
	answer, err := assistant.Send(ctx, workspace.skills.Expand(options.prompt))
	if err != nil {
		return explain(err)
	}
	_, err = fmt.Fprintln(stdout, printable.Text(answer))
	return err
}

// chat answers the prompts that the user types, until the user ends the session.
func chat(ctx context.Context, options options) error {
	// Without this, an interrupt between two prompts would end the program.
	signal.Notify(make(chan os.Signal, 1), os.Interrupt)

	session, err := terminal.NewSession(os.Stdin, os.Stdout)
	if err != nil {
		return fmt.Errorf("%w\nSet a prompt with -p to work without a terminal", err)
	}
	workspace, err := openWorkspace()
	if err != nil {
		return err
	}
	assistant := workspace.newAgent(options.model, session)
	session.ShowMessage("Ask " + options.model + " about this project. Ctrl-C interrupts, and Ctrl-D quits.")
	if workspace.warning != nil {
		session.ShowMessage(workspace.warning.Error())
	}
	for {
		prompt, err := session.ReadPrompt(ctx)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		answerInSession(ctx, assistant, session, workspace.skills.Expand(prompt))
	}
}

// answerInSession shows an error instead of returning it, because the session continues.
func answerInSession(ctx context.Context, assistant *agent.Agent, session *terminal.Session, prompt string) {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	_, err := assistant.Send(ctx, prompt)
	switch {
	case errors.Is(err, context.Canceled):
		session.ShowMessage("Interrupted.")
	case err != nil:
		session.ShowMessage("Error: " + explain(err).Error())
	}
}

// workspace is what the agent knows about the project in the current directory.
type workspace struct {
	project tool.Project
	skills  skill.Skills
	// instructions tell Claude how to work in the project.
	instructions string
	// warning says which skills can't be used. It is nil if all of them work.
	warning error
}

func openWorkspace() (workspace, error) {
	dir, err := os.Getwd()
	if err != nil {
		return workspace{}, fmt.Errorf("find the current directory: %w", err)
	}
	project, err := tool.OpenProject(dir)
	if err != nil {
		return workspace{}, err
	}
	guidance, err := project.ReadText(guidanceFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return workspace{}, fmt.Errorf("read the instructions of the project: %w", err)
	}
	skills, warning := skill.Load(project)
	return workspace{
		project:      project,
		skills:       skills,
		instructions: instructions(dir, guidance, skills.Catalog()),
		warning:      warning,
	}, nil
}

func (w workspace) newAgent(model string, user agent.User) *agent.Agent {
	return &agent.Agent{
		Client:       anthropic.NewClient(),
		Model:        model,
		Instructions: w.instructions,
		Tools: []agent.Tool{
			tool.ReadFile(w.project), tool.FindFiles(w.project), tool.SearchText(w.project),
			tool.EditFile(w.project), tool.WriteFile(w.project), tool.RunCommand(w.project),
			w.skills.Tool(),
		},
		User: user,
	}
}

// explain adds what the user can do about an error.
func explain(err error) error {
	if apiError, ok := errors.AsType[*anthropic.Error](err); ok && apiError.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("%w\nSet the environment variable ANTHROPIC_API_KEY to a valid key", err)
	}
	return err
}

// instructions returns the instructions for Claude. guidance and catalog can be empty.
func instructions(dir, guidance, catalog string) string {
	text := fmt.Sprintf(`You are a coding assistant that works in the user's terminal.

The project is in the directory %s, on %s. Paths can be relative to that directory.

Read the code that a change depends on before you make the change, and follow its conventions. Do what the user asks, without unrelated changes. After a change, run the project's own checks if there are any.

If the user declines an action, don't try to reach the same result in another way. Ask what to do instead.

Your answers are shown as plain text in a terminal, so keep them short and don't use Markdown tables or headings. Say what you changed and what you couldn't check. Answer in the language of the user.`, dir, runtime.GOOS)
	if catalog != "" {
		text += "\n\nThe project has these skills. If one fits the task, load it with " + skill.ToolName + " before you start:\n\n" + catalog
	}
	if guidance != "" {
		text += "\n\nThe project has these instructions in " + guidanceFile + ":\n\n" + guidance
	}
	return text
}

// progress shows only the actions of the agent, because the answer is printed when it's complete. Nobody
// answers questions meanwhile.
type progress struct {
	output    io.Writer
	allowsAll bool
}

func (p progress) ShowWaiting() {}

func (p progress) ShowText(string) {}

func (p progress) ShowCall(summary string) {
	fmt.Fprintf(p.output, "* %s\n", printable.Line(summary))
}

func (p progress) Approve(_ context.Context, action agent.Action) (agent.Decision, error) {
	if p.allowsAll {
		return agent.AllowOnce, nil
	}
	fmt.Fprintf(p.output, "* Not allowed without -yes: %s\n", printable.Line(action.Summary))
	return agent.Deny, nil
}
