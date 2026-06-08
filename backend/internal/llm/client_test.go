package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// --- NewClient / apiType detection ---

func TestNewClientDetectsAPIType(t *testing.T) {
	cases := []struct {
		baseURL string
		anthro  bool
	}{
		{"https://api.anthropic.com", true},
		{"https://api.anthropic.com/v1", true},
		{"https://open.bigmodel.cn/api/anthropic", true},
		{"https://api.openai.com", false},
		{"https://ark.cn-beijing.volces.com/api/v3", false},
		{"https://api.deepseek.com", false},
	}
	for _, tc := range cases {
		c := NewClient("key", "model", tc.baseURL, 1024, 0.5)
		if c.isAnthropic() != tc.anthro {
			t.Errorf("baseURL=%q: isAnthropic=%v, want %v", tc.baseURL, c.isAnthropic(), tc.anthro)
		}
	}
}

func TestNewClientTrimsTrailingSlash(t *testing.T) {
	c := NewClient("k", "m", "https://api.example.com/", 1, 0)
	if c.baseURL != "https://api.example.com" {
		t.Errorf("baseURL = %q, want trailing slash stripped", c.baseURL)
	}
}

// --- Chat (OpenAI path) ---

func TestChatOpenAISuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path = %q, want /chat/completions", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); !strings.HasPrefix(got, "Bearer ") {
			t.Errorf("Authorization = %q, want Bearer ...", got)
		}
		var req ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		if req.Model != "gpt-test" {
			t.Errorf("model = %q, want gpt-test", req.Model)
		}
		if len(req.Messages) != 2 {
			t.Fatalf("messages len = %d, want 2", len(req.Messages))
		}
		if req.Messages[0].Role != "system" || req.Messages[1].Role != "user" {
			t.Errorf("message roles = %q,%q", req.Messages[0].Role, req.Messages[1].Role)
		}

		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{
			"id":"1","object":"chat.completion","created":1,"model":"gpt-test",
			"choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}
		}`)
	}))
	defer server.Close()

	c := NewClient("k", "gpt-test", server.URL, 100, 0.5)
	text, usage, err := c.Chat("hi", "be helpful")
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if text != "hello" {
		t.Errorf("text = %q, want hello", text)
	}
	if usage == nil || usage.TotalTokens != 15 || usage.PromptTokens != 10 || usage.CompletionTokens != 5 {
		t.Errorf("usage = %+v, want 10/5/15", usage)
	}
}

func TestChatOpenAINoChoices(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[],"usage":{}}`)
	}))
	defer server.Close()

	c := NewClient("k", "m", server.URL, 100, 0)
	_, _, err := c.Chat("hi", "")
	if err == nil || !strings.Contains(err.Error(), "no choices") {
		t.Fatalf("expected 'no choices' error, got %v", err)
	}
}

func TestChatOpenAIHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":"rate limited"}`)
	}))
	defer server.Close()

	c := NewClient("k", "m", server.URL, 100, 0)
	_, _, err := c.Chat("hi", "")
	if err == nil {
		t.Fatal("expected error for 429")
	}
	apiErr, ok := err.(*APIError)
	if !ok {
		t.Fatalf("error type = %T, want *APIError", err)
	}
	if apiErr.StatusCode != 429 {
		t.Errorf("StatusCode = %d, want 429", apiErr.StatusCode)
	}
	if !strings.Contains(apiErr.Message, "rate limited") {
		t.Errorf("Message = %q", apiErr.Message)
	}
}

// --- Chat (Anthropic path) ---

// newTestAnthropicClient constructs a Client pointing at the given test server
// but with apiType forcibly set to Anthropic (since httptest URLs don't contain
// the word "anthropic" that NewClient's heuristic looks for).
func newTestAnthropicClient(server *httptest.Server, model string) *Client {
	return &Client{
		apiKey:      "ak",
		model:       model,
		baseURL:     server.URL,
		maxTokens:   100,
		temperature: 0,
		httpClient:  server.Client(),
		apiType:     apiTypeAnthropic,
	}
}

func TestChatAnthropicSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %q, want /v1/messages", r.URL.Path)
		}
		if got := r.Header.Get("x-api-key"); got != "ak" {
			t.Errorf("x-api-key = %q, want ak", got)
		}
		if got := r.Header.Get("anthropic-version"); got != "2023-06-01" {
			t.Errorf("anthropic-version = %q, want 2023-06-01", got)
		}
		// Body shape: messages + system + tools
		body, _ := io.ReadAll(r.Body)
		var req map[string]interface{}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		if req["model"] != "claude-test" {
			t.Errorf("model = %v", req["model"])
		}

		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{
			"id":"1","type":"message","role":"assistant",
			"content":[
				{"type":"text","text":"hello "},
				{"type":"text","text":"world"}
			],
			"model":"claude-test","stop_reason":"end_turn",
			"usage":{"input_tokens":8,"output_tokens":3}
		}`)
	}))
	defer server.Close()

	c := newTestAnthropicClient(server, "claude-test")
	text, usage, err := c.Chat("hi", "be helpful")
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	// Two text blocks should be concatenated
	if text != "hello world" {
		t.Errorf("text = %q, want %q", text, "hello world")
	}
	if usage == nil || usage.PromptTokens != 8 || usage.CompletionTokens != 3 || usage.TotalTokens != 11 {
		t.Errorf("usage = %+v, want 8/3/11", usage)
	}
}

// --- ChatStream (OpenAI SSE) ---

func TestChatStreamOpenAI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`data: {"choices":[{"delta":{"content":"hel"}}]}` + "\n\n",
			`data: {"choices":[{"delta":{"content":"lo"}}]}` + "\n\n",
			`data: {"choices":[{"delta":{"content":"!"}}],"usage":{"prompt_tokens":2,"completion_tokens":1,"total_tokens":3}}` + "\n\n",
			`data: [DONE]` + "\n\n",
		}
		for _, c := range chunks {
			fmt.Fprint(w, c)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer server.Close()

	c := NewClient("k", "m", server.URL, 100, 0)

	var got []string
	cb := func(chunk string) bool {
		got = append(got, chunk)
		return true
	}
	text, usage, err := c.ChatStream("hi", "", cb)
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	if text != "hello!" {
		t.Errorf("text = %q, want hello!", text)
	}
	if len(got) != 3 || got[0] != "hel" || got[1] != "lo" || got[2] != "!" {
		t.Errorf("callback chunks = %v, want [hel lo !]", got)
	}
	if usage.TotalTokens != 3 {
		t.Errorf("usage.TotalTokens = %d, want 3", usage.TotalTokens)
	}
}

func TestChatStreamOpenAICallbackStops(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"a"}}]}`+"\n\n")
		flusher.Flush()
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"b"}}]}`+"\n\n")
		flusher.Flush()
		fmt.Fprint(w, `data: [DONE]`+"\n\n")
		flusher.Flush()
	}))
	defer server.Close()

	c := NewClient("k", "m", server.URL, 100, 0)
	count := 0
	cb := func(chunk string) bool {
		count++
		return false // stop on first chunk
	}
	text, _, err := c.ChatStream("hi", "", cb)
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	if count != 1 {
		t.Errorf("callback invoked %d times, want 1", count)
	}
	if text != "a" {
		t.Errorf("text = %q, want a", text)
	}
}

// --- ChatStream (Anthropic SSE) ---

func TestChatStreamAnthropic(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		events := []string{
			// client.go parses anthropicSSEEvent.Usage at the top level, so input_tokens goes here
			`event: message_start` + "\n" + `data: {"type":"message_start","usage":{"input_tokens":5}}` + "\n\n",
			`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0}` + "\n\n",
			`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}` + "\n\n",
			`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":" there"}}` + "\n\n",
			`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{},"usage":{"output_tokens":2}}` + "\n\n",
			`event: message_stop` + "\n" + `data: {"type":"message_stop"}` + "\n\n",
		}
		for _, e := range events {
			fmt.Fprint(w, e)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer server.Close()

	c := newTestAnthropicClient(server, "claude-test")
	var chunks []string
	cb := func(chunk string) bool {
		chunks = append(chunks, chunk)
		return true
	}
	text, usage, err := c.ChatStream("hi", "be helpful", cb)
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	if text != "hi there" {
		t.Errorf("text = %q, want %q", text, "hi there")
	}
	if usage.PromptTokens != 5 || usage.CompletionTokens != 2 || usage.TotalTokens != 7 {
		t.Errorf("usage = %+v, want 5/2/7", usage)
	}
}

