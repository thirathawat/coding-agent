package agent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/thirathawat/coding-agent/internal/claudetest"
)

var errNoAnswer = errors.New("nobody answers")

// recorder keeps what the agent shows to the user.
type recorder struct {
	text  strings.Builder
	calls []string
	// waits counts how often Claude started to work on a reply.
	waits int
	// onCall runs when a tool call starts.
	onCall func()
	// decisions are the answers to requests for permission, in order.
	decisions []Decision
	// asked has the summaries of the actions that needed an answer.
	asked []string
}

func (r *recorder) ShowWaiting() { r.waits++ }

func (r *recorder) ShowText(text string) { r.text.WriteString(text) }

func (r *recorder) ShowCall(summary string) {
	r.calls = append(r.calls, summary)
	if r.onCall != nil {
		r.onCall()
	}
}

func (r *recorder) Approve(_ context.Context, action Action) (Decision, error) {
	r.asked = append(r.asked, action.Summary)
	if len(r.decisions) == 0 {
		return Deny, errNoAnswer
	}
	decision := r.decisions[0]
	r.decisions = r.decisions[1:]
	return decision, nil
}

// greetTool greets the name in its input, and fails for the name "nobody".
func greetTool() Tool {
	return Tool{
		Name:        "greet",
		Description: "Greet a person",
		Parameters:  []Parameter{{Name: "name", Type: String, Description: "Who to greet", IsRequired: true}},
		Plan: func(input json.RawMessage) (Action, error) {
			var arguments struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(input, &arguments); err != nil {
				return Action{}, err
			}
			return Action{
				Summary: "Greet " + arguments.Name,
				Run: func(ctx context.Context) (string, error) {
					if err := ctx.Err(); err != nil {
						return "", err
					}
					if arguments.Name == "nobody" {
						return "", errors.New("nobody is there")
					}
					return "Hello, " + arguments.Name, nil
				},
			}, nil
		},
	}
}

func newAgent(server *claudetest.Server, user User) *Agent {
	return &Agent{
		Client: anthropic.NewClient(
			option.WithoutEnvironmentDefaults(), option.WithAPIKey("test"), option.WithBaseURL(server.URL)),
		Model:        "test-model",
		Instructions: "Be brief.",
		Tools:        []Tool{greetTool()},
		User:         user,
	}
}

func call(id, name string) claudetest.ToolCall {
	return claudetest.ToolCall{ID: id, Name: "greet", Input: `{"name":"` + name + `"}`}
}

// toolResults returns the results in the last message of a request, as "id: text" with a ! before errors.
func toolResults(t *testing.T, request claudetest.Request) []string {
	t.Helper()
	var results []string
	for _, block := range request.Messages[len(request.Messages)-1].Content {
		if block.Type != "tool_result" {
			continue
		}
		result := block.ToolUseID + ": " + block.Content[0].Text
		if block.IsError {
			result = "!" + result
		}
		results = append(results, result)
	}
	return results
}

func roles(request claudetest.Request) string {
	var names []string
	for _, message := range request.Messages {
		names = append(names, message.Role)
	}
	return strings.Join(names, " ")
}

func TestSendStreamsTheAnswer(t *testing.T) {
	server := claudetest.NewServer(t, claudetest.Reply{Text: "สวัสดี there"})
	shown := &recorder{}

	answer, err := newAgent(server, shown).Send(t.Context(), "hi")
	if err != nil {
		t.Fatal(err)
	}
	if want := "สวัสดี there"; answer != want || shown.text.String() != want {
		t.Errorf("Send() = %q and showed %q, want %q", answer, shown.text.String(), want)
	}
}

