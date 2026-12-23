// Package agent lets Claude work on a task with tools.
package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// maxReplyTokens limits one reply, thinking included. It's the most that all current models accept.
const maxReplyTokens = 64_000

// User is the person that the agent works for.
type User interface {
	// ShowWaiting shows that Claude starts to work on a reply, which can take a while.
	ShowWaiting()
	// ShowText shows the next part of what Claude writes.
	ShowText(text string)
	// ShowCall shows the summary of an action that is about to run.
	ShowCall(summary string)
	// Approve asks whether an action with a permission may run. An error ends the work on the prompt.
	Approve(ctx context.Context, action Action) (Decision, error)
}

// Agent has a conversation with Claude and runs the tools that Claude asks for.
type Agent struct {
	Client anthropic.Client
	Model  string
	// Instructions tell Claude how to work. They apply to the whole conversation.
	Instructions string
	Tools        []Tool
	User         User

	conversation []anthropic.BetaMessageParam
	// allowedScopes are the permissions that the user gave for the session.
	allowedScopes []string
}

// Send adds a prompt to the conversation and returns the answer, after Claude used the tools that it needs.
//
// After an error, the conversation can continue: it keeps the prompt and the actions that ran. Only a prompt
// that Claude refuses is left out, together with the actions for it.
func (a *Agent) Send(ctx context.Context, prompt string) (string, error) {
	beforePrompt := len(a.conversation)
	a.conversation = append(a.conversation, anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(prompt)))
	for {
		reply, err := a.requestReply(ctx)
		if err != nil {
			return "", err
		}
		if reply.StopReason == anthropic.BetaStopReasonRefusal {
			a.conversation = a.conversation[:beforePrompt]
			return "", refusalError{reply.StopDetails.Explanation}
		}

		// The API rejects a conversation that has a message without content.
		if len(reply.Content) > 0 {
			a.conversation = append(a.conversation, reply.ToParam())
		}
		if calls := toolCalls(reply); len(calls) > 0 {
			if err := a.answerCalls(ctx, calls, reply.StopReason); err != nil {
				return "", err
			}
			continue
		}

		switch reply.StopReason {
		case anthropic.BetaStopReasonEndTurn:
			return text(reply), nil
		case anthropic.BetaStopReasonMaxTokens:
			return "", fmt.Errorf("the answer is too long: it was cut off after %d tokens", maxReplyTokens)
		default:
			return "", fmt.Errorf("the reply stopped early: %s", reply.StopReason)
		}
	}
}

// requestReply sends the conversation and shows the reply while it arrives.
func (a *Agent) requestReply(ctx context.Context) (anthropic.BetaMessage, error) {
	params := anthropic.BetaMessageNewParams{
		Model:        a.Model,
		MaxTokens:    maxReplyTokens,
		System:       []anthropic.BetaTextBlockParam{{Text: a.Instructions}},
		Messages:     a.conversation,
		CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
		// The API replaces a long conversation with a summary, which is a part of its reply.
		ContextManagement: anthropic.BetaContextManagementConfigParam{
			Edits: []anthropic.BetaContextManagementConfigEditUnionParam{
				{OfCompact20260112: &anthropic.BetaCompact20260112EditParam{}},
			},
		},
		Betas: []anthropic.AnthropicBeta{anthropic.AnthropicBetaCompact2026_01_12},
	}
	for _, tool := range a.Tools {
		params.Tools = append(params.Tools, tool.definition())
	}

	a.User.ShowWaiting()
	stream := a.Client.Beta.Messages.NewStreaming(ctx, params)
	defer stream.Close() //nolint:errcheck // Err already reports a reply that could not be read.
	var reply anthropic.BetaMessage
	for stream.Next() {
		event := stream.Current()
		if err := reply.Accumulate(event); err != nil {
			return anthropic.BetaMessage{}, fmt.Errorf("read the reply: %w", err)
		}
		if event.Type == "content_block_delta" && event.Delta.Type == "text_delta" {
			a.User.ShowText(event.Delta.Text)
		}
	}
	if err := errors.Join(ctx.Err(), stream.Err()); err != nil {
		return anthropic.BetaMessage{}, fmt.Errorf("ask Claude: %w", err)
	}
	if reply.StopReason == "" {
		return anthropic.BetaMessage{}, errors.New("ask Claude: the reply ended early")
	}
	return reply, nil
}

