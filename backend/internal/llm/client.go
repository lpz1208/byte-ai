package llm

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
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
	Model       string    `json:"model"`
	Messages    []Message `json:"messages"`
	MaxTokens   int       `json:"max_tokens,omitempty"`
	Temperature float64   `json:"temperature,omitempty"`
	Stream      bool      `json:"stream,omitempty"`
}

// ChatResponse is the full (non-streaming) response from the API.
type ChatResponse struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	Model   string `json:"model"`
	Choices []struct {
		Index   int     `json:"index"`
		Message Message `json:"message"`
		Finish  string  `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

// StreamDelta represents a single delta in a streaming response.
type StreamDelta struct {
	Role    string `json:"role,omitempty"`
	Content string `json:"content,omitempty"`
}

// StreamChoice represents a choice in a streaming chunk.
type StreamChoice struct {
	Index        int         `json:"index"`
	Delta        StreamDelta `json:"delta"`
	FinishReason *string     `json:"finish_reason"`
}

// StreamChunk represents a single chunk in the SSE stream.
type StreamChunk struct {
	ID      string          `json:"id"`
	Object  string          `json:"object"`
	Created int64           `json:"created"`
	Model   string          `json:"model"`
	Choices []StreamChoice  `json:"choices"`
	Usage   *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage,omitempty"`
}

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

// StreamCallback is called for each content chunk received during streaming.
// Return false to stop streaming early.
type StreamCallback func(chunk string) bool

// Client is a simple HTTP client for an OpenAI-compatible chat completions API.
type Client struct {
	apiKey      string
	model       string
	baseURL     string
	maxTokens   int
	temperature float64
	httpClient  *http.Client
}

// NewClient creates a new LLM client with the given configuration.
func NewClient(apiKey, model, baseURL string, maxTokens int, temperature float64) *Client {
	return &Client{
		apiKey:      apiKey,
		model:       model,
		baseURL:     strings.TrimRight(baseURL, "/"),
		maxTokens:   maxTokens,
		temperature: temperature,
		httpClient: &http.Client{
			Timeout: 300 * time.Second,
		},
	}
}

// Chat sends a single (non-streaming) chat completion request.
// It returns the assistant's reply, token usage, and any error.
func (c *Client) Chat(prompt, systemMsg string) (string, *TokenUsage, error) {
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

	log.Printf("[LLM] Sending request: model=%s, prompt_len=%d", c.model, len(prompt))

	respBody, err := c.doRequest(bodyBytes)
	if err != nil {
		log.Printf("[LLM] Request failed: %v", err)
		return "", nil, err
	}

	log.Printf("[LLM] Response received: body_len=%d", len(respBody))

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

	log.Printf("[LLM] Success: prompt_tokens=%d, completion_tokens=%d",
		usage.PromptTokens, usage.CompletionTokens)

	return chatResp.Choices[0].Message.Content, usage, nil
}

// ChatMessages sends a multi-turn chat completion request with full control over messages.
func (c *Client) ChatMessages(messages []Message) (string, *TokenUsage, error) {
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

	respBody, err := c.doRequest(bodyBytes)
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

// ChatStream sends a streaming chat completion request. The callback is invoked
// for each content delta received. The full accumulated response and total token
// usage are returned when the stream completes.
func (c *Client) ChatStream(prompt, systemMsg string, callback StreamCallback) (string, *TokenUsage, error) {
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
		return "", nil, &APIError{
			StatusCode: resp.StatusCode,
			Message:    string(body),
		}
	}

	var sb strings.Builder
	var usage TokenUsage

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := scanner.Text()

		// SSE lines start with "data: "
		if !strings.HasPrefix(line, "data: ") {
			continue
		}

		data := strings.TrimPrefix(line, "data: ")

		// Stream termination signal
		if data == "[DONE]" {
			break
		}

		var chunk StreamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			// Skip malformed chunks
			continue
		}

		// Extract content delta
		for _, choice := range chunk.Choices {
			if choice.Delta.Content != "" {
				sb.WriteString(choice.Delta.Content)

				if callback != nil {
					if !callback(choice.Delta.Content) {
						// Caller requested early stop
						return sb.String(), &usage, nil
					}
				}
			}
		}

		// Capture usage if provided (some APIs return it on the last chunk)
		if chunk.Usage != nil {
			usage.PromptTokens = chunk.Usage.PromptTokens
			usage.CompletionTokens = chunk.Usage.CompletionTokens
			usage.TotalTokens = chunk.Usage.TotalTokens
		}
	}

	if err := scanner.Err(); err != nil {
		return sb.String(), &usage, fmt.Errorf("error reading stream: %w", err)
	}

	// If usage was not provided in stream, estimate it
	if usage.TotalTokens == 0 {
		usage.PromptTokens = estimateTokens(prompt + systemMsg)
		usage.CompletionTokens = estimateTokens(sb.String())
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	}

	return sb.String(), &usage, nil
}

// ChatMessagesStream sends a streaming request with full control over messages.
func (c *Client) ChatMessagesStream(messages []Message, callback StreamCallback) (string, *TokenUsage, error) {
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
		return "", nil, &APIError{
			StatusCode: resp.StatusCode,
			Message:    string(body),
		}
	}

	var sb strings.Builder
	var usage TokenUsage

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

		var chunk StreamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}

		for _, choice := range chunk.Choices {
			if choice.Delta.Content != "" {
				sb.WriteString(choice.Delta.Content)

				if callback != nil {
					if !callback(choice.Delta.Content) {
						return sb.String(), &usage, nil
					}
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
		return sb.String(), &usage, fmt.Errorf("error reading stream: %w", err)
	}

	if usage.TotalTokens == 0 {
		// Estimate from all messages plus response
		var allContent string
		for _, m := range messages {
			allContent += m.Content
		}
		usage.PromptTokens = estimateTokens(allContent)
		usage.CompletionTokens = estimateTokens(sb.String())
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	}

	return sb.String(), &usage, nil
}

// doRequest sends the HTTP request and returns the raw response body.
func (c *Client) doRequest(body []byte) ([]byte, error) {
	url := c.baseURL + "/chat/completions"

	// 记录请求详情（用于调试）
	log.Printf("[LLM] HTTP Request: url=%s, api_key_prefix=%s",
		url, c.apiKey[:min(20, len(c.apiKey))])

	req, err := http.NewRequest("POST", url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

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

	// 记录非 200 响应的详细信息
	if resp.StatusCode != http.StatusOK {
		log.Printf("[LLM] HTTP %d error: %s", resp.StatusCode, string(respBody))

		var errResp struct {
			Error struct {
				Message string `json:"message"`
				Type    string `json:"type"`
				Code    string `json:"code"`
			} `json:"error"`
		}
		msg := string(respBody)
		if json.Unmarshal(respBody, &errResp) == nil && errResp.Error.Message != "" {
			msg = errResp.Error.Message
		}
		return nil, &APIError{
			StatusCode: resp.StatusCode,
			Message:    msg,
			Type:       errResp.Error.Type,
			Code:       errResp.Error.Code,
		}
	}

	return respBody, nil
}

// min 返回 a 和 b 中较小的值
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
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
// For most models, ~4 characters per token is a reasonable approximation
// for mixed Chinese/English text.
func estimateTokens(text string) int {
	return len(text) / 4
}
