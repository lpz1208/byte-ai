# 超级个体全栈交付系统

> 一个基于AI的全栈项目端到端交付平台，让产品经理通过对话即可完成从需求到代码部署的全流程。

## 项目概述

本项目实现了一个"超级个体"全栈交付系统，核心功能包括：

- **需求澄清**：AI自动解析PM的自然语言需求，识别模糊点并主动追问
- **方案设计**：自动设计技术方案，包括数据模型、API、前端组件
- **代码生成**：基于设计方案生成前后端代码和测试
- **自动化测试**：Lint检查、单元测试、集成测试
- **智能审查**：AI辅助代码审查，识别安全和性能问题
- **知识沉淀**：将需求-方案-代码结构化存储，反哺后续需求

## 技术栈

### 前端
- Vue 3 + TypeScript
- Element Plus
- Pinia（状态管理）
- Monaco Editor（代码预览）
- WebSocket（实时通信）

### 后端
- Go 1.23
- Gin（Web框架）
- CloudWeGo Eino（AI编排框架）
- 豆包 doubao-seed-2.0 lite（AI模型）

### 目标仓库
- Conduit（React + Express + PostgreSQL）

## 快速开始

### 前置要求

- Go 1.23+
- Node.js 18+
- PostgreSQL 14+（Conduit需要）
- 豆包API Key

### 1. 克隆Conduit仓库

```bash
cd workspace
git clone https://github.com/TonyMckes/conduit-realworld-example-app.git conduit
cd conduit
npm install
```

### 2. 配置环境变量

```bash
export DOUBAO_API_KEY="ark-2af51d30-ed70-4061-a2cd-74f454ccc4e8-2282e"
export DOUBAO_MODEL="ep-20260514110933-mzh58"
```

### 3. 启动后端服务

```bash
cd backend
go mod tidy
go run cmd/server/main.go
```

后端服务将在 http://localhost:8080 启动

### 4. 启动前端服务

```bash
cd frontend
npm install
npm run dev
```

前端服务将在 http://localhost:5173 启动

## 项目结构

```
super-individual/
├── frontend/              # Vue 3 前端
│   ├── src/
│   │   ├── components/   # 组件
│   │   │   ├── ChatPanel.vue       # 聊天面板
│   │   │   ├── PipelinePanel.vue   # 流程监控
│   │   │   └── CodePreview.vue     # 代码预览
│   │   ├── api/          # API客户端
│   │   ├── stores/       # Pinia stores
│   │   └── App.vue
│   ├── package.json
│   └── vite.config.ts
│
├── backend/              # Gin 后端
│   ├── cmd/server/       # 服务入口
│   ├── internal/
│   │   ├── agent/        # Agent实现
│   │   ├── orchestrator/ # 流程编排
│   │   ├── skill/        # Skill注册表
│   │   ├── tool/         # 工具集
│   │   ├── storage/      # 存储层
│   │   ├── server/       # HTTP服务器
│   │   └── config/       # 配置
│   ├── skills/           # Skill定义
│   └── go.mod
│
├── workspace/            # Conduit 仓库
│   └── conduit/
│
└── docs/                 # 文档
```

## 核心流程

```
用户输入需求
      │
      ▼
┌─────────────┐
│ 需求澄清Agent │
│ - 识别模糊点 │
│ - 主动追问   │
└──────┬──────┘
       │ (需要澄清?)
       ├──────────┐
       │          ▼
       │     用户反馈
       │          │
       ▼          ▼
┌─────────────┐
│ 方案设计Agent │
│ - 数据模型   │
│ - API设计    │
│ - 前端设计   │
└──────┬──────┘
       │
       ▼
┌─────────────┐
│ 模块定位Agent │
│ - AST解析    │
│ - 语义检索   │
│ - 调用图分析 │
└──────┬──────┘
       │
       ▼
┌─────────────┐
│ 代码生成Agent │
│ - 选择Skill │
│ - 生成代码   │
└──────┬──────┘
       │
       ▼
┌─────────────┐
│ 测试验证Agent │
│ - Lint检查  │
│ - 单元测试   │
│ - 自动修复   │
└──────┬──────┘
       │
       ▼
┌─────────────┐
│ 交付评审Agent │
│ - 代码审查  │
│ - PR生成    │
└──────┬──────┘
       │
       ▼
┌─────────────┐
│ 知识沉淀Agent │
│ - 提取模式  │
│ - 更新知识库 │
└─────────────┘
```

