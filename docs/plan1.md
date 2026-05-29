# Plan 1: Eino 系统化改造方案

## 一、背景与目标

### 1.1 项目现状

当前 byte-ai（超级个体全栈交付系统）的后端架构：

| 层次 | 现状 | 问题 |
|------|------|------|
| LLM 调用 | `internal/llm/client.go` 手写 HTTP 客户端 | 无流式、无 Tool Calling、无 Callback |
| Pipeline 编排 | `internal/pipeline/*.go` 自研 Stage 接口 | 各 Stage 手拼 prompt 字符串，无模板化 |
| 代码生成 | `generate.go` 一次性 LLM 调用生成完整文件 | 无编辑能力，模型输出格式不稳定 |
| Tool 系统 | 不存在 | 无法让模型自主读文件、编辑代码、运行测试 |
| 可观测性 | 无 | 无法追踪 token 消耗和延迟 |

**Eino 未接入**：README 提到了 CloudWeGo Eino，但 `go.mod` 中没有任何 eino 依赖。

### 1.2 改造目标

1. **引入 Eino 作为底层 AI 编排框架**：替换手写 LLM 调用，接入 ChatModel / Tool / Callback 体系
2. **借鉴 OpenCode 的 Tool 设计**：特别是 edit tool 的 8 层容错替换，大幅提升代码编辑成功率
3. **将 generate 阶段升级为 ReAct Agent**：让模型能自主读文件→编辑→运行测试→修复，而非一次性生成
4. **保持现有架构稳定**：Orchestrator 上层调度、Skill YAML 体系、前端 UI 不变

### 1.3 模型选择

- **主模型**：GLM-4.7（当前 `config.yaml` 已配置）
- **API 地址**：`https://open.bigmodel.cn/api/anthropic`
- **协议**：Anthropic 兼容格式（已有 `llm/client.go` 支持）
- **GLM-4.7 是否支持 Tool Calling**：需要实测验证。若不支持，generate 阶段退回一次性生成 + 后处理模式

---

## 二、技术调研总结

### 2.1 Eino 核心接口

#### ChatModel 接口 (`github.com/cloudwego/eino/components/model`)

```go
// 基础聊天模型
type BaseChatModel interface {
    Generate(ctx context.Context, input []*schema.Message, opts ...Option) (*schema.Message, error)
    Stream(ctx context.Context, input []*schema.Message, opts ...Option) (*schema.StreamReader[*schema.Message], error)
}

// 支持 Tool Calling 的聊天模型
type ToolCallingChatModel interface {
    BaseChatModel
    WithTools(tools []*schema.ToolInfo) (ToolCallingChatModel, error)
}
```

#### Tool 接口 (`github.com/cloudwego/eino/components/tool`)

```go
type BaseTool interface {
    Info(ctx context.Context) (*schema.ToolInfo, error)
}

type InvokableTool interface {
    BaseTool
    InvokableRun(ctx context.Context, argumentsInJSON string, opts ...Option) (string, error)
}
```

#### Message 类型 (`github.com/cloudwego/eino/schema`)

```go
type Message struct {
    Role             RoleType            // "system" | "user" | "assistant" | "tool"
    Content          string
    ToolCalls        []ToolCall          // assistant 发起的工具调用
    ToolCallID       string              // tool 消息对应的调用 ID
    ResponseMeta     *ResponseMeta       // 包含 TokenUsage
    ReasoningContent string              // 思维链内容
}

// 快捷构造
schema.SystemMessage("系统提示")
schema.UserMessage("用户输入")
schema.AssistantMessage("回复", toolCalls)
schema.ToolMessage("工具结果", toolCallID)
```

#### Graph 编排 (`github.com/cloudwego/eino/compose`)

```go
graph := compose.NewGraph[InputType, OutputType]()
graph.AddLambdaNode("clarify", lambda)
graph.AddChatModelNode("model", chatModel)
graph.AddToolsNode("tools", toolsNode)
graph.AddEdge("start", "clarify")
graph.AddEdge("clarify", "end")
runnable, _ := graph.Compile(ctx)
result, _ := runnable.Invoke(ctx, input)
```

