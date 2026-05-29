package eino

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/super-individual/backend/internal/llm"
)

// GLMChatModel wraps the existing llm.Client to implement Eino's ChatModel interface.
type GLMChatModel struct {
	client      *llm.Client
	tools       []*schema.ToolInfo
	maxTokens   int
	temperature float64
}

// NewGLMChatModel creates a new GLMChatModel wrapping an existing llm.Client.
func NewGLMChatModel(client *llm.Client, maxTokens int, temperature float64) *GLMChatModel {
	return &GLMChatModel{
		client:      client,
		maxTokens:   maxTokens,
		temperature: temperature,
	}
}

// Generate implements model.BaseChatModel.
func (m *GLMChatModel) Generate(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	llmMsgs := einoMessagesToLLM(input)

	// If tools are configured, use tool-calling path
	if len(m.tools) > 0 {
		return m.generateWithTools(ctx, llmMsgs)
	}

	content, tokenUsage, err := m.client.ChatMessages(llmMsgs)
	if err != nil {
		return nil, err
	}

	result := llmResponseToEino(content)
	if tokenUsage != nil {
		result.ResponseMeta = &schema.ResponseMeta{
			Usage: &schema.TokenUsage{
				PromptTokens:     tokenUsage.PromptTokens,
				CompletionTokens: tokenUsage.CompletionTokens,
				TotalTokens:      tokenUsage.TotalTokens,
			},
		}
	}
	return result, nil
}

// generateWithTools sends a request with tool definitions and parses tool_use responses.
func (m *GLMChatModel) generateWithTools(ctx context.Context, llmMsgs []llm.Message) (*schema.Message, error) {
	// Convert schema.ToolInfo to Anthropic tool format
	anthropicTools := make([]llm.AnthropicTool, len(m.tools))
	for i, t := range m.tools {
		anthropicTools[i] = einoToolToAnthropic(t)
	}

	result, err := m.client.ChatMessagesWithTools(llmMsgs, anthropicTools)
	if err != nil {
		return nil, fmt.Errorf("generate with tools: %w", err)
	}

	msg := &schema.Message{
		Role: schema.Assistant,
	}

	// If there are tool calls, parse them
	if len(result.ToolCalls) > 0 {
		msg.Content = result.Content // text portion (may be empty)
		for _, tc := range result.ToolCalls {
			msg.ToolCalls = append(msg.ToolCalls, schema.ToolCall{
				ID:   tc.ID,
				Type: "function",
				Function: schema.FunctionCall{
					Name:      tc.Name,
					Arguments: tc.Input,
				},
			})
		}
	} else {
		msg.Content = result.Content
	}

	if result.Usage != nil {
		msg.ResponseMeta = &schema.ResponseMeta{
			Usage: &schema.TokenUsage{
				PromptTokens:     result.Usage.PromptTokens,
				CompletionTokens: result.Usage.CompletionTokens,
				TotalTokens:      result.Usage.TotalTokens,
			},
		}
	}
	return msg, nil
}

// einoToolToAnthropic converts an Eino schema.ToolInfo to an Anthropic-compatible tool definition.
func einoToolToAnthropic(t *schema.ToolInfo) llm.AnthropicTool {
	inputSchema := make(map[string]interface{})
	if t.ParamsOneOf != nil {
		// Convert ParamsOneOf to JSON Schema via Eino's built-in method
		jsonSchema, err := t.ParamsOneOf.ToJSONSchema()
		if err == nil && jsonSchema != nil {
			// Marshal the jsonschema.Schema to a map for the Anthropic API
			schemaBytes, err := json.Marshal(jsonSchema)
			if err == nil {
				var schemaMap map[string]interface{}
				if json.Unmarshal(schemaBytes, &schemaMap) == nil {
					inputSchema = schemaMap
				}
			}
		}
	}
	return llm.BuildAnthropicTool(t.Name, t.Desc, inputSchema)
}

