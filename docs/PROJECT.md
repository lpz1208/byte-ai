# byte-ai — 超级个体全栈交付系统

## 项目简介

byte-ai 是一个 AI 驱动的全栈代码交付系统。用户用自然语言描述需求，系统自动完成：需求分析 → 产品设计 → 技术规划 → 文件定位 → 代码生成 → 测试 → 审查 → 部署 的完整流水线。

核心能力：
- **多阶段 AI 流水线**：10 个阶段串联协作，从需求到部署全自动
- **ReAct Agent 模式**：代码生成阶段使用 ReAct Agent，AI 可自主读文件、编辑代码、运行测试、修复问题
- **多模型支持**：DeepSeek / GLM / Doubao / OpenAI 一行环境变量即可切换
- **人工介入**：关键节点（需求澄清、代码审查、部署审批）可暂停等待人工确认
- **桌面应用**：基于 Wails v2 + Vue 3 的跨平台桌面客户端

---

## 技术栈

| 层 | 技术 | 说明 |
|---|------|------|
| 后端框架 | Go 1.23 + Gin | HTTP API + WebSocket + SSE |
| AI 编排 | CloudWeGo Eino v0.9.2 | ChatModel 适配、Tool 系统、ReAct Agent |
| 前端（桌面） | Wails v2 + Vue 3 + Pinia | 跨平台桌面应用 |
| 前端（Web） | Vue 3 + Vite + Axios | 独立 Web 前端 |
| 配置 | YAML + 环境变量 | config.yaml 为默认，环境变量覆盖 |
| 存储 | JSON 文件 | Pipeline 状态持久化到 `data/pipelines/` |
| LLM 协议 | OpenAI 兼容 + Anthropic 兼容 | 自动检测 API 类型 |

---

## 项目结构

```
byte-ai/
├── backend/                          # Go 后端（核心）
│   ├── cmd/server/main.go            # 入口：加载配置、启动服务
│   ├── config.yaml                   # 运行时配置（模型、端口、流水线）
│   ├── .env.example                  # 环境变量参考
│   ├── go.mod
│   ├── skills/                       # 7 个 YAML 技能定义（prompt 模板）
│   │   ├── clarify.yaml              # 需求分析
│   │   ├── design.yaml               # 产品设计
│   │   ├── plan.yaml                 # 技术规划
│   │   ├── locate.yaml               # 文件定位
│   │   ├── generate.yaml             # 代码生成
│   │   ├── test.yaml                 # 测试
│   │   └── review.yaml               # 代码审查
│   ├── data/
│   │   ├── pipelines/                # Pipeline 状态 JSON 存储
│   │   └── sandboxes/                # 按 Pipeline 隔离的代码沙箱
│   └── internal/
│       ├── config/config.go          # 配置结构体 + 加载/校验
│       ├── llm/client.go             # LLM HTTP 客户端（OpenAI + Anthropic 双协议）
│       ├── eino/                     # Eino AI 框架集成
│       │   ├── model.go              # GLMChatModel：适配 llm.Client → Eino 接口
│       │   └── tool/                 # 6 个 AI 工具
│       │       ├── registry.go       # NewToolSet() 工厂
│       │       ├── edit.go           # 文件编辑（8 层容错替换）
│       │       ├── write.go          # 文件写入
│       │       ├── read.go           # 文件读取（行号 + 分页）
│       │       ├── shell.go          # Shell 命令执行
│       │       ├── grep.go           # 正则搜索
│       │       └── glob.go           # Glob 文件匹配
│       ├── orchestrator/             # 流水线调度核心
│       │   └── orchestrator.go       # Start/Resume/Abort + run() 主循环
│       ├── pipeline/                 # 10 个流水线阶段
│       │   ├── stage.go              # Stage 接口 + PipelineState 定义
│       │   ├── clarify.go            # 需求分析（含人工澄清问答）
│       │   ├── design.go             # 产品设计蓝图
│       │   ├── plan.go               # 技术实施计划（数据模型/API/子任务）
│       │   ├── locate.go             # 文件定位（精确到函数级别）
│       │   ├── generate.go           # 代码生成（标准模式 + ReAct Agent 模式）
│       │   ├── develop.go            # 代码写入磁盘（diff 应用）
│       │   ├── test.go               # 自动化测试（npm test / go test）
│       │   ├── review.go             # AI 代码审查
│       │   ├── deploy.go             # Git 暂存 + 部署审批
│       │   ├── knowledge.go          # 知识沉淀写入 .super-individual/
│       │   ├── coordinate.go         # 多流水线协调
│       │   ├── adaptive.go           # 复杂度自适应阶段选择
│       │   ├── helpers.go            # 公共工具函数
│       │   ├── diff.go               # Diff 解析/应用
│       │   ├── store.go              # Pipeline JSON 持久化
│       │   └── fixloop.go            # 修复循环状态追踪
│       ├── server/                   # HTTP 服务
│       │   ├── router.go             # Gin 路由 + REST API + SSE
│       │   └── ws.go                 # WebSocket Hub
│       ├── skill/skill.go            # YAML 技能加载 + Go 模板渲染
│       ├── sandbox/sandbox.go        # 沙箱创建（从模板目录拷贝）
│       ├── workspace/workspace.go    # 文件系统操作 + SafePath 安全防护
│       └── wsmanager/manager.go      # 工作空间管理
├── desktop-app/                      # Wails v2 桌面应用
│   ├── main.go                       # Wails 入口
│   ├── app.go                        # 前端 API 绑定 + SSE 事件
│   └── frontend/                     # Vue 3 前端（Wails 内嵌）
│       └── src/
│           ├── views/                # HomeView, PipelineDetailView
│           ├── stores/               # Pinia 状态管理
│           └── wailsjs/              # 自动生成的 Wails 绑定
├── frontend/                         # 独立 Web 前端（与桌面端不同实现）
│   └── src/
│       ├── components/               # ChatPanel, CodePreview, PipelinePanel
│       └── api/                      # Axios HTTP + WebSocket 客户端
└── docs/
    ├── plan1.md                      # Eino 系统化改造方案
    └── PROJECT.md                    # 本文档
```