#### ReAct Agent (`github.com/cloudwego/eino/flow/agent/react`)

```go
agent, _ := react.NewAgent(ctx, &react.AgentConfig{
    ToolCallingModel: chatModel,
    ToolsConfig: compose.ToolsNodeConfig{
        Tools: []tool.BaseTool{editTool, writeTool, readTool, shellTool},
    },
    MessageModifier: func(ctx context.Context, input []*schema.Message) []*schema.Message {
        return append([]*schema.Message{schema.SystemPrompt(systemPrompt)}, input...)
    },
    MaxStep: 30,
})
result, _ := agent.Generate(ctx, messages)
```

#### Callback 系统 (`github.com/cloudwego/eino/callbacks`)

```go
handler := callbackHelper.NewHandlerHelper().
    Model(&callbackHelper.ModelCallbackHandler{
        OnStart: func(ctx context.Context, info *callbacks.RunInfo, input *schema.Message) context.Context { ... },
        OnEnd: func(ctx context.Context, info *callbacks.RunInfo, output *schema.Message) context.Context { ... },
    }).
    Tool(&callbackHelper.ToolCallbackHandler{
        OnStart: func(ctx context.Context, info *callbacks.RunInfo, input *tool.CallbackInput) context.Context { ... },
        OnEnd: func(ctx context.Context, info *callbacks.RunInfo, output *tool.CallbackOutput) context.Context { ... },
    }).
    Handler()

// 使用
result, _ := runnable.Invoke(ctx, input, compose.WithCallbacks(handler))
```

### 2.2 OpenCode 核心架构（可借鉴）

OpenCode 是 TypeScript 实现的 AI 编程 CLI，其核心设计：

#### Tool 定义模式

每个 Tool 由三部分组成：
- `*.txt` — 工具描述（给模型看的 prompt）
- `*.ts` — 工具实现（Schema 参数定义 + execute 函数）
- 通过 `Tool.define(id, init)` 注册

#### edit 工具的 8 层容错替换（核心创新）

OpenCode 的 `edit.ts` 实现了一个渐进式替换策略，解决"模型生成的 oldString 和文件实际内容有微小差异"的问题：

```
第1层: SimpleReplacer          — 精确字符串匹配
第2层: LineTrimmedReplacer     — 逐行 trim 后匹配
第3层: BlockAnchorReplacer     — 首尾行锚点 + Levenshtein 距离打分
第4层: WhitespaceNormalizedReplacer — 空白归一化后匹配
第5层: IndentationFlexibleReplacer — 缩进无关匹配
第6层: EscapeNormalizedReplacer    — 转义字符归一化
第7层: TrimmedBoundaryReplacer     — 边界 trim 匹配
第8层: ContextAwareReplacer        — 上下文感知匹配（≥3行，50%行匹配）
```

每层都是 Replacer 生成器模式：`func(content, find string) Generator<string>`，按优先级逐层尝试，找到第一个唯一匹配即停止。

#### write 工具

- 整文件写入，自动创建目录
- 写入后自动执行 formatter
- 写入后查询 LSP 诊断，将错误反馈给模型

#### shell 工具

- 带 tree-sitter 解析命令，提取涉及的文件路径
- 权限控制（哪些目录允许操作）
- 超时机制（默认 2 分钟）
- 输出截断（避免 token 浪费）

#### Agent 系统

内置 5 种 Agent，每种有独立的工具权限：
- `build` — 主编码 agent，可使用所有工具
- `plan` — 只读规划，禁止 edit/write
- `explore` — 快速搜索，只用 grep/glob/read
- `general` — 通用子任务，并行执行
- `compaction` — 上下文压缩

---

## 三、改造步骤

### Step 1: 引入 Eino 依赖 + ChatModel 适配器

**新建文件**: `internal/eino/model.go`

