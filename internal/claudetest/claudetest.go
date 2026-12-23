// Package claudetest runs a stand-in for the Claude API in tests.
package claudetest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// Reply is what the server answers to one request.
type Reply struct {
	// Summary replaces the conversation so far, like the API does with a long one.
	Summary string
	// Text is split into several parts, as in a real stream.
	Text      string
	ToolCalls []ToolCall
	// StopReason defaults to tool_use for a reply with tool calls, and otherwise to end_turn.
	StopReason string
	// Explanation says why Claude refuses, for the stop reason refusal.
	Explanation string
	// Status makes the server refuse the request with this HTTP status instead.
	Status int
	// Hang keeps the reply open after its content, until the client disconnects.
	Hang bool
	// IsCutShort ends the reply after its content, without the events that finish it.
	IsCutShort bool
}

// ToolCall asks the client to run a tool.
type ToolCall struct {
	ID, Name string
	// Input is the JSON text of the input, which doesn't have to be valid.
	Input string
}

// Request is the part of a request that tests look at.
type Request struct {
	Model     string    `json:"model"`
	MaxTokens int       `json:"max_tokens"`
	System    []Block   `json:"system"`
	Messages  []Message `json:"messages"`
	Tools     []struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		InputSchema map[string]any `json:"input_schema"`
	} `json:"tools"`
	CacheControl      map[string]any `json:"cache_control"`
	ContextManagement map[string]any `json:"context_management"`
	Header            http.Header    `json:"-"`
}

// Message is one message of the conversation.
type Message struct {
	Role    string  `json:"role"`
	Content []Block `json:"content"`
}

// Block is a part of a message. Which fields are set depends on its type.
type Block struct {
	Type      string `json:"type"`
	Text      string `json:"text"`
	ToolUseID string `json:"tool_use_id"`
	IsError   bool   `json:"is_error"`
	Content   Blocks `json:"content"`
}

// Blocks is the content of a block. The API also accepts a text instead of a list.
type Blocks []Block

// UnmarshalJSON reads a text as one block.
func (b *Blocks) UnmarshalJSON(data []byte) error {
	var text string
	if json.Unmarshal(data, &text) == nil {
		*b = Blocks{{Type: "text", Text: text}}
		return nil
	}
	return json.Unmarshal(data, (*[]Block)(b))
}

// Server answers requests with the replies that a test gives it, in order.
type Server struct {
	URL string

	mu       sync.Mutex
	replies  []Reply
	requests []Request
}

// NewServer starts a server that stops at the end of the test. A request after the last reply fails.
func NewServer(t *testing.T, replies ...Reply) *Server {
	t.Helper()
	s := &Server{replies: replies}
	server := httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(server.Close)
	s.URL = server.URL
	return s
}

// Requests returns the requests so far.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	reply, err := s.next(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if reply.Status != 0 {
		writeError(w, reply.Status, "refused by the test")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	stream(w, reply)
	if reply.Hang {
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		return
	}
	if !reply.IsCutShort {
		stop(w, reply)
	}
}

// next records the request and returns the reply for it.
func (s *Server) next(r *http.Request) (Reply, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return Reply{}, err
	}
	request := Request{Header: r.Header}
	if err := json.Unmarshal(body, &request); err != nil {
		return Reply{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, request)
	if len(s.requests) > len(s.replies) {
		return Reply{}, fmt.Errorf("the test has no reply for request %d", len(s.requests))
	}
	return s.replies[len(s.requests)-1], nil
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Should-Retry", "false")
	w.WriteHeader(status)
	writeJSON(w, map[string]any{
		"type":  "error",
		"error": map[string]any{"type": "invalid_request_error", "message": message},
	})
}

func stream(w io.Writer, reply Reply) {
	writeEvent(w, "message_start", map[string]any{"message": map[string]any{
		"id": "msg_test", "type": "message", "role": "assistant", "model": "test", "content": []any{},
		"usage": map[string]any{"input_tokens": 1, "output_tokens": 1},
	}})

	index := 0
	if reply.Summary != "" {
		start := map[string]any{"type": "compaction", "content": nil}
		writeEvent(w, "content_block_start", map[string]any{"index": index, "content_block": start})
		delta := map[string]any{"type": "compaction_delta", "content": reply.Summary}
		writeEvent(w, "content_block_delta", map[string]any{"index": index, "delta": delta})
		writeEvent(w, "content_block_stop", map[string]any{"index": index})
		index++
	}
	if reply.Text != "" {
		writeBlock(w, index, map[string]any{"type": "text", "text": ""}, "text_delta", "text", reply.Text)
		index++
	}
	for _, call := range reply.ToolCalls {
		start := map[string]any{"type": "tool_use", "id": call.ID, "name": call.Name, "input": map[string]any{}}
		writeBlock(w, index, start, "input_json_delta", "partial_json", call.Input)
		index++
	}
}

// writeBlock sends a content block, with its content in two parts.
func writeBlock(w io.Writer, index int, start map[string]any, deltaType, field, content string) {
	writeEvent(w, "content_block_start", map[string]any{"index": index, "content_block": start})
	runes := []rune(content)
	half := len(runes) / 2
	for _, part := range []string{string(runes[:half]), string(runes[half:])} {
		delta := map[string]any{"type": deltaType, field: part}
		writeEvent(w, "content_block_delta", map[string]any{"index": index, "delta": delta})
	}
	writeEvent(w, "content_block_stop", map[string]any{"index": index})
}

func stop(w io.Writer, reply Reply) {
	reason := reply.StopReason
	if reason == "" {
		reason = "end_turn"
		if len(reply.ToolCalls) > 0 {
			reason = "tool_use"
		}
	}
	delta := map[string]any{"stop_reason": reason}
	if reason == "refusal" {
		details := map[string]any{"type": "refusal", "category": nil, "explanation": nil}
		if reply.Explanation != "" {
			details["explanation"] = reply.Explanation
		}
		delta["stop_details"] = details
	}
	writeEvent(w, "message_delta", map[string]any{"delta": delta, "usage": map[string]any{"output_tokens": 2}})
	writeEvent(w, "message_stop", map[string]any{})
}

func writeEvent(w io.Writer, name string, event map[string]any) {
	event["type"] = name
	fmt.Fprintf(w, "event: %s\ndata: ", name)
	writeJSON(w, event)
	fmt.Fprint(w, "\n")
}

// writeJSON ignores errors, because a client can disconnect at any time.
func writeJSON(w io.Writer, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	fmt.Fprintf(w, "%s\n", data)
}
