# 智慧校园 AI 自然语言理解服务

基于 Gin 框架的智慧校园导航 AI 理解服务。

> **注意**: 此服务仅提供 AI 自然语言理解功能。路径规划、天气、积水分析等功能由前端实现。

## 功能特性

- 🔍 **自然语言理解** - 解析用户导航查询，提取起点、终点、导航模式

## 快速开始

### 1. 安装依赖

```bash
cd backend
go mod download
```

### 2. 启动服务

```bash
go run main.go
```

服务将在 `http://localhost:8080` 启动。

## API 端点

### 导航理解

```bash
POST /api/navigation/understand
Content-Type: application/json

{
  "query": "我要去篮球场"
}
```

响应：
```json
{
  "start": {
    "id": "current",
    "name": "当前位置"
  },
  "end": {
    "id": "f1",
    "name": "篮球场",
    "lon": 114.613500,
    "lat": 30.463800
  },
  "intent": "navigate",
  "mode": "shortest",
  "confidence": 0.85,
  "message": "已识别：从 当前位置 到 篮球场"
}
```

### 健康检查

```bash
GET /api/health
```

## 前端集成

前端使用 `api-client.js` 连接后端：

```javascript
// 自然语言查询
BackendAPI.AI.processQuery("我要去篮球场")
  .then(result => {
    if (result && result.start && result.end) {
      // AI 返回理解结果后，前端调用路径规划
      console.log("起点:", result.start);
      console.log("终点:", result.end);
      console.log("模式:", result.mode);
    }
  });
```

## 支持的自然语言

- "我要去篮球场"
- "从正心楼到食堂"
- "我想买水"
- "哪里可以打球"
- "最遮荫的路线去图书馆"

## 项目结构

```
backend/
├── main.go              # 入口文件
├── go.mod              # 依赖管理
└── handlers/
    └── navigation.go   # AI 理解处理器
```

## 技术栈

- **Gin** - Web 框架
- **CORS** - 跨域支持