#### 1.1 添加依赖

```bash
cd backend
go get github.com/cloudwego/eino
```

#### 1.2 实现 ChatModel 适配器

将现有 `llm.Client` 包装为 Eino 的 `model.BaseChatModel` 接口：

```go
package eino

import (
    "context"
    "io"
    "github.com/cloudwego/eino/schema"
    "github.com/cloudwego/eino/components/model"
    "github.com/super-individual/backend/internal/llm"
)

// GLMChatModel wraps the existing llm.Client to implement Eino's ChatModel interface.
type GLMChatModel struct {
    client      *llm.Client
    tools       []*schema.ToolInfo
    maxTokens   int
    temperature float64
}

func NewGLMChatModel(client *llm.Client, maxTokens int, temperature float64) *GLMChatModel {
    return &GLMChatModel{client: client, maxTokens: maxTokens, temperature: temperature}
}

// Generate implements model.BaseChatModel
func (m *GLMChatModel) Generate(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
    // 1. 将 []*schema.Message 转为 []llm.Message
    // 2. 调用 m.client.ChatMessages(messages)
    // 3. 将结果包装为 *schema.Message 返回
}

// Stream implements model.BaseChatModel
func (m *GLMChatModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
    // 1. 将 []*schema.Message 转为 []llm.Message
    // 2. 调用 m.client.ChatMessagesStream(messages, callback)
    // 3. 将 stream 包装为 *schema.StreamReader[*schema.Message]
}

// WithTools implements model.ToolCallingChatModel (如果 GLM-4.7 支持)
func (m *GLMChatModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
    // 返回新的实例，附带 tools 信息
}
```

#### 1.3 消息转换工具

```go
// einoMessagesToLLM 将 Eino schema.Message 转为 llm.Message
func einoMessagesToLLM(msgs []*schema.Message) []llm.Message { ... }

// llmResponseToEino 将 llm 返回内容转为 schema.Message
func llmResponseToEino(content string) *schema.Message { ... }
```

**验证**: `go build ./...` 编译通过，能通过 Eino ChatModel 调用 GLM-4.7 并拿到响应。

---

### Step 2: 实现 Eino Tool 系统

**新建目录**: `internal/eino/tool/`

#### 2.1 FileEditTool — 核心工具（移植 OpenCode edit.ts）

**文件**: `internal/eino/tool/edit.go`

参数定义：
```go
type EditParams struct {
    FilePath   string `json:"filePath"   jsonschema:"description=The absolute path to the file to modify"`
    OldString  string `json:"oldString"  jsonschema:"description=The text to replace"`
    NewString  string `json:"newString"  jsonschema:"description=The text to replace it with"`
    ReplaceAll bool   `json:"replaceAll" jsonschema:"description=Replace all occurrences of oldString"`
}
```

8 层 Replacer 移植（Go 版本）：

```go
// Replacer 是一个生成器函数，尝试在 content 中找到与 find 匹配的子串
type Replacer func(content, find string) iter.Seq[string]

// 按优先级排列的 replacer 链
var replacers = []Replacer{
    SimpleReplacer,              // 精确匹配
    LineTrimmedReplacer,         // 逐行 trim
    BlockAnchorReplacer,         // 首尾锚点 + Levenshtein 打分
    WhitespaceNormalizedReplacer,// 空白归一化
    IndentationFlexibleReplacer, // 缩进无关
    EscapeNormalizedReplacer,    // 转义归一化
    TrimmedBoundaryReplacer,     // 边界 trim
    ContextAwareReplacer,        // 上下文感知（≥3行，50%匹配）
}

// Replace 尝试用 replacer 链替换 content 中的 oldString 为 newString
func Replace(content, oldString, newString string, replaceAll bool) (string, error) {
    for _, replacer := range replacers {
        for match := range replacer(content, oldString) {
            idx := strings.Index(content, match)
            if idx == -1 { continue }
            if replaceAll {
                return strings.ReplaceAll(content, match, newString), nil
            }
            // 检查唯一性
            lastIdx := strings.LastIndex(content, match)
            if idx != lastIdx { continue } // 不唯一，跳到下一层
            return content[:idx] + newString + content[idx+len(match):], nil
        }
    }
    return "", fmt.Errorf("could not find oldString in file")
}
```