func TestSendDescribesTheTask(t *testing.T) {
	server := claudetest.NewServer(t, claudetest.Reply{Text: "ok"})
	if _, err := newAgent(server, &recorder{}).Send(t.Context(), "hi"); err != nil {
		t.Fatal(err)
	}

	request := server.Requests()[0]
	if request.Model != "test-model" {
		t.Errorf("model = %q, want test-model", request.Model)
	}
	if request.MaxTokens != 64_000 {
		t.Errorf("max_tokens = %d, want 64000", request.MaxTokens)
	}
	if len(request.System) != 1 || request.System[0].Text != "Be brief." {
		t.Errorf("system = %+v, want the instructions", request.System)
	}
	if got := request.Messages[0].Content[0].Text; got != "hi" {
		t.Errorf("prompt = %q, want hi", got)
	}
	if request.CacheControl["type"] != "ephemeral" {
		t.Errorf("cache_control = %v, want ephemeral", request.CacheControl)
	}
	wantSchema := map[string]any{
		"type":       "object",
		"properties": map[string]any{"name": map[string]any{"type": "string", "description": "Who to greet"}},
		"required":   []any{"name"},
	}
	if len(request.Tools) != 1 || request.Tools[0].Name != "greet" ||
		request.Tools[0].Description != "Greet a person" || !reflect.DeepEqual(request.Tools[0].InputSchema, wantSchema) {
		t.Errorf("tools = %+v, want greet with schema %v", request.Tools, wantSchema)
	}
}

func TestSendRunsTools(t *testing.T) {
	tests := []struct {
		name        string
		calls       []claudetest.ToolCall
		wantResults []string
		wantShown   []string
	}{
		{
			name:        "several calls",
			calls:       []claudetest.ToolCall{call("a", "Ann"), call("b", "Bo")},
			wantResults: []string{"a: Hello, Ann", "b: Hello, Bo"},
			wantShown:   []string{"Greet Ann", "Greet Bo"},
		},
		{
			name:        "failure",
			calls:       []claudetest.ToolCall{call("a", "nobody"), call("b", "Bo")},
			wantResults: []string{"!a: nobody is there", "b: Hello, Bo"},
			wantShown:   []string{"Greet nobody", "Greet Bo"},
		},
		{
			name:        "unknown tool",
			calls:       []claudetest.ToolCall{{ID: "a", Name: "fly", Input: "{}"}},
			wantResults: []string{"!a: there is no tool named fly"},
		},
		{
			name:        "missing parameter",
			calls:       []claudetest.ToolCall{{ID: "a", Name: "greet", Input: "{}"}},
			wantResults: []string{"!a: the parameter name is missing"},
		},
		{
			name:        "null parameter",
			calls:       []claudetest.ToolCall{{ID: "a", Name: "greet", Input: `{"name":null}`}},
			wantResults: []string{"!a: the parameter name is missing"},
		},
		{
			name:        "call without input",
			calls:       []claudetest.ToolCall{{ID: "a", Name: "greet", Input: ""}},
			wantResults: []string{"!a: the parameter name is missing"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := claudetest.NewServer(t,
				claudetest.Reply{Text: "Let me see.", ToolCalls: test.calls}, claudetest.Reply{Text: "Done."})
			shown := &recorder{}

			answer, err := newAgent(server, shown).Send(t.Context(), "greet them")
			if err != nil {
				t.Fatal(err)
			}
			if answer != "Done." {
				t.Errorf("Send() = %q, want only the last reply", answer)
			}
			request := server.Requests()[1]
			if got := toolResults(t, request); !reflect.DeepEqual(got, test.wantResults) {
				t.Errorf("results = %q, want %q", got, test.wantResults)
			}
			if got := roles(request); got != "user assistant user" {
				t.Errorf("roles = %s, want user assistant user", got)
			}
			if !reflect.DeepEqual(shown.calls, test.wantShown) {
				t.Errorf("shown calls = %q, want %q", shown.calls, test.wantShown)
			}
		})
	}
}

func TestSendContinuesTheConversation(t *testing.T) {
	server := claudetest.NewServer(t, claudetest.Reply{Text: "one"}, claudetest.Reply{Text: "two"})
	a := newAgent(server, &recorder{})
	for _, prompt := range []string{"first", "second"} {
		if _, err := a.Send(t.Context(), prompt); err != nil {
			t.Fatal(err)
		}
	}

	request := server.Requests()[1]
	if got := roles(request); got != "user assistant user" {
		t.Fatalf("roles = %s, want user assistant user", got)
	}
	if got := request.Messages[1].Content[0].Text; got != "one" {
		t.Errorf("earlier answer = %q, want one", got)
	}
}