// answerCalls adds a result for each call to the conversation, because the API requires one even for a call
// that didn't run. It returns an error with context.Canceled if the user interrupted.
func (a *Agent) answerCalls(ctx context.Context, calls []anthropic.BetaToolUseBlock, stopReason anthropic.BetaStopReason) error {
	ctx, interrupt := context.WithCancelCause(ctx)
	defer interrupt(nil)
	var results []anthropic.BetaContentBlockParamUnion
	for _, call := range calls {
		var result string
		var err error
		switch {
		case stopReason != anthropic.BetaStopReasonToolUse:
			err = errors.New("the call didn't run, because the reply was cut off. Use smaller steps")
		case ctx.Err() != nil:
			err = errors.New("the call didn't run, because the user interrupted")
		default:
			result, err = a.runCall(ctx, call)
			if undecided, ok := errors.AsType[undecidedError](err); ok {
				interrupt(undecided)
			}
		}
		if err != nil {
			result = err.Error()
		}
		results = append(results, anthropic.NewBetaToolResultBlock(call.ID, result, err != nil))
	}
	a.conversation = append(a.conversation, anthropic.NewBetaUserMessage(results...))
	return errors.Join(ctx.Err(), context.Cause(ctx))
}

func (a *Agent) runCall(ctx context.Context, call anthropic.BetaToolUseBlock) (string, error) {
	i := slices.IndexFunc(a.Tools, func(tool Tool) bool { return tool.Name == call.Name })
	if i < 0 {
		return "", fmt.Errorf("there is no tool named %s", call.Name)
	}
	action, err := a.Tools[i].plan(json.RawMessage(call.JSON.Input.Raw()))
	if err != nil {
		return "", err
	}
	if err := a.checkPermission(ctx, action); err != nil {
		return "", err
	}
	a.User.ShowCall(action.Summary)
	return action.Run(ctx)
}

// checkPermission returns an error if the action may not run. It asks the user if necessary.
func (a *Agent) checkPermission(ctx context.Context, action Action) error {
	if action.Permission == nil || slices.Contains(a.allowedScopes, action.Permission.Scope) {
		return nil
	}
	decision, err := a.User.Approve(ctx, action)
	// The program can be told to end while the question is open.
	if err := cmp.Or(err, ctx.Err()); err != nil {
		return undecidedError{err}
	}
	switch decision {
	case AllowOnce:
		return nil
	case AllowSession:
		a.allowedScopes = append(a.allowedScopes, action.Permission.Scope)
		return nil
	default:
		return errors.New("the user didn't allow this")
	}
}

// undecidedError reports that a request for permission got no answer.
type undecidedError struct{ cause error }

func (e undecidedError) Error() string { return "ask for permission: " + e.cause.Error() }

func (e undecidedError) Unwrap() error { return e.cause }

// refusalError reports that Claude refused a prompt. It holds the explanation, which can be empty.
type refusalError struct{ explanation string }

func (e refusalError) Error() string {
	if e.explanation == "" {
		return "Claude refused the prompt"
	}
	return "Claude refused the prompt: " + e.explanation
}

func toolCalls(reply anthropic.BetaMessage) []anthropic.BetaToolUseBlock {
	var calls []anthropic.BetaToolUseBlock
	for _, block := range reply.Content {
		if call, ok := block.AsAny().(anthropic.BetaToolUseBlock); ok {
			calls = append(calls, call)
		}
	}
	return calls
}

func text(reply anthropic.BetaMessage) string {
	var text string
	for _, block := range reply.Content {
		if block.Type == "text" {
			text += block.Text
		}
	}
	return text
}