// --- ChatMessagesWithTools ---

func TestChatMessagesWithToolsOpenAI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools []struct {
				Type     string `json:"type"`
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(req.Tools) != 1 || req.Tools[0].Function.Name != "edit" {
			t.Errorf("tools = %+v", req.Tools)
		}

		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{
			"choices":[{"index":0,"message":{
				"role":"assistant","content":"",
				"tool_calls":[
					{"id":"tc1","type":"function","function":{"name":"edit","arguments":"{\"path\":\"a.go\"}"}}
				]
			},"finish_reason":"tool_calls"}],
			"usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}
		}`)
	}))
	defer server.Close()

	c := NewClient("k", "m", server.URL, 100, 0)
	tool := BuildAnthropicTool("edit", "edit a file", map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"path": map[string]interface{}{"type": "string"},
		},
	})
	res, err := c.ChatMessagesWithTools([]Message{{Role: "user", Content: "edit"}}, []AnthropicTool{tool})
	if err != nil {
		t.Fatalf("ChatMessagesWithTools: %v", err)
	}
	if len(res.ToolCalls) != 1 {
		t.Fatalf("tool_calls len = %d, want 1", len(res.ToolCalls))
	}
	tc := res.ToolCalls[0]
	if tc.ID != "tc1" || tc.Name != "edit" {
		t.Errorf("tool_call = %+v", tc)
	}
	if !strings.Contains(tc.Input, "a.go") {
		t.Errorf("Input = %q, want path a.go", tc.Input)
	}
	if res.Usage == nil || res.Usage.TotalTokens != 13 {
		t.Errorf("usage = %+v", res.Usage)
	}
}

func TestChatMessagesWithToolsAnthropic(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{
			"id":"1","type":"message","role":"assistant",
			"content":[
				{"type":"text","text":"calling edit"},
				{"type":"tool_use","id":"tu1","name":"edit","input":{"path":"b.go"}}
			],
			"model":"claude","stop_reason":"tool_use",
			"usage":{"input_tokens":7,"output_tokens":4}
		}`)
	}))
	defer server.Close()

	c := newTestAnthropicClient(server, "claude")
	tool := BuildAnthropicTool("edit", "edit a file", map[string]interface{}{"type": "object"})
	res, err := c.ChatMessagesWithTools([]Message{{Role: "user", Content: "do"}}, []AnthropicTool{tool})
	if err != nil {
		t.Fatalf("ChatMessagesWithTools: %v", err)
	}
	if !strings.Contains(res.Content, "calling edit") {
		t.Errorf("Content = %q", res.Content)
	}
	if len(res.ToolCalls) != 1 {
		t.Fatalf("tool_calls len = %d", len(res.ToolCalls))
	}
	tc := res.ToolCalls[0]
	if tc.ID != "tu1" || tc.Name != "edit" {
		t.Errorf("tool_call = %+v", tc)
	}
	if !strings.Contains(tc.Input, "b.go") {
		t.Errorf("Input = %q, want b.go", tc.Input)
	}
}

// --- Helpers ---