// A call that the token limit cut off can look complete, so it must not run.
func TestSendDoesNotRunCutOffCalls(t *testing.T) {
	server := claudetest.NewServer(t,
		claudetest.Reply{ToolCalls: []claudetest.ToolCall{call("a", "Ann")}, StopReason: "max_tokens"},
		claudetest.Reply{Text: "Done."})
	shown := &recorder{}

	if _, err := newAgent(server, shown).Send(t.Context(), "greet Ann"); err != nil {
		t.Fatal(err)
	}
	if len(shown.calls) > 0 {
		t.Errorf("shown calls = %q, want none", shown.calls)
	}
	got := toolResults(t, server.Requests()[1])
	if len(got) != 1 || !strings.HasPrefix(got[0], "!a: ") || !strings.Contains(got[0], "cut off") {
		t.Errorf("results = %q, want an error that says that the call was cut off", got)
	}
}

func TestSendReportsUnfinishedReplies(t *testing.T) {
	tests := []struct {
		name      string
		reply     claudetest.Reply
		wantError string
	}{
		{
			"token limit", claudetest.Reply{StopReason: "max_tokens"},
			"the answer is too long: it was cut off after 64000 tokens",
		},
		{
			"refusal", claudetest.Reply{StopReason: "refusal", Explanation: "Not allowed."},
			"Claude refused the prompt: Not allowed.",
		},
		{"refusal without a reason", claudetest.Reply{StopReason: "refusal"}, "Claude refused the prompt"},
		{
			"other reason", claudetest.Reply{StopReason: "model_context_window_exceeded"},
			"the reply stopped early: model_context_window_exceeded",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			test.reply.Text = "partial"
			server := claudetest.NewServer(t, test.reply)
			_, err := newAgent(server, &recorder{}).Send(t.Context(), "hi")
			if err == nil || err.Error() != test.wantError {
				t.Errorf("Send() error = %v, want %q", err, test.wantError)
			}
		})
	}
}

// The API rejects a message without content.
func TestSendAfterEmptyReply(t *testing.T) {
	for _, stopReason := range []string{"end_turn", "max_tokens"} {
		t.Run(stopReason, func(t *testing.T) {
			server := claudetest.NewServer(t, claudetest.Reply{StopReason: stopReason}, claudetest.Reply{Text: "ok"})
			a := newAgent(server, &recorder{})
			if _, err := a.Send(t.Context(), "hi"); (err != nil) != (stopReason == "max_tokens") {
				t.Fatalf("Send() error = %v", err)
			}
			if _, err := a.Send(t.Context(), "go on"); err != nil {
				t.Fatal(err)
			}
			if got := roles(server.Requests()[1]); got != "user user" {
				t.Errorf("roles = %s, want both prompts without the empty reply", got)
			}
		})
	}
}

func TestSendReportsBrokenConnections(t *testing.T) {
	server := claudetest.NewServer(t, claudetest.Reply{Text: "partial", IsCutShort: true}, claudetest.Reply{Text: "ok"})
	a := newAgent(server, &recorder{})
	if _, err := a.Send(t.Context(), "hi"); err == nil || !strings.Contains(err.Error(), "ended early") {
		t.Fatalf("Send() error = %v, want one that says that the reply ended early", err)
	}
	if _, err := a.Send(t.Context(), "go on"); err != nil {
		t.Fatal(err)
	}
	if got := roles(server.Requests()[1]); got != "user user" {
		t.Errorf("roles = %s, want both prompts without the partial reply", got)
	}
}