Levenshtein 距离计算（用于 BlockAnchorReplacer 的相似度打分）：

```go
func levenshtein(a, b string) int {
    // 标准动态规划实现
}
```

Tool 注册（实现 Eino `InvokableTool` 接口）：

```go
type FileEditTool struct {
    workspace *workspace.Workspace
}

func (t *FileEditTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
    return &schema.ToolInfo{
        Name: "file_edit",
        Desc: "Performs exact string replacements in files with fuzzy matching fallback",
        ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
            "filePath":   {Type: "string", Desc: "The absolute path to the file"},
            "oldString":  {Type: "string", Desc: "The text to find and replace"},
            "newString":  {Type: "string", Desc: "The replacement text"},
            "replaceAll": {Type: "boolean", Desc: "Replace all occurrences", Default: false},
        }),
    }, nil
}

func (t *FileEditTool) InvokableRun(ctx context.Context, argsJSON string, opts ...tool.Option) (string, error) {
    var params EditParams
    json.Unmarshal([]byte(argsJSON), &params)
    // 1. 读取文件
    // 2. 调用 Replace(content, oldString, newString, replaceAll)
    // 3. 写回文件
    // 4. 返回 diff 信息
}
```

#### 2.2 FileWriteTool

**文件**: `internal/eino/tool/write.go`

```go
type WriteParams struct {
    FilePath string `json:"filePath" jsonschema:"description=The absolute path to write"`
    Content  string `json:"content"  jsonschema:"description=The file content to write"`
}
```

功能：
- 整文件写入，自动创建目录
- 写入后执行 formatter（如有配置）
- 返回写入成功/失败状态

#### 2.3 FileReadTool

**文件**: `internal/eino/tool/read.go`

```go
type ReadParams struct {
    FilePath string `json:"filePath" jsonschema:"description=The file path to read"`
    Offset   int    `json:"offset"   jsonschema:"description=Line offset to start reading from"`
    Limit    int    `json:"limit"    jsonschema:"description=Number of lines to read"`
}
```

功能：
- 读取文件内容，带行号前缀
- 支持截断大文件
- 支持读取目录结构

#### 2.4 ShellTool

**文件**: `internal/eino/tool/shell.go`

```go
type ShellParams struct {
    Command     string `json:"command"     jsonschema:"description=The shell command to execute"`
    WorkingDir  string `json:"workingDir"  jsonschema:"description=Working directory"`
    Timeout     int    `json:"timeout"     jsonschema:"description=Timeout in milliseconds, default 120000"`
}
```

功能：
- 执行 shell 命令（用于 `npm test`, `npm run lint` 等）
- 带超时控制（默认 120 秒）
- 输出截断（超过限制时保留末尾部分）

#### 2.5 GrepTool

**文件**: `internal/eino/tool/grep.go`

```go
type GrepParams struct {
    Pattern string `json:"pattern" jsonschema:"description=The regex pattern to search for"`
    Path    string `json:"path"    jsonschema:"description=The directory to search in"`
    Include string `json:"include" jsonschema:"description=File glob pattern to include, e.g. *.js"`
}
```

#### 2.6 GlobTool

**文件**: `internal/eino/tool/glob.go`

```go
type GlobParams struct {
    Pattern string `json:"pattern" jsonschema:"description=The glob pattern to match files"`
    Path    string `json:"path"    jsonschema:"description=The directory to search in"`
}
```

#### 2.7 Tool 注册表

**文件**: `internal/eino/tool/registry.go`

