package main

import (
	"encoding/json"
	"testing"
)

func parse(t *testing.T, raw string) *completion {
	t.Helper()
	var c completion
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatalf("the JSON does not parse: %v", err)
	}
	return &c
}

const streamReasoning = `{"choices":[{"index":0,"delta":{"reasoning_content":"The"},"finish_reason":null}]}`
const streamContent = `{"choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}]}`
const streamEmpty = `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`
const wholeAnswer = `{"choices":[{"message":{"role":"assistant","content":"hello from polystrata"}}],"usage":{"prompt_tokens":24,"completion_tokens":49}}`

func TestReplyCarriesReasoningContent(t *testing.T) {
	r := parse(t, streamReasoning).reply()
	if len(r.ChatDeltas) != 1 {
		t.Fatalf("a reasoning chunk needs one chat delta, got %d", len(r.ChatDeltas))
	}
	if got := r.ChatDeltas[0].ReasoningContent; got != "The" {
		t.Fatalf("reasoning_content must survive the forward: got %q", got)
	}
	if len(r.Message) != 0 {
		t.Fatalf("a reasoning-only chunk carries no message, got %q", r.Message)
	}
}

func TestReplyCarriesContent(t *testing.T) {
	r := parse(t, streamContent).reply()
	if len(r.ChatDeltas) != 1 || r.ChatDeltas[0].Content != "hello" {
		t.Fatalf("content must reach ChatDeltas: %+v", r.ChatDeltas)
	}
	if string(r.Message) != "hello" {
		t.Fatalf("message must stay for the non-streaming path: got %q", r.Message)
	}
}

func TestEmptyChunkIsSkipped(t *testing.T) {
	if !parse(t, streamEmpty).empty() {
		t.Fatal("a chunk with no text must be recognised as empty, else LocalAI renders a null chunk")
	}
	if parse(t, streamContent).empty() {
		t.Fatal("a chunk with content is not empty")
	}
	if parse(t, streamReasoning).empty() {
		t.Fatal("a chunk with reasoning is not empty")
	}
}

func TestWholeAnswerKeepsTheNonStreamingPath(t *testing.T) {
	c := parse(t, wholeAnswer)
	r := c.reply()
	if string(r.Message) != "hello from polystrata" {
		t.Fatalf("the non-streaming answer must keep its text: got %q", r.Message)
	}
	if r.Tokens != 49 || r.PromptTokens != 24 {
		t.Fatalf("usage must reach the reply: tokens %d prompt %d", r.Tokens, r.PromptTokens)
	}
	if len(r.ChatDeltas) != 1 || r.ChatDeltas[0].Content != "hello from polystrata" {
		t.Fatalf("the non-streaming reply also carries the delta: %+v", r.ChatDeltas)
	}
}

func TestToolCallsSurvive(t *testing.T) {
	raw := `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a","function":{"name":"get","arguments":"{}"}}]}}]}`
	r := parse(t, raw).reply()
	if len(r.ChatDeltas) != 1 || len(r.ChatDeltas[0].ToolCalls) != 1 {
		t.Fatalf("a tool call delta must be forwarded: %+v", r.ChatDeltas)
	}
	tc := r.ChatDeltas[0].ToolCalls[0]
	if tc.Id != "call_a" || tc.Name != "get" || tc.Arguments != "{}" {
		t.Fatalf("tool call fields: %+v", tc)
	}
}
