package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"time"
)

// TokenUsage represents token usage statistics from an LLM call.
type TokenUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// Message represents a single message in the chat conversation.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ChatRequest is the request body sent to the OpenAI-compatible API.
type ChatRequest struct {
	Model       string        `json:"model"`
	Messages    []Message     `json:"messages"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
	Temperature float64       `json:"temperature,omitempty"`
	Stream      bool          `json:"stream,omitempty"`
	Tools       []openaiTool  `json:"tools,omitempty"`
}

// openaiTool is the OpenAI-format tool definition.
type openaiTool struct {
	Type     string            `json:"type"`
	Function openaiFunctionDef `json:"function"`
}

type openaiFunctionDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// ChatResponse is the full (non-streaming) response from the API.
type ChatResponse struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	Model   string `json:"model"`
	Choices []struct {
		Index   int              `json:"index"`
		Message openaiRespMessage `json:"message"`
		Finish  string           `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

type openaiRespMessage struct {
	Role      string          `json:"role"`
	Content   string          `json:"content"`
	ToolCalls []openaiToolCall `json:"tool_calls,omitempty"`
}

type openaiToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function openaiFuncCall   `json:"function"`
}

type openaiFuncCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// StreamCallback is called for each content chunk received during streaming.
// Return false to stop streaming early.
type StreamCallback func(chunk string) bool

// APIError represents an error returned by the API.
type APIError struct {
	StatusCode int
	Message    string
	Type       string
	Code       string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("LLM API error (status %d): %s", e.StatusCode, e.Message)
}

// apiType distinguishes between OpenAI-compatible and Anthropic-compatible APIs.
type apiType int

const (
	apiTypeOpenAI    apiType = iota
	apiTypeAnthropic
)

// Default LLM HTTP timeouts. The header timeout is deliberately long: for
// NON-streaming requests (e.g. the generate stage) the server only sends
// response headers after it has produced the entire response, and reasoning
// models such as GLM-4.x routinely spend well over a minute "thinking" before
// the first byte. 60s there caused `net/http: timeout awaiting response headers`.
const (
	defaultRequestTimeout = 600 * time.Second
	defaultHeaderTimeout  = 240 * time.Second
)

// Client is an HTTP client for LLM chat APIs (OpenAI or Anthropic compatible).
type Client struct {
	apiKey      string
	model       string
	baseURL     string
	maxTokens   int
	temperature float64
	httpClient  *http.Client
	apiType     apiType
}