```go
// NewToolSet 为 generate 阶段创建完整的工具集
func NewToolSet(ws *workspace.Workspace) []tool.BaseTool {
    return []tool.BaseTool{
        NewFileEditTool(ws),
        NewFileWriteTool(ws),
        NewFileReadTool(ws),
        NewShellTool(ws),
        NewGrepTool(ws),
        NewGlobTool(ws),
    }
}
```

**验证**: 编写单元测试验证 FileEditTool 的 8 层替换逻辑覆盖各种容错场景。

---

### Step 3: 改造 generate 阶段为 ReAct Agent（或增强模式）

**文件**: 改造 `internal/pipeline/generate.go`

这是改动最大、效果最明显的一步。

#### 方案 A：GLM-4.7 支持 Tool Calling → ReAct Agent

```go
func (s *GenerateStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
    chatModel := eino.NewGLMChatModel(s.llm, s.cfg.Model.MaxTokens, s.cfg.Model.Temperature)
    tools := eino_tool.NewToolSet(s.ws)

    agent, err := react.NewAgent(ctx, &react.AgentConfig{
        ToolCallingModel: chatModel,
        ToolsConfig: compose.ToolsNodeConfig{
            Tools: tools,
        },
        MessageModifier: func(ctx context.Context, input []*schema.Message) []*schema.Message {
            return append([]*schema.Message{
                schema.SystemMessage(s.buildSystemPrompt(...)),
            }, input...)
        },
        MaxStep: 30,
    })

    messages := []*schema.Message{
        schema.UserMessage(s.buildPrompt(requirement, design, subTasks, locations)),
    }

    result, err := agent.Generate(ctx, messages)
    // 解析 result → StageOutput
}
```

#### 方案 B：GLM-4.7 不支持 Tool Calling → 增强模式

保持一次性生成，但增加后处理：
1. 生成后解析文件
2. 自动应用 diff
3. 运行 lint
4. 如果失败，将错误反馈给模型，再次生成（fix loop）

```go
func (s *GenerateStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
    // 使用 Eino ChatModel（而非直接 llm.Client）
    chatModel := eino.NewGLMChatModel(s.llm, ...)

    messages := []*schema.Message{
        schema.SystemMessage(systemPrompt),
        schema.UserMessage(userPrompt),
    }

    resp, err := chatModel.Generate(ctx, messages,
        compose.WithCallbacks(observeCallback),  // 可观测性
    )

    // 解析生成的文件
    generatedFiles := s.extractGeneratedFiles(resp.Content)

    // 将结果写入 workspace（通过 develop stage）
    return &StageOutput{...}, nil
}
```

**注意**：`GenerateStage` 仍然实现 `Stage` 接口，对外行为不变。内部实现替换为 Eino。

---

### Step 4: 改造其他 Stage 为 Eino 调用

**文件**: 改造 `internal/pipeline/clarify.go`, `design.go`, `plan.go`, `locate.go`, `review.go`

这些 Stage 的改造模式统一：

```go
// 改造前（各 stage 内部）
func (s *ClarifyStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
    systemPrompt := s.buildSystemPrompt(...)
    userPrompt := s.buildPrompt(...)
    resp, _, err := s.llm.Chat(userPrompt, systemPrompt)  // 直接调 llm.Client
    // ...
}

// 改造后
func (s *ClarifyStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
    chatModel := s.getEinoModel()  // 获取 Eino ChatModel 实例

    messages := []*schema.Message{
        schema.SystemMessage(systemPrompt),
        schema.UserMessage(userPrompt),
    }

    resp, err := chatModel.Generate(ctx, messages,
        compose.WithCallbacks(s.observeCallback),  // 可观测性
    )

    // 解析 resp.Content → StageOutput（逻辑不变）
    return s.parseResponse(resp.Content)
}
```

改动要点：
- `s.llm.Chat(prompt, system)` → `chatModel.Generate(ctx, messages)`
- 加入 Callback 追踪
- Skill YAML 模板渲染逻辑不变

---

### Step 5: 可观测性（加分项）

**新建文件**: `internal/eino/observe.go`

#### 5.1 Callback 实现