---

## 流水线详解

### 阶段顺序

```
clarify → design → plan → locate → generate → develop → test → review → deploy → knowledge
```

### 各阶段数据流

```
User Input (自然语言需求)
    │
    ▼ clarify       LLM 分析 → {user_story, acceptance_criteria, questions, complexity}
    │               有疑问时暂停，等待人工回答
    │
    ▼ design        LLM 设计 → {description, ux_flow, ui_components, edge_cases}
    │               暂停等待人工审批
    │
    ▼ plan          LLM 规划 → {data_model, api_endpoints, sub_tasks, file_paths}
    │
    ▼ locate        LLM 定位 → {locations: [{task_id, file_path, change_type, target_function}]}
    │               读取实际文件内容作为上下文
    │
    ▼ generate      LLM/Agent 生成代码
    │               ├─ 标准模式：一次性生成 <<<FILE:...>>> 格式
    │               └─ Agent 模式：ReAct 循环（读文件→编辑→运行测试→修复）
    │               暂停等待人工审批
    │
    ▼ develop       将代码写入沙箱文件系统（支持 diff 应用）
    │
    ▼ test          运行 npm test / go test
    │               如果失败 + fix_loop 启用 → 跳回 generate 重试
    │
    ▼ review        LLM 审查代码 → {summary, score, issues, approved}
    │
    ▼ deploy        Git 暂存 + 生成 commit message + 创建回滚 stash
    │               暂停等待人工审批
    │
    ▼ knowledge     捕获模式写入 .super-individual/knowledge-*.md
```

### 修复循环

```
test 失败 → fixLoop.ShouldRetry()? → Yes → 跳回 generate（携带错误上下文）
                                      → No  → 继续下一阶段
```

### 自适应流水线

根据需求复杂度自动裁剪阶段数量：
- `trivial`：3 阶段（clarify → generate → develop）
- `simple`：5 阶段
- `normal`：7 阶段
- `complex`：全部 10 阶段

---

## 快速开始

### 1. 配置模型