// newLLMHTTPClient builds the HTTP client with the given overall request
// timeout and response-header timeout. Values <= 0 fall back to the defaults.
func newLLMHTTPClient(requestTimeout, headerTimeout time.Duration) *http.Client {
	if requestTimeout <= 0 {
		requestTimeout = defaultRequestTimeout
	}
	if headerTimeout <= 0 {
		headerTimeout = defaultHeaderTimeout
	}
	return &http.Client{
		Timeout: requestTimeout,
		Transport: &http.Transport{
			DialContext: (&net.Dialer{
				Timeout:   30 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			TLSHandshakeTimeout:   30 * time.Second,
			ResponseHeaderTimeout: headerTimeout,
			MaxIdleConns:          100,
			MaxIdleConnsPerHost:   10,
			IdleConnTimeout:       90 * time.Second,
		},
	}
}

// NewClient creates a new LLM client with the given configuration.
func NewClient(apiKey, model, baseURL string, maxTokens int, temperature float64) *Client {
	c := &Client{
		apiKey:      apiKey,
		model:       model,
		baseURL:     strings.TrimRight(baseURL, "/"),
		maxTokens:   maxTokens,
		temperature: temperature,
		httpClient:  newLLMHTTPClient(defaultRequestTimeout, defaultHeaderTimeout),
	}

	// 根据 base URL 自动检测 API 类型
	if strings.Contains(c.baseURL, "anthropic") {
		c.apiType = apiTypeAnthropic
		log.Printf("[LLM] 检测到 Anthropic 兼容 API: %s", c.baseURL)
	} else {
		c.apiType = apiTypeOpenAI
	}

	return c
}

// SetTimeouts reconfigures the HTTP timeouts (both values in seconds; <= 0
// keeps the default). Call once after NewClient, typically from config, so the
// timeouts can be tuned per model/provider without code changes. A longer
// header timeout is required for reasoning models or non-streaming stages.
func (c *Client) SetTimeouts(requestTimeout, headerTimeout time.Duration) {
	if requestTimeout <= 0 && headerTimeout <= 0 {
		return
	}
	c.httpClient = newLLMHTTPClient(requestTimeout, headerTimeout)
	log.Printf("[LLM] HTTP 超时已设置: request=%s header=%s",
		c.httpClient.Timeout, c.httpClient.Transport.(*http.Transport).ResponseHeaderTimeout)
}

// isAnthropic returns true if the client is configured for the Anthropic API.
func (c *Client) isAnthropic() bool {
	return c.apiType == apiTypeAnthropic
}

// ==================== 公共方法 ====================

// Chat sends a single chat completion request (non-streaming).
func (c *Client) Chat(prompt, systemMsg string) (string, *TokenUsage, error) {
	if c.isAnthropic() {
		return c.chatAnthropic(prompt, systemMsg)
	}
	return c.chatOpenAI(prompt, systemMsg)
}

// ChatMessages sends a multi-turn chat completion request (non-streaming).
func (c *Client) ChatMessages(messages []Message) (string, *TokenUsage, error) {
	if c.isAnthropic() {
		return c.chatMessagesAnthropic(messages)
	}
	return c.chatMessagesOpenAI(messages)
}

// ChatStream sends a streaming chat completion request.
func (c *Client) ChatStream(prompt, systemMsg string, callback StreamCallback) (string, *TokenUsage, error) {
	if c.isAnthropic() {
		return c.chatStreamAnthropic(prompt, systemMsg, callback)
	}
	return c.chatStreamOpenAI(prompt, systemMsg, callback)
}

// ChatMessagesStream sends a streaming request with full control over messages.
func (c *Client) ChatMessagesStream(messages []Message, callback StreamCallback) (string, *TokenUsage, error) {
	if c.isAnthropic() {
		return c.chatMessagesStreamAnthropic(messages, callback)
	}
	return c.chatMessagesStreamOpenAI(messages, callback)
}

// ==================== OpenAI 兼容实现 ====================

func (c *Client) chatOpenAI(prompt, systemMsg string) (string, *TokenUsage, error) {
	messages := c.buildMessages(prompt, systemMsg)

	reqBody := ChatRequest{
		Model:       c.model,
		Messages:    messages,
		MaxTokens:   c.maxTokens,
		Temperature: c.temperature,
		Stream:      false,
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return "", nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	startTime := time.Now()
	log.Printf("[LLM] Chat (OpenAI) 非流式请求开始: model=%s", c.model)

	respBody, err := c.doRequestOpenAI(bodyBytes)
	elapsed := time.Since(startTime)
	if err != nil {
		log.Printf("[LLM] Chat (OpenAI) 请求失败 (耗时 %s): %v", elapsed, err)
		return "", nil, err
	}

	log.Printf("[LLM] Chat (OpenAI) 响应收到 (耗时 %s): body_len=%d", elapsed, len(respBody))

	var chatResp ChatResponse
	if err := json.Unmarshal(respBody, &chatResp); err != nil {
		return "", nil, fmt.Errorf("failed to unmarshal response: %w", err)
	}

	if len(chatResp.Choices) == 0 {
		return "", nil, fmt.Errorf("no choices in response")
	}

	usage := &TokenUsage{
		PromptTokens:     chatResp.Usage.PromptTokens,
		CompletionTokens: chatResp.Usage.CompletionTokens,
		TotalTokens:      chatResp.Usage.TotalTokens,
	}

	log.Printf("[LLM] Chat (OpenAI) 成功: prompt=%d, completion=%d", usage.PromptTokens, usage.CompletionTokens)
	return chatResp.Choices[0].Message.Content, usage, nil
}

func (c *Client) chatMessagesOpenAI(messages []Message) (string, *TokenUsage, error) {
	reqBody := ChatRequest{
		Model:       c.model,
		Messages:    messages,
		MaxTokens:   c.maxTokens,
		Temperature: c.temperature,
		Stream:      false,
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return "", nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	respBody, err := c.doRequestOpenAI(bodyBytes)
	if err != nil {
		return "", nil, err
	}

	var chatResp ChatResponse
	if err := json.Unmarshal(respBody, &chatResp); err != nil {
		return "", nil, fmt.Errorf("failed to unmarshal response: %w", err)
	}

	if len(chatResp.Choices) == 0 {
		return "", nil, fmt.Errorf("no choices in response")
	}

	usage := &TokenUsage{
		PromptTokens:     chatResp.Usage.PromptTokens,
		CompletionTokens: chatResp.Usage.CompletionTokens,
		TotalTokens:      chatResp.Usage.TotalTokens,
	}

	return chatResp.Choices[0].Message.Content, usage, nil
}

func (c *Client) chatStreamOpenAI(prompt, systemMsg string, callback StreamCallback) (string, *TokenUsage, error) {
	messages := c.buildMessages(prompt, systemMsg)

	reqBody := ChatRequest{
		Model:       c.model,
		Messages:    messages,
		MaxTokens:   c.maxTokens,
		Temperature: c.temperature,
		Stream:      true,
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return "", nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	startTime := time.Now()
	url := c.baseURL + "/chat/completions"

	log.Printf("[LLM] ChatStream (OpenAI) 开始: model=%s, url=%s", c.model, url)

	req, err := http.NewRequest("POST", url, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		log.Printf("[LLM] ChatStream (OpenAI) 连接失败: %v", err)
		return "", nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	log.Printf("[LLM] ChatStream (OpenAI) 连接建立 (耗时 %s): status=%d", time.Since(startTime), resp.StatusCode)

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		log.Printf("[LLM] ChatStream (OpenAI) 非200: status=%d, body=%s", resp.StatusCode, string(body))
		return "", nil, &APIError{StatusCode: resp.StatusCode, Message: string(body)}
	}

	return c.readOpenAIStream(resp, callback, startTime)
}

func (c *Client) chatMessagesStreamOpenAI(messages []Message, callback StreamCallback) (string, *TokenUsage, error) {
	reqBody := ChatRequest{
		Model:       c.model,
		Messages:    messages,
		MaxTokens:   c.maxTokens,
		Temperature: c.temperature,
		Stream:      true,
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return "", nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	url := c.baseURL + "/chat/completions"
	req, err := http.NewRequest("POST", url, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", nil, &APIError{StatusCode: resp.StatusCode, Message: string(body)}
	}

	startTime := time.Now()
	result, usage, err := c.readOpenAIStream(resp, callback, startTime)
	if err != nil {
		return result, usage, err
	}

	if usage.TotalTokens == 0 {
		var allContent string
		for _, m := range messages {
			allContent += m.Content
		}
		usage.PromptTokens = estimateTokens(allContent)
		usage.CompletionTokens = estimateTokens(result)
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	}

	return result, usage, nil
}

// readOpenAIStream reads an OpenAI-format SSE stream.
func (c *Client) readOpenAIStream(resp *http.Response, callback StreamCallback, startTime time.Time) (string, *TokenUsage, error) {
	type openAIStreamChunk struct {
		Choices []struct {
			Delta struct {
				Content string `json:"content"`
			} `json:"delta"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage,omitempty"`
	}

	var sb strings.Builder
	var usage TokenUsage
	chunkCount := 0

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")
		if data == "[DONE]" {
			break
		}

		var chunk openAIStreamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}

		for _, choice := range chunk.Choices {
			if choice.Delta.Content != "" {
				sb.WriteString(choice.Delta.Content)
				chunkCount++
				if callback != nil && !callback(choice.Delta.Content) {
					return sb.String(), &usage, nil
				}
			}
		}

		if chunk.Usage != nil {
			usage.PromptTokens = chunk.Usage.PromptTokens
			usage.CompletionTokens = chunk.Usage.CompletionTokens
			usage.TotalTokens = chunk.Usage.TotalTokens
		}
	}

	if err := scanner.Err(); err != nil {
		log.Printf("[LLM] OpenAI 流读取错误: %v", err)
		return sb.String(), &usage, fmt.Errorf("error reading stream: %w", err)
	}

	log.Printf("[LLM] OpenAI 流完成: chunks=%d, len=%d, elapsed=%s", chunkCount, sb.Len(), time.Since(startTime))
	return sb.String(), &usage, nil
}

func (c *Client) doRequestOpenAI(body []byte) ([]byte, error) {
	url := c.baseURL + "/chat/completions"
	return c.doHTTPPost(url, body, map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + c.apiKey,
	})
}

// ==================== Anthropic 兼容实现 ====================

// anthropicTool represents a tool definition in the Anthropic Messages API.
type anthropicTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// anthropicRequest is the request body for the Anthropic Messages API.
type anthropicRequest struct {
	Model       string          `json:"model"`
	MaxTokens   int             `json:"max_tokens"`
	Messages    []Message       `json:"messages"`
	System      json.RawMessage `json:"system,omitempty"`
	Temperature float64         `json:"temperature,omitempty"`
	Stream      bool            `json:"stream,omitempty"`
	Tools       []anthropicTool `json:"tools,omitempty"`
}

// anthropicResponse is the non-streaming response from the Anthropic Messages API.
type anthropicResponse struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Role    string `json:"role"`
	Content []struct {
		Type  string          `json:"type"`
		Text  string          `json:"text,omitempty"`
		Name  string          `json:"name,omitempty"`
		ID    string          `json:"id,omitempty"`
		Input json.RawMessage `json:"input,omitempty"`
	} `json:"content"`
	Model     string `json:"model"`
	StopReason string `json:"stop_reason"`
	Usage     struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

// ToolCall represents a parsed tool call from the Anthropic API response.
type ToolCall struct {
	ID    string
	Name  string
	Input string // JSON string of the arguments
}

// ChatMessagesWithToolsResult holds either a text response or tool calls.
type ChatMessagesWithToolsResult struct {
	Content   string
	ToolCalls []ToolCall
	Usage     *TokenUsage
}

func (c *Client) buildAnthropicRequest(messages []Message, systemMsg string, stream bool, tools []anthropicTool) ([]byte, error) {
	var userMessages []Message
	var systemJSON json.RawMessage

	// 从 messages 数组中提取 system 消息（如果 systemMsg 参数为空的话）
	for _, m := range messages {
		if m.Role == "system" {
			if systemMsg == "" {
				systemMsg = m.Content
			}
			continue // Anthropic 不允许 messages 中包含 system 角色
		}
		userMessages = append(userMessages, m)
	}

	if systemMsg != "" {
		systemStr, _ := json.Marshal(systemMsg)
		systemJSON = systemStr
	}

	if len(userMessages) == 0 {
		userMessages = []Message{}
	}

	reqBody := anthropicRequest{
		Model:       c.model,
		MaxTokens:   c.maxTokens,
		Messages:    userMessages,
		System:      systemJSON,
		Temperature: c.temperature,
		Stream:      stream,
		Tools:       tools,
	}

	return json.Marshal(reqBody)
}

func (c *Client) chatAnthropic(prompt, systemMsg string) (string, *TokenUsage, error) {
	messages := c.buildMessages(prompt, systemMsg)
	return c.chatMessagesAnthropic(messages)
}

func (c *Client) chatMessagesAnthropic(messages []Message) (string, *TokenUsage, error) {
	startTime := time.Now()
	log.Printf("[LLM] Chat (Anthropic) 非流式请求开始: model=%s", c.model)

	bodyBytes, err := c.buildAnthropicRequest(messages, "", false, nil)
	if err != nil {
		return "", nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	respBody, err := c.doRequestAnthropic(bodyBytes)
	elapsed := time.Since(startTime)
	if err != nil {
		log.Printf("[LLM] Chat (Anthropic) 请求失败 (耗时 %s): %v", elapsed, err)
		return "", nil, err
	}

	log.Printf("[LLM] Chat (Anthropic) 响应收到 (耗时 %s): body_len=%d", elapsed, len(respBody))

	var resp anthropicResponse
	if err := json.Unmarshal(respBody, &resp); err != nil {
		log.Printf("[LLM] Chat (Anthropic) 解析失败: %s", TruncateString(string(respBody), 500))
		return "", nil, fmt.Errorf("failed to unmarshal response: %w", err)
	}

	var content string
	for _, block := range resp.Content {
		if block.Type == "text" {
			content += block.Text
		}
	}

	usage := &TokenUsage{
		PromptTokens:     resp.Usage.InputTokens,
		CompletionTokens: resp.Usage.OutputTokens,
		TotalTokens:      resp.Usage.InputTokens + resp.Usage.OutputTokens,
	}

	log.Printf("[LLM] Chat (Anthropic) 成功: input=%d, output=%d", usage.PromptTokens, usage.CompletionTokens)
	return content, usage, nil
}

// ChatMessagesWithTools sends a request with tool definitions and parses tool calls.
// Routes to Anthropic or OpenAI implementation based on the configured API type.
func (c *Client) ChatMessagesWithTools(messages []Message, tools []AnthropicTool) (*ChatMessagesWithToolsResult, error) {
	if c.isAnthropic() {
		return c.chatMessagesWithToolsAnthropic(messages, tools)
	}
	return c.chatMessagesWithToolsOpenAI(messages, tools)
}

// chatMessagesWithToolsAnthropic sends tools in Anthropic format.
func (c *Client) chatMessagesWithToolsAnthropic(messages []Message, tools []AnthropicTool) (*ChatMessagesWithToolsResult, error) {
	startTime := time.Now()
	log.Printf("[LLM] ChatWithTools (Anthropic) 开始: model=%s, tools=%d", c.model, len(tools))

	bodyBytes, err := c.buildAnthropicRequest(messages, "", false, tools)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	respBody, err := c.doRequestAnthropic(bodyBytes)
	elapsed := time.Since(startTime)
	if err != nil {
		log.Printf("[LLM] ChatWithTools (Anthropic) 请求失败 (耗时 %s): %v", elapsed, err)
		return nil, err
	}

	log.Printf("[LLM] ChatWithTools (Anthropic) 响应收到 (耗时 %s): body_len=%d", elapsed, len(respBody))

	var resp anthropicResponse
	if err := json.Unmarshal(respBody, &resp); err != nil {
		log.Printf("[LLM] ChatWithTools 解析失败: %s", TruncateString(string(respBody), 500))
		return nil, fmt.Errorf("failed to unmarshal response: %w", err)
	}

	result := &ChatMessagesWithToolsResult{
		Usage: &TokenUsage{
			PromptTokens:     resp.Usage.InputTokens,
			CompletionTokens: resp.Usage.OutputTokens,
			TotalTokens:      resp.Usage.InputTokens + resp.Usage.OutputTokens,
		},
	}

	for _, block := range resp.Content {
		switch block.Type {
		case "text":
			result.Content += block.Text
		case "tool_use":
			tc := ToolCall{
				ID:   block.ID,
				Name: block.Name,
			}
			if block.Input != nil {
				tc.Input = string(block.Input)
			}
			result.ToolCalls = append(result.ToolCalls, tc)
		}
	}

	log.Printf("[LLM] ChatWithTools (Anthropic) 成功: text_len=%d, tool_calls=%d, input=%d, output=%d",
		len(result.Content), len(result.ToolCalls), result.Usage.PromptTokens, result.Usage.CompletionTokens)
	return result, nil
}

// chatMessagesWithToolsOpenAI sends tools in OpenAI format (used by DeepSeek, Doubao, OpenAI).
func (c *Client) chatMessagesWithToolsOpenAI(messages []Message, tools []AnthropicTool) (*ChatMessagesWithToolsResult, error) {
	startTime := time.Now()
	log.Printf("[LLM] ChatWithTools (OpenAI) 开始: model=%s, tools=%d", c.model, len(tools))

	openaiTools := make([]openaiTool, len(tools))
	for i, t := range tools {
		openaiTools[i] = openaiTool{
			Type: "function",
			Function: openaiFunctionDef{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  t.InputSchema,
			},
		}
	}

	reqBody := ChatRequest{
		Model:       c.model,
		Messages:    messages,
		MaxTokens:   c.maxTokens,
		Temperature: c.temperature,
		Stream:      false,
		Tools:       openaiTools,
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	respBody, err := c.doRequestOpenAI(bodyBytes)
	elapsed := time.Since(startTime)
	if err != nil {
		log.Printf("[LLM] ChatWithTools (OpenAI) 请求失败 (耗时 %s): %v", elapsed, err)
		return nil, err
	}

	log.Printf("[LLM] ChatWithTools (OpenAI) 响应收到 (耗时 %s): body_len=%d", elapsed, len(respBody))

	var chatResp ChatResponse
	if err := json.Unmarshal(respBody, &chatResp); err != nil {
		return nil, fmt.Errorf("failed to unmarshal response: %w", err)
	}

	if len(chatResp.Choices) == 0 {
		return nil, fmt.Errorf("no choices in response")
	}

	choice := chatResp.Choices[0]
	result := &ChatMessagesWithToolsResult{
		Content: choice.Message.Content,
		Usage: &TokenUsage{
			PromptTokens:     chatResp.Usage.PromptTokens,
			CompletionTokens: chatResp.Usage.CompletionTokens,
			TotalTokens:      chatResp.Usage.TotalTokens,
		},
	}

	for _, tc := range choice.Message.ToolCalls {
		result.ToolCalls = append(result.ToolCalls, ToolCall{
			ID:    tc.ID,
			Name:  tc.Function.Name,
			Input: tc.Function.Arguments,
		})
	}

	log.Printf("[LLM] ChatWithTools (OpenAI) 成功: text_len=%d, tool_calls=%d, input=%d, output=%d",
		len(result.Content), len(result.ToolCalls), result.Usage.PromptTokens, result.Usage.CompletionTokens)
	return result, nil
}

// AnthropicTool is the public type alias for Anthropic-compatible tool definitions.
type AnthropicTool = anthropicTool

// BuildAnthropicTool converts a generic tool info to the Anthropic wire format.
func BuildAnthropicTool(name, description string, inputSchema map[string]interface{}) AnthropicTool {
	schemaJSON, _ := json.Marshal(inputSchema)
	return AnthropicTool{
		Name:        name,
		Description: description,
		InputSchema: schemaJSON,
	}
}

func (c *Client) chatStreamAnthropic(prompt, systemMsg string, callback StreamCallback) (string, *TokenUsage, error) {
	messages := c.buildMessages(prompt, systemMsg)

	startTime := time.Now()
	url := c.baseURL + "/v1/messages"
	log.Printf("[LLM] ChatStream (Anthropic) 开始: model=%s, url=%s", c.model, url)

	bodyBytes, err := c.buildAnthropicRequest(messages, "", true, nil)
	if err != nil {
		return "", nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	req, err := http.NewRequest("POST", url, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", c.apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		log.Printf("[LLM] ChatStream (Anthropic) 连接失败: %v", err)
		return "", nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	log.Printf("[LLM] ChatStream (Anthropic) 连接建立 (耗时 %s): status=%d", time.Since(startTime), resp.StatusCode)

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		log.Printf("[LLM] ChatStream (Anthropic) 非200: status=%d, body=%s", resp.StatusCode, string(body))
		return "", nil, &APIError{StatusCode: resp.StatusCode, Message: string(body)}
	}

	return c.readAnthropicStream(resp, callback, startTime)
}

func (c *Client) chatMessagesStreamAnthropic(messages []Message, callback StreamCallback) (string, *TokenUsage, error) {
	startTime := time.Now()
	url := c.baseURL + "/v1/messages"

	bodyBytes, err := c.buildAnthropicRequest(messages, "", true, nil)
	if err != nil {
		return "", nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	req, err := http.NewRequest("POST", url, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", c.apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", nil, &APIError{StatusCode: resp.StatusCode, Message: string(body)}
	}

	result, usage, err := c.readAnthropicStream(resp, callback, startTime)
	if err != nil {
		return result, usage, err
	}

	if usage.TotalTokens == 0 {
		var allContent string
		for _, m := range messages {
			allContent += m.Content
		}
		usage.PromptTokens = estimateTokens(allContent)
		usage.CompletionTokens = estimateTokens(result)
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	}

	return result, usage, nil
}

// readAnthropicStream reads an Anthropic-format SSE stream.
func (c *Client) readAnthropicStream(resp *http.Response, callback StreamCallback, startTime time.Time) (string, *TokenUsage, error) {
	type anthropicSSEEvent struct {
		Type  string          `json:"type"`
		Index int             `json:"index,omitempty"`
		Delta json.RawMessage `json:"delta,omitempty"`
		Usage *struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage,omitempty"`
	}

	type contentDelta struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}

	var sb strings.Builder
	var usage TokenUsage
	chunkCount := 0

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := scanner.Text()

		// Anthropic SSE 事件以 "event: " 和 "data: " 行组成
		if !strings.HasPrefix(line, "data: ") {
			continue
		}

		data := strings.TrimPrefix(line, "data: ")

		var event anthropicSSEEvent
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			continue
		}

		switch event.Type {
		case "content_block_delta":
			var delta contentDelta
			if err := json.Unmarshal(event.Delta, &delta); err == nil && delta.Text != "" {
				sb.WriteString(delta.Text)
				chunkCount++
				if callback != nil && !callback(delta.Text) {
					return sb.String(), &usage, nil
				}
			}
		case "message_delta":
			// 最终的 usage 信息
			if event.Usage != nil {
				usage.CompletionTokens = event.Usage.OutputTokens
			}
		case "message_start":
			// 初始 usage
			if event.Usage != nil {
				usage.PromptTokens = event.Usage.InputTokens
			}
		case "message_stop":
			// 流结束
			goto done
		}
	}

done:
	if err := scanner.Err(); err != nil {
		log.Printf("[LLM] Anthropic 流读取错误: %v", err)
		return sb.String(), &usage, fmt.Errorf("error reading stream: %w", err)
	}

	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens

	log.Printf("[LLM] Anthropic 流完成: chunks=%d, len=%d, elapsed=%s", chunkCount, sb.Len(), time.Since(startTime))
	return sb.String(), &usage, nil
}

func (c *Client) doRequestAnthropic(body []byte) ([]byte, error) {
	url := c.baseURL + "/v1/messages"
	return c.doHTTPPost(url, body, map[string]string{
		"Content-Type":       "application/json",
		"x-api-key":          c.apiKey,
		"anthropic-version":  "2023-06-01",
	})
}

// ==================== 通用 HTTP 方法 ====================

func (c *Client) doHTTPPost(url string, body []byte, headers map[string]string) ([]byte, error) {
	log.Printf("[LLM] HTTP POST: url=%s", url)

	req, err := http.NewRequest("POST", url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		log.Printf("[LLM] HTTP error: %v", err)
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		log.Printf("[LLM] HTTP %d error: %s", resp.StatusCode, string(respBody))
		return nil, &APIError{StatusCode: resp.StatusCode, Message: string(respBody)}
	}

	return respBody, nil
}

// TruncateString safely truncates a string for logging purposes.
func TruncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// buildMessages constructs the message list from a prompt and optional system message.
func (c *Client) buildMessages(prompt, systemMsg string) []Message {
	messages := make([]Message, 0, 2)
	if systemMsg != "" {
		messages = append(messages, Message{
			Role:    "system",
			Content: systemMsg,
		})
	}
	messages = append(messages, Message{
		Role:    "user",
		Content: prompt,
	})
	return messages
}

// estimateTokens provides a rough token count estimate.
func estimateTokens(text string) int {
	return len(text) / 4
}

// knownModelWindows maps model name patterns to their context window sizes (in tokens).
// Used as a fallback when the API does not expose model metadata.
var knownModelWindows = map[string]int{
	"deepseek-chat":      128000,
	"deepseek-reasoner":  128000,
	"doubao-1.5-pro":     128000,
	"doubao-pro-32k":     32000,
	"doubao-pro-128k":    128000,
	"gpt-4o":             128000,
	"gpt-4o-mini":        128000,
	"gpt-4-turbo":        128000,
	"claude-sonnet-4-6":  200000,
	"claude-opus-4-8":    200000,
	"glm-4-plus":         128000,
	"glm-4":              128000,
	"qwen-max":           32000,
	"qwen-plus":          131072,
}

// FetchModelContextWindow queries the API for the model's context window size.
// Falls back to a local lookup table, then to the provided default.
func (c *Client) FetchModelContextWindow(ctx context.Context, defaultWindow int) int {
	// Strategy 1: Try OpenAI-compatible /models/{model} endpoint
	if window := c.queryModelAPI(ctx); window > 0 {
		log.Printf("[LLM] Context window from API: %d tokens", window)
		return window
	}

	// Strategy 2: Local known model table
	for pattern, window := range knownModelWindows {
		if strings.Contains(strings.ToLower(c.model), pattern) {
			log.Printf("[LLM] Context window from known model table (%s): %d tokens", pattern, window)
			return window
		}
	}

	// Strategy 3: Default
	log.Printf("[LLM] Context window unknown for model %q, using default: %d tokens", c.model, defaultWindow)
	return defaultWindow
}

// queryModelAPI tries to fetch model info from the OpenAI-compatible /models endpoint.
func (c *Client) queryModelAPI(ctx context.Context) int {
	if c.isAnthropic() {
		return 0 // Anthropic doesn't have a /models endpoint in the same way
	}

	url := c.baseURL + "/models/" + c.model
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return 0
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return 0
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0
	}

	// Parse response — OpenAI format: {"data": {"id": "...", "context_length": ...}}
	// Some providers use different field names, so we try multiple.
	var result struct {
		Data struct {
			ID            string `json:"id"`
			ContextLength int    `json:"context_length"`
		} `json:"data"`
		Meta struct {
			ContextLength int `json:"context_length"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return 0
	}
	if result.Data.ContextLength > 0 {
		return result.Data.ContextLength
	}
	if result.Meta.ContextLength > 0 {
		return result.Meta.ContextLength
	}
	return 0
}