```go
type ObserveCallback struct {
    pipelineID string
    eventChan  chan OrchestratorEvent
}

func NewObserveCallback(pipelineID string, ch chan OrchestratorEvent) *ObserveCallback {
    return &ObserveCallback{pipelineID: pipelineID, eventChan: ch}
}

func (c *ObserveCallback) OnModelStart(ctx context.Context, info *callbacks.RunInfo, input *schema.Message) context.Context {
    // 记录开始时间
    return context.WithValue(ctx, "start_time", time.Now())
}

func (c *ObserveCallback) OnModelEnd(ctx context.Context, info *callbacks.RunInfo, output *schema.Message) context.Context {
    start, _ := ctx.Value("start_time").(time.Time)
    duration := time.Since(start)

    var tokens int
    if output.ResponseMeta != nil && output.ResponseMeta.Usage != nil {
        tokens = output.ResponseMeta.Usage.TotalTokens
    }

    c.eventChan <- OrchestratorEvent{
        Type:       "model_call",
        PipelineID: c.pipelineID,
        Data: map[string]interface{}{
            "stage":    info.ComponentName,
            "tokens":   tokens,
            "duration": duration.Milliseconds(),
            "cost":     float64(tokens) * 0.00001, // 估算成本
        },
    }
    return ctx
}
```

#### 5.2 数据聚合

每次 Pipeline 运行结束时，汇总所有 model call 的 token 消耗和延迟：

```go
type PipelineMetrics struct {
    TotalTokens   int     `json:"total_tokens"`
    TotalDuration int64   `json:"total_duration_ms"` // 总耗时
    TotalCost     float64 `json:"total_cost"`
    StageMetrics  map[string]*StageMetric `json:"stage_metrics"`
}
```

这些指标通过 SSE 推送到前端展示。

---

### Step 6: 更新配置

**文件**: `internal/config/config.go`, `config.yaml`

```yaml
# config.yaml 更新
model:
  provider: "glm"
  api_key: "2d8e511293aa45d38cb6595ab23392ab.AW2D2lC3HXzbAwMt"
  base_url: "https://open.bigmodel.cn/api/anthropic"
  model: "glm-4.7"
  max_tokens: 16384
  temperature: 0.2

# 新增：按 stage 覆盖模型配置（可选）
model_overrides:
  generate:
    max_tokens: 32768
    temperature: 0.1
  review:
    temperature: 0.0
```

```go
// config.go 新增
type ModelOverride struct {
    MaxTokens   int     `yaml:"max_tokens"`
    Temperature float64 `yaml:"temperature"`
    Model       string  `yaml:"model"`
}

type Config struct {
    // ...existing fields...
    ModelOverrides map[string]*ModelOverride `yaml:"model_overrides"`
}
```

---

## 四、文件清单

### 新建文件

| 文件 | 用途 |
|------|------|
| `internal/eino/model.go` | GLM-4.7 ChatModel 适配器 |
| `internal/eino/tool/edit.go` | FileEditTool（8 层容错替换） |
| `internal/eino/tool/write.go` | FileWriteTool |
| `internal/eino/tool/read.go` | FileReadTool |
| `internal/eino/tool/shell.go` | ShellTool |
| `internal/eino/tool/grep.go` | GrepTool |
| `internal/eino/tool/glob.go` | GlobTool |
| `internal/eino/tool/registry.go` | Tool 注册表 |
| `internal/eino/observe.go` | 可观测性 Callback |
| `internal/eino/tool/edit_test.go` | FileEditTool 单元测试 |

### 改造文件

| 文件 | 改动内容 |
|------|---------|
| `go.mod` | 添加 `github.com/cloudwego/eino` 依赖 |
| `internal/pipeline/generate.go` | 内部替换为 Eino ReAct Agent 或增强模式 |
| `internal/pipeline/clarify.go` | `s.llm.Chat` → `chatModel.Generate` |
| `internal/pipeline/design.go` | 同上 |
| `internal/pipeline/plan.go` | 同上 |
| `internal/pipeline/locate.go` | 同上 |
| `internal/pipeline/review.go` | 同上 |
| `internal/config/config.go` | 新增 ModelOverrides 字段 |
| `config.yaml` | 更新模型配置 |