func TestBuildAnthropicTool(t *testing.T) {
	tool := BuildAnthropicTool("edit", "edit a file", map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"path": map[string]interface{}{"type": "string"},
		},
	})
	if tool.Name != "edit" {
		t.Errorf("Name = %q", tool.Name)
	}
	if tool.Description != "edit a file" {
		t.Errorf("Description = %q", tool.Description)
	}
	var parsed map[string]interface{}
	if err := json.Unmarshal(tool.InputSchema, &parsed); err != nil {
		t.Fatalf("InputSchema not valid JSON: %v", err)
	}
	if parsed["type"] != "object" {
		t.Errorf("InputSchema type = %v", parsed["type"])
	}
}

func TestBuildMessages(t *testing.T) {
	c := &Client{}
	msgs := c.buildMessages("hi", "")
	if len(msgs) != 1 || msgs[0].Role != "user" || msgs[0].Content != "hi" {
		t.Errorf("without system: %+v", msgs)
	}
	msgs = c.buildMessages("hi", "be helpful")
	if len(msgs) != 2 {
		t.Fatalf("with system: len = %d", len(msgs))
	}
	if msgs[0].Role != "system" || msgs[0].Content != "be helpful" {
		t.Errorf("system message: %+v", msgs[0])
	}
	if msgs[1].Role != "user" || msgs[1].Content != "hi" {
		t.Errorf("user message: %+v", msgs[1])
	}
}

func TestEstimateTokens(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"", 0},
		{"hi", 0},     // 2 chars / 4 = 0
		{"hello", 1},  // 5 chars / 4 = 1
		{"hello world!", 3}, // 12 chars / 4 = 3
	}
	for _, tc := range cases {
		if got := estimateTokens(tc.in); got != tc.want {
			t.Errorf("estimateTokens(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestTruncateString(t *testing.T) {
	if got := TruncateString("short", 10); got != "short" {
		t.Errorf("TruncateString(short,10) = %q, want short", got)
	}
	if got := TruncateString("hello world", 5); got != "hello..." {
		t.Errorf("TruncateString(hello world,5) = %q, want hello...", got)
	}
	// Exact length: no truncation
	if got := TruncateString("hello", 5); got != "hello" {
		t.Errorf("TruncateString(hello,5) = %q, want hello", got)
	}
}

// --- FetchModelContextWindow fallback chain ---

func TestFetchModelContextWindow_KnownModel(t *testing.T) {
	// Mock server returns 404, forcing fallback to known model table
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	c := NewClient("k", "deepseek-chat", server.URL, 100, 0)
	got := c.FetchModelContextWindow(context.Background(), 4096)
	if got != 128000 {
		t.Errorf("FetchModelContextWindow(deepseek-chat) = %d, want 128000", got)
	}
}

func TestFetchModelContextWindow_DefaultFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	c := NewClient("k", "totally-unknown-model-zzz", server.URL, 100, 0)
	got := c.FetchModelContextWindow(context.Background(), 4096)
	if got != 4096 {
		t.Errorf("FetchModelContextWindow(unknown) = %d, want 4096 (default)", got)
	}
}

func TestFetchModelContextWindow_FromAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":{"id":"some-model","context_length":99999}}`)
	}))
	defer server.Close()

	c := NewClient("k", "some-model", server.URL, 100, 0)
	got := c.FetchModelContextWindow(context.Background(), 4096)
	if got != 99999 {
		t.Errorf("FetchModelContextWindow(API) = %d, want 99999", got)
	}
}

func TestFetchModelContextWindow_AnthropicReturnsDefault(t *testing.T) {
	// Anthropic doesn't expose /models endpoint; client should skip the API call.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("Anthropic client should not call /models endpoint")
	}))
	defer server.Close()

	c := newTestAnthropicClient(server, "claude-test")
	if !c.isAnthropic() {
		t.Fatal("expected anthropic client")
	}
	got := c.FetchModelContextWindow(context.Background(), 4096)
	// No match in known table → default
	if got != 4096 {
		t.Errorf("FetchModelContextWindow(anthropic) = %d, want default 4096", got)
	}
}