**方式一：环境变量（推荐）**
```bash
# DeepSeek
export DEEPSEEK_API_KEY=sk-your-key
export DEEPSEEK_MODEL=deepseek-chat

# 或 GLM
export GLM_API_KEY=your-key
export GLM_MODEL=glm-4.7

# 或 Doubao
export DOUBAO_API_KEY=your-key
export DOUBAO_MODEL=doubao-seed-2.0
```

**方式二：修改 config.yaml**
```yaml
model:
  provider: "deepseek"
  api_key: "sk-your-key"
  base_url: "https://api.deepseek.com/v1"
  model: "deepseek-chat"
  max_tokens: 16384
  temperature: 0.2
```

### 2. 启动后端

```bash
cd backend
go run ./cmd/server/
# 服务启动在 :8083
```

### 3. 验证

```bash
# 健康检查
curl http://localhost:8083/healthz

# 启动流水线
curl -X POST http://localhost:8083/api/pipeline/start \
  -H "Content-Type: application/json" \
  -d '{"input": "在文章列表页增加阅读量展示"}'
```

### 4. 启动桌面应用（可选）

```bash
cd desktop-app
wails dev
```

---

## API 端点

| 方法 | 路径 | 说明 |
|------|------|------|
| `GET` | `/healthz` | 健康检查 |
| `POST` | `/api/pipeline/start` | 启动新流水线 |
| `GET` | `/api/pipeline/status/:id` | 查询流水线状态 |
| `POST` | `/api/pipeline/input` | 注入人工输入 |
| `POST` | `/api/pipeline/resume/:id` | 恢复暂停/失败的流水线 |
| `GET` | `/api/pipeline/list` | 列出所有流水线 |
| `DELETE` | `/api/pipeline/:id` | 删除流水线 |
| `GET` | `/api/pipeline/stream/:id` | SSE 实时事件流 |
| `GET` | `/ws/pipeline` | WebSocket 连接 |
| `POST` | `/api/chat` | 简单 LLM 对话 |
| `GET` | `/api/workspace/files/:id` | 获取沙箱文件列表 |
| `GET` | `/api/workspace/file/:id/*path` | 读取沙箱文件 |
| `POST` | `/api/workspace/create` | 创建工作空间 |
| `DELETE` | `/api/workspace/:id` | 删除工作空间 |

---

## 关键设计决策

### 为什么用 Eino？
Eino 提供了统一的 ChatModel / Tool / Callback 接口，避免与特定 LLM SDK 绑定。ReAct Agent 开箱即用，Tool Calling 支持 OpenAI 和 Anthropic 两种协议。

### 为什么有 Sandbox？
每个 Pipeline 创建独立的文件系统副本，避免并行流水线互相干扰。所有代码生成和测试在沙箱内完成，不会污染原始项目。

### 为什么人工介入节点可暂停？
代码生成质量无法 100% 保证。在关键节点（需求澄清、代码审查、部署）暂停等待人工确认，降低出错风险。

### Agent 模式 vs 标准模式
- **标准模式**：一次性生成所有代码，速度快但可能出错
- **Agent 模式**：AI 可自主读文件 → 编辑 → 运行测试 → 修复，循环最多 30 步，质量更高但耗 token

---

## 开发指南

### 运行测试
```bash
cd backend
go test ./...
```

### 添加新的流水线阶段
1. 在 `internal/pipeline/` 创建新文件，实现 `Stage` 接口
2. 在 `orchestrator.go` 的 `registerStages()` 中注册
3. 在 `config.yaml` 的 `pipeline.stages` 中添加
4. 在 `stage.go` 的 `StageNames()` 和 `StageMetas()` 中添加元数据

### 添加新的 AI Tool
1. 在 `internal/eino/tool/` 创建新文件，实现 `BaseTool` + `InvokableTool` 接口
2. 在 `registry.go` 的 `NewToolSet()` 中注册

### 添加新的模型 Provider
1. 在 `cmd/server/main.go` 的 provider 优先级链中添加环境变量检测
2. 如果是新型协议（非 OpenAI/Anthropic），在 `llm/client.go` 中添加对应实现