// Stream implements model.BaseChatModel.
func (m *GLMChatModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	llmMsgs := einoMessagesToLLM(input)
	sr, sw := schema.Pipe[*schema.Message](0)

	go func() {
		defer sw.Close()
		_, _, err := m.client.ChatMessagesStream(llmMsgs, func(chunk string) bool {
			sw.Send(&schema.Message{
				Role:    schema.Assistant,
				Content: chunk,
			}, nil)
			return true
		})
		if err != nil {
			log.Printf("[GLMChatModel] Stream error: %v", err)
		}
	}()

	return sr, nil
}

// WithTools implements model.ToolCallingChatModel.
func (m *GLMChatModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	newModel := &GLMChatModel{
		client:      m.client,
		tools:       tools,
		maxTokens:   m.maxTokens,
		temperature: m.temperature,
	}
	return newModel, nil
}

// Chat is a convenience method for simple system+user prompt → response.
func (m *GLMChatModel) Chat(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	messages := []*schema.Message{
		schema.SystemMessage(systemPrompt),
		schema.UserMessage(userPrompt),
	}
	resp, err := m.Generate(ctx, messages)
	if err != nil {
		return "", err
	}
	return resp.Content, nil
}

// ChatStream is a convenience method for streaming system+user prompt → response.
func (m *GLMChatModel) ChatStream(ctx context.Context, systemPrompt, userPrompt string, callback func(chunk string)) (string, error) {
	messages := []*schema.Message{
		schema.SystemMessage(systemPrompt),
		schema.UserMessage(userPrompt),
	}
	llmMsgs := einoMessagesToLLM(messages)
	full, _, err := m.client.ChatMessagesStream(llmMsgs, func(chunk string) bool {
		callback(chunk)
		return true
	})
	return full, err
}

// ChatMessages is a convenience method for multi-turn conversation.
func (m *GLMChatModel) ChatMessages(ctx context.Context, messages []*schema.Message) (string, error) {
	resp, err := m.Generate(ctx, messages)
	if err != nil {
		return "", err
	}
	return resp.Content, nil
}

// Client returns the underlying llm.Client for advanced use cases.
func (m *GLMChatModel) Client() *llm.Client {
	return m.client
}

func einoMessagesToLLM(msgs []*schema.Message) []llm.Message {
	result := make([]llm.Message, 0, len(msgs))
	for _, msg := range msgs {
		switch msg.Role {
		case schema.System:
			result = append(result, llm.Message{Role: "system", Content: msg.Content})
		case schema.User:
			result = append(result, llm.Message{Role: "user", Content: msg.Content})
		case schema.Assistant:
			content := msg.Content
			// If the assistant message has tool calls, serialize them into the content
			// so the LLM can see what tools were called (for Anthropic compatibility)
			if len(msg.ToolCalls) > 0 {
				// The React agent handles tool call serialization internally through Eino's compose.
				// We just pass the message through - the actual tool call serialization is handled
				// by the Eino framework's tools node.
			}
			result = append(result, llm.Message{Role: "assistant", Content: content})
		case schema.Tool:
			// Anthropic expects tool results as user messages with tool_result content
			// For backward compatibility, format tool results as structured text
			toolContent := fmt.Sprintf("[Tool Result - ID: %s]\n%s", msg.ToolCallID, msg.Content)
			result = append(result, llm.Message{Role: "user", Content: toolContent})
		default:
			result = append(result, llm.Message{Role: "user", Content: msg.Content})
		}
	}
	return result
}

func llmResponseToEino(content string) *schema.Message {
	return &schema.Message{
		Role:    schema.Assistant,
		Content: content,
	}
}

// formatMessagesForLog returns a compact representation for debugging.
func formatMessagesForLog(msgs []*schema.Message) string {
	var result string
	for i, msg := range msgs {
		content := msg.Content
		if len(content) > 80 {
			content = content[:80] + "..."
		}
		result += fmt.Sprintf("[%d] %s: %s\n", i, msg.Role, content)
	}
	return result
}