## API文档

### Pipeline

#### 启动Pipeline
```http
POST /api/pipeline/start
Content-Type: application/json

{
  "input": "我想给文章加一个阅读量功能"
}
```

#### 获取Pipeline状态
```http
GET /api/pipeline/status/:id
```

#### 注入人工输入
```http
POST /api/pipeline/input
Content-Type: application/json

{
  "pipeline_id": "xxx",
  "stage": "clarify",
  "input": "需要支持批量收藏"
}
```

#### 恢复Pipeline
```http
POST /api/pipeline/resume/:id
```

#### 列出所有Pipeline
```http
GET /api/pipeline/list
```

### WebSocket

连接Pipeline事件流：
```
ws://localhost:8080/ws/pipeline
```

事件类型：
- `pipeline_start`: Pipeline启动
- `stage_start`: 阶段开始
- `stage_complete`: 阶段完成
- `stage_paused`: 阶段暂停
- `pipeline_complete`: Pipeline完成
- `pipeline_failed`: Pipeline失败

## 人工介入

系统在以下阶段支持人工介入：

1. **需求澄清后**：确认结构化需求
2. **方案设计后**：评审技术方案
3. **代码生成后**：审阅生成代码
4. **测试失败时**：决定是否重试

介入方式：
- Web界面：点击"确认"或输入反馈
- API：调用 `/api/pipeline/input`

## 配置

### 后端配置

编辑 `backend/config.yaml`：

```yaml
server:
  addr: ":8080"
  read_timeout: 30
  write_timeout: 30
  allowed_origins:
    - "http://localhost:5173"

model:
  provider: "doubao"
  api_key: "${DOUBAO_API_KEY}"
  base_url: "https://ark.cn-beijing.volces.com/api/v3"
  model: "${DOUBAO_MODEL}"
  max_tokens: 8000
  temperature: 0.2

workspace:
  root: "./workspace/conduit"
  max_files: 200
  allow_list:
    - ".go"
    - ".js"
    - ".jsx"
    - ".ts"
    - ".tsx"
    - ".vue"
    - ".sql"
  deny_list:
    - "node_modules"
    - ".git"
    - "dist"
```

## 开发

### 添加新Skill

1. 在 `backend/skills/` 创建新文件 `xxx_skill.go`
2. 实现 `Skill` 接口
3. 系统会自动热加载

```go
package skills

import (
    "context"
    "github.com/super-individual/backend/internal/skill"
)

type MySkill struct {
    meta *skill.SkillMeta
}

func NewMySkill() *MySkill {
    return &MySkill{
        meta: &skill.SkillMeta{
            Name:        "my_skill",
            Description: "My custom skill",
            Patterns:    []string{"关键词1", "关键词2"},
            Complexity:  "L1",
        },
    }
}

func (s *MySkill) Meta() *skill.SkillMeta {
    return s.meta
}

func (s *MySkill) Match(requirement string) bool {
    // 实现匹配逻辑
    return true
}

func (s *MySkill) Generate(ctx context.Context, context *skill.SkillContext) (*skill.SkillOutput, error) {
    // 实现代码生成逻辑
    return &skill.SkillOutput{
        Files: map[string]string{},
    }, nil
}
```

### 添加新Agent

1. 在 `backend/internal/agent/` 创建新文件
2. 实现 `Agent` 接口
3. 在 Orchestrator 中注册

## 测试

### 后端测试

```bash
cd backend
go test ./...
```

### 前端测试

```bash
cd frontend
npm run test
```

## 部署

### Docker部署

```bash
docker-compose up -d
```

### 手动部署

1. 构建前端：
```bash
cd frontend
npm run build
```

2. 构建后端：
```bash
cd backend
go build -o bin/server cmd/server/main.go
```

3. 启动服务：
```bash
./bin/server
```

## 贡献

欢迎贡献！请阅读 [CONTRIBUTING.md](CONTRIBUTING.md) 了解详情。

## 许可

MIT License

## 致谢

- CloudWeGo Eino
- Gin
- Vue 3
- Element Plus
- 豆包 AI