### 不动文件

| 文件 | 理由 |
|------|------|
| `internal/orchestrator/orchestrator.go` | 上层调度逻辑不变 |
| `internal/pipeline/stage.go` | Stage 接口定义不变 |
| `internal/pipeline/store.go` | 状态持久化不变 |
| `internal/pipeline/intervention.go` | 人工介入不变 |
| `internal/pipeline/fixloop.go` | Fix loop 逻辑不变 |
| `internal/skill/skill.go` | Skill YAML 体系不变 |
| `internal/workspace/workspace.go` | Workspace 操作不变 |
| `frontend/` | 前端暂不改动 |
| `desktop-app/` | 桌面端暂不改动 |

---

## 五、执行优先级与时间估算

### P0 — 核心价值（2-3 天）

| 步骤 | 工作量 | 说明 |
|------|--------|------|
| Step 1: Eino 依赖 + ChatModel 适配器 | 0.5 天 | 基础设施 |
| Step 2a: FileEditTool（8 层容错） | 1 天 | 从 OpenCode 移植，含测试 |
| Step 3: generate 阶段改造 | 1 天 | 方案 A/B 取决于 Tool Calling 支持 |

### P1 — 增强（1-2 天）

| 步骤 | 工作量 | 说明 |
|------|--------|------|
| Step 2b-2f: 其他 Tool | 0.5 天 | write/read/shell/grep/glob |
| Step 4: 其他 Stage Eino 化 | 1 天 | clarify/design/plan/locate/review |

### P2 — 加分项（1 天）

| 步骤 | 工作量 | 说明 |
|------|--------|------|
| Step 5: 可观测性 | 0.5 天 | Callback + 指标聚合 |
| Step 6: 多模型配置 | 0.5 天 | config 调整 |

---

## 六、验证计划

### 6.1 编译验证

```bash
cd backend
go mod tidy
go build ./...
```

### 6.2 模型调用验证

启动后端，通过 API 发送请求：

```bash
curl -X POST http://localhost:8083/api/pipeline/start \
  -H "Content-Type: application/json" \
  -d '{"input": "在文章列表卡片上增加阅读量字段展示"}'
```

确认 GLM-4.7 通过 Eino ChatModel 接口调用成功。

### 6.3 Tool 验证

```bash
cd backend
go test ./internal/eino/tool/ -v -run TestFileEditTool
```

测试用例覆盖：
- 精确匹配替换
- 缩进差异容错
- 空白差异容错
- 多匹配项处理
- 不存在文本的错误处理

### 6.4 端到端验证

在 Conduit 仓库上跑 L1 级需求：
1. "文章列表加阅读量字段"（纯前端）
2. "文章详情页新增字数统计"（纯前端）
3. 确认 clarify → design → plan → locate → generate → develop → test 全流程通过

### 6.5 Lint/测试验证

生成的代码需要通过：
- `npm run lint`（ESLint）
- `npm test`（如有测试用例）

---

## 七、风险与应对

| 风险 | 影响 | 应对 |
|------|------|------|
| GLM-4.7 不支持 Tool Calling | ReAct Agent 无法使用 | 退回方案 B（增强模式），用 Tool 做 post-processing |
| Eino 与 GLM API 兼容性问题 | ChatModel 适配失败 | 保持 `llm.Client` 作为 fallback，Eino 作为可选层 |
| 8 层 Replacer 移植引入 bug | 编辑成功率下降 | 编写完整单元测试，逐层验证 |
| 时间不够（12 天 DDL） | 无法完成所有步骤 | 严格按 P0 → P1 → P2 优先级执行 |
| doubao-seed-2.0 与 GLM-4.7 prompt 风格差异 | 输出格式不稳定 | Skill YAML 中针对模型调整 prompt |
