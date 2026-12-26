package terminal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/thirathawat/coding-agent/internal/agent"
	"github.com/thirathawat/coding-agent/internal/lineedit"
	"github.com/thirathawat/coding-agent/internal/printable"
)

// These sequences start and stop the mode in which the terminal marks pasted text.
const (
	startMarkingPaste = "\x1b[?2004h"
	stopMarkingPaste  = "\x1b[?2004l"
)

const (
	waitingText  = "Thinking..."
	eraseWaiting = "\r\x1b[K"
)

// Session is a conversation at the terminal.
type Session struct {
	input, output *os.File
	// normal has the modes from before the session.
	normal  modes
	history []string
	// isWaiting is set while the last row shows waitingText.
	isWaiting bool
	// isInRow is set after text without a line end.
	isInRow bool
}

// NewSession returns a session, or an error if input or output isn't a terminal.
func NewSession(input, output *os.File) (*Session, error) {
	normal, err := readModes(input)
	if err != nil {
		return nil, fmt.Errorf("the input isn't a terminal: %w", err)
	}
	if _, err := readModes(output); err != nil {
		return nil, fmt.Errorf("the output isn't a terminal: %w", err)
	}
	return &Session{input: input, output: output, normal: normal}, nil
}

// ReadPrompt returns the next prompt of the user, or io.EOF when the user ends the session. It skips empty
// lines and those that the user discards.
func (s *Session) ReadPrompt(ctx context.Context) (string, error) {
	for {
		s.ShowMessage("")
		prompt, err := s.readLine(ctx, "> ", s.history)
		if errors.Is(err, lineedit.ErrInterrupted) {
			continue
		}
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(prompt) != "" {
			s.history = append(s.history, prompt)
			return prompt, nil
		}
	}
}

// readLine reads a line in the modes for the line editor. What the user typed before that is discarded, so
// that it can't answer a question that the user hasn't seen.
func (s *Session) readLine(ctx context.Context, prompt string, history []string) (line string, err error) {
	if err := s.normal.raw().apply(s.input); err != nil {
		return "", err
	}
	fmt.Fprint(s.output, startMarkingPaste)
	defer func() {
		fmt.Fprint(s.output, stopMarkingPaste)
		err = errors.Join(err, s.normal.apply(s.input))
	}()
	editor := lineedit.Editor{
		Input:   keyboard{ctx, s.input},
		Output:  s.output,
		History: history,
		Size:    func() (int, int) { return size(s.output) },
	}
	return editor.ReadLine(prompt)
}

// ShowWaiting shows that Claude is working on a reply.
func (s *Session) ShowWaiting() {
	s.finishRow()
	fmt.Fprint(s.output, waitingText)
	s.isWaiting = true
}

// ShowText shows the next part of what Claude writes.
func (s *Session) ShowText(text string) {
	if text == "" {
		return
	}
	s.eraseWaiting()
	fmt.Fprint(s.output, printable.Text(text))
	s.isInRow = !strings.HasSuffix(text, "\n")
}

// ShowCall shows the summary of an action that is about to run.
func (s *Session) ShowCall(summary string) {
	s.ShowMessage("* " + printable.Line(summary))
}

// ShowMessage shows a text in rows of its own.
func (s *Session) ShowMessage(text string) {
	s.finishRow()
	fmt.Fprintln(s.output, printable.Text(text))
}

// Approve asks the user whether an action may run. Only a clear yes allows it.
func (s *Session) Approve(ctx context.Context, action agent.Action) (agent.Decision, error) {
	s.ShowMessage("\nClaude wants to: " + printable.Line(action.Summary))
	if preview := action.Permission.Preview; preview != "" {
		s.ShowMessage(strings.TrimSuffix(preview, "\n"))
	}
	s.ShowMessage("y = allow once, a = always in this session: " + printable.Line(action.Permission.Scope))
	answer, err := s.readLine(ctx, "Allow? [y/a/N] ", nil)
	if err != nil {
		return agent.Deny, err
	}
	switch strings.TrimSpace(answer) {
	case "y":
		return agent.AllowOnce, nil
	case "a":
		return agent.AllowSession, nil
	default:
		return agent.Deny, nil
	}
}

func (s *Session) eraseWaiting() {
	if s.isWaiting {
		fmt.Fprint(s.output, eraseWaiting)
		s.isWaiting = false
	}
}

// finishRow makes sure that the next output starts in an empty row.
func (s *Session) finishRow() {
	s.eraseWaiting()
	if s.isInRow {
		fmt.Fprintln(s.output)
		s.isInRow = false
	}
}