// Claude would refuse the next prompt too if the refused one stayed in the conversation.
func TestSendForgetsRefusedPrompts(t *testing.T) {
	server := claudetest.NewServer(t,
		claudetest.Reply{Text: "one"},
		claudetest.Reply{ToolCalls: []claudetest.ToolCall{call("a", "Ann")}},
		claudetest.Reply{Text: "partial", StopReason: "refusal"},
		claudetest.Reply{Text: "two"})
	a := newAgent(server, &recorder{})
	if _, err := a.Send(t.Context(), "first"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Send(t.Context(), "refused"); err == nil {
		t.Fatal("Send() of a refused prompt has no error")
	}
	if _, err := a.Send(t.Context(), "second"); err != nil {
		t.Fatal(err)
	}

	request := server.Requests()[3]
	if got := roles(request); got != "user assistant user" {
		t.Errorf("roles = %s, want user assistant user", got)
	}
	if got := request.Messages[2].Content[0].Text; got != "second" {
		t.Errorf("last prompt = %q, want second", got)
	}
}

func TestSendAfterFailedRequest(t *testing.T) {
	server := claudetest.NewServer(t,
		claudetest.Reply{ToolCalls: []claudetest.ToolCall{call("a", "Ann")}},
		claudetest.Reply{Status: 500},
		claudetest.Reply{Text: "ok"})
	a := newAgent(server, &recorder{})
	_, err := a.Send(t.Context(), "greet Ann")
	var apiError *anthropic.Error
	if !errors.As(err, &apiError) || apiError.StatusCode != 500 {
		t.Fatalf("Send() error = %v, want status 500", err)
	}
	if _, err := a.Send(t.Context(), "try again"); err != nil {
		t.Fatal(err)
	}

	request := server.Requests()[2]
	if got := roles(request); got != "user assistant user user" {
		t.Errorf("roles = %s, want the finished call and both prompts", got)
	}
}

func TestSendInterruptedDuringTools(t *testing.T) {
	server := claudetest.NewServer(t,
		claudetest.Reply{ToolCalls: []claudetest.ToolCall{call("a", "Ann"), call("b", "Bo")}},
		claudetest.Reply{Text: "ok"})
	ctx, cancel := context.WithCancel(t.Context())
	shown := &recorder{onCall: cancel}
	a := newAgent(server, shown)
	if _, err := a.Send(ctx, "greet them"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Send() error = %v, want context.Canceled", err)
	}
	if len(shown.calls) != 1 {
		t.Errorf("shown calls = %q, want only the one that was interrupted", shown.calls)
	}
	if _, err := a.Send(t.Context(), "go on"); err != nil {
		t.Fatal(err)
	}

	// The API rejects a conversation in which a tool call has no result.
	results := server.Requests()[1].Messages[2].Content
	if len(results) != 2 || !results[0].IsError || !results[1].IsError {
		t.Errorf("results = %+v, want an error for each call", results)
	}
}

func TestSendInterruptedDuringReply(t *testing.T) {
	server := claudetest.NewServer(t, claudetest.Reply{Text: "partial", Hang: true}, claudetest.Reply{Text: "ok"})
	ctx, cancel := context.WithCancel(t.Context())
	a := newAgent(server, &cancelOnText{cancel: cancel})
	if _, err := a.Send(ctx, "hi"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Send() error = %v, want context.Canceled", err)
	}
	a.User = &recorder{}
	if _, err := a.Send(t.Context(), "go on"); err != nil {
		t.Fatal(err)
	}
	if got := roles(server.Requests()[1]); got != "user user" {
		t.Errorf("roles = %s, want both prompts without the partial reply", got)
	}
}

type cancelOnText struct {
	recorder
	cancel context.CancelFunc
}

func (c *cancelOnText) ShowText(string) { c.cancel() }

// permissionAgent has the greet tool, which needs a permission of its own for each first letter.
func permissionAgent(server *claudetest.Server, user User) *Agent {
	assistant := newAgent(server, user)
	planGreeting := assistant.Tools[0].Plan
	assistant.Tools[0].Plan = func(input json.RawMessage) (Action, error) {
		action, err := planGreeting(input)
		name := strings.TrimPrefix(action.Summary, "Greet ")
		action.Permission = &Permission{Scope: "greet " + name[:1]}
		return action, err
	}
	return assistant
}

func TestSendAsksForPermission(t *testing.T) {
	server := claudetest.NewServer(t,
		claudetest.Reply{ToolCalls: []claudetest.ToolCall{
			call("1", "Ann"), call("2", "Ann"), call("3", "Amy"), call("4", "Bob"), call("5", "Ben"),
		}},
		claudetest.Reply{Text: "ok"},
		claudetest.Reply{ToolCalls: []claudetest.ToolCall{call("6", "Abe")}},
		claudetest.Reply{Text: "ok"})
	user := &recorder{decisions: []Decision{AllowOnce, AllowSession, Deny, AllowOnce}}
	assistant := permissionAgent(server, user)

	for range 2 {
		if _, err := assistant.Send(t.Context(), "Greet them"); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"Greet Ann", "Greet Ann", "Greet Bob", "Greet Ben"}; !reflect.DeepEqual(user.asked, want) {
		t.Errorf("asked for %q, want %q", user.asked, want)
	}
	if want := []string{"Greet Ann", "Greet Ann", "Greet Amy", "Greet Ben", "Greet Abe"}; !reflect.DeepEqual(user.calls, want) {
		t.Errorf("calls = %q, want %q", user.calls, want)
	}
	want := []string{
		"1: Hello, Ann", "2: Hello, Ann", "3: Hello, Amy", "!4: the user didn't allow this", "5: Hello, Ben",
	}
	if got := toolResults(t, server.Requests()[1]); !reflect.DeepEqual(got, want) {
		t.Errorf("results = %q, want %q", got, want)
	}
}

// The user can leave the question open, for example with Ctrl-C. That ends the turn.
func TestSendWithoutDecision(t *testing.T) {
	server := claudetest.NewServer(t,
		claudetest.Reply{ToolCalls: []claudetest.ToolCall{call("1", "Ann"), call("2", "Bob")}},
		claudetest.Reply{Text: "ok"})
	user := &recorder{}
	assistant := permissionAgent(server, user)
	if _, err := assistant.Send(t.Context(), "Greet them"); !errors.Is(err, errNoAnswer) || !errors.Is(err, context.Canceled) {
		t.Errorf("Send() error = %v, want %v and %v", err, errNoAnswer, context.Canceled)
	}
	if len(user.asked) != 1 || len(user.calls) > 0 {
		t.Errorf("asked for %q and ran %q, want one question and no call", user.asked, user.calls)
	}

	if _, err := assistant.Send(t.Context(), "go on"); err != nil {
		t.Fatal(err)
	}
	request := server.Requests()[1]
	request.Messages = request.Messages[:3]
	want := []string{
		"!1: ask for permission: nobody answers",
		"!2: the call didn't run, because the user interrupted",
	}
	if got := toolResults(t, request); !reflect.DeepEqual(got, want) {
		t.Errorf("results = %q, want %q", got, want)
	}
}

func TestSendKeepsSummary(t *testing.T) {
	server := claudetest.NewServer(t,
		claudetest.Reply{Summary: "We said hi.", Text: "hello"}, claudetest.Reply{Text: "ok"})
	user := &recorder{}
	assistant := newAgent(server, user)
	answer, err := assistant.Send(t.Context(), "hi")
	if err != nil || answer != "hello" || user.text.String() != "hello" {
		t.Fatalf("Send() = %q, %v and showed %q, want hello without the summary", answer, err, user.text.String())
	}
	if _, err := assistant.Send(t.Context(), "go on"); err != nil {
		t.Fatal(err)
	}

	request := server.Requests()[1]
	want := map[string]any{"edits": []any{map[string]any{"type": "compact_20260112"}}}
	if !reflect.DeepEqual(request.ContextManagement, want) {
		t.Errorf("context_management = %v, want %v", request.ContextManagement, want)
	}
	if got := request.Header.Get("Anthropic-Beta"); !strings.Contains(got, "compact-2026-01-12") {
		t.Errorf("beta header = %q, want the one of the summaries", got)
	}
	if block := request.Messages[1].Content[0]; block.Type != "compaction" || block.Content[0].Text != "We said hi." {
		t.Errorf("first block of the reply = %+v, want the summary", block)
	}
	if user.waits != 2 {
		t.Errorf("waits = %d, want 2", user.waits)
	}
}

// The program can be told to end while the question is open.
func TestSendInterruptedDuringQuestion(t *testing.T) {
	server := claudetest.NewServer(t, claudetest.Reply{ToolCalls: []claudetest.ToolCall{call("1", "Ann")}})
	ctx, cancel := context.WithCancel(t.Context())
	user := &cancelOnQuestion{cancel: cancel}
	if _, err := permissionAgent(server, user).Send(ctx, "Greet Ann"); !errors.Is(err, context.Canceled) {
		t.Errorf("Send() error = %v, want context.Canceled", err)
	}
	if len(user.calls) > 0 {
		t.Errorf("calls = %q, want none", user.calls)
	}
}

type cancelOnQuestion struct {
	recorder
	cancel context.CancelFunc
}

func (c *cancelOnQuestion) Approve(context.Context, Action) (Decision, error) {
	c.cancel()
	return AllowOnce, nil
}
