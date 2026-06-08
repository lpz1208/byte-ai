package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// App struct
// Wails 桌面应用的核心结构体
// ctx: Wails 上下文，用于调用运行时对话框等
// httpClient: HTTP 客户端，用于与后端服务通信
// backendURL: 后端服务地址（自动检测或通过环境变量配置）
type App struct {
	ctx           context.Context
	httpClient    *http.Client
	backendURL    string
	streamMu      sync.Mutex
	streamCancels map[string]context.CancelFunc
}

// NewApp 创建应用实例
// 后端地址按以下优先级确定：
//  1. BACKEND_PORT 环境变量（如 "9090"）
//  2. 自动探测 8083 → 8080 端口
//  3. 默认 http://localhost:8083
func NewApp() *App {
	backendURL := "http://localhost:8083"

	// 环境变量优先级最高
	if port := os.Getenv("BACKEND_PORT"); port != "" {
		backendURL = fmt.Sprintf("http://localhost:%s", port)
		log.Printf("[App] 使用环境变量指定的端口: %s", port)
	} else {
		// 自动探测：依次尝试 8083（配置文件默认）和 8080（代码默认）
		client := &http.Client{Timeout: 2 * time.Second}
		for _, port := range []string{"8083", "8080"} {
			url := fmt.Sprintf("http://localhost:%s/healthz", port)
			resp, err := client.Get(url)
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					backendURL = fmt.Sprintf("http://localhost:%s", port)
					log.Printf("[App] 自动检测到后端服务在端口 %s", port)
					break
				}
			}
			log.Printf("[App] 端口 %s 无响应，尝试下一个", port)
		}
	}

	log.Printf("[App] Backend API: %s", backendURL)

	return &App{
		httpClient: &http.Client{
			Timeout: 300 * time.Second,
		},
		backendURL:    backendURL,
		streamCancels: make(map[string]context.CancelFunc),
	}
}

// startup is called when the app starts.
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	fmt.Println("=== 超级个体桌面应用启动 ===")
	fmt.Printf("[App] 后端服务器: %s\n", a.backendURL)

	// 检查后端连接
	a.checkBackendConnection()
}

// checkBackendConnection 检查后端服务器是否可用
func (a *App) checkBackendConnection() {
	resp, err := a.httpClient.Get(a.backendURL + "/healthz")
	if err != nil {
		log.Printf("[App] Backend 不可用: %v", err)
		log.Printf("[App] 请确保 backend 服务器运行在 %s", a.backendURL)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		log.Printf("[App] ✓ Backend 连接成功")
	} else {
		log.Printf("[App] Backend 返回状态: %d", resp.StatusCode)
	}
}

// ==================== Pipeline API 方法 ====================

// StartPipeline 启动新的流水线
func (a *App) StartPipeline(input string, workspaceID string) (*Pipeline, error) {
	log.Printf("[App] StartPipeline: input=%s, workspaceID=%s\n", input, workspaceID)

	reqBody := map[string]interface{}{
		"input":        input,
		"workspace_id": workspaceID,
	}

	var result Pipeline
	err := a.doRequest("POST", "/api/pipeline/start", reqBody, &result)
	if err != nil {
		return nil, fmt.Errorf("启动流水线失败: %w", err)
	}

	// 自动开始监听流水线事件
	a.WatchPipeline(result.ID)

	return &result, nil
}

// GetPipelineStatus 获取流水线状态
func (a *App) GetPipelineStatus(id string) (*Pipeline, error) {
	log.Printf("[App] GetPipelineStatus: id=%s\n", id)

	var result Pipeline
	err := a.doRequest("GET", "/api/pipeline/status/"+id, nil, &result)
	if err != nil {
		return nil, fmt.Errorf("获取流水线状态失败: %w", err)
	}

	return &result, nil
}

// InjectPipelineInput 注入人工输入
func (a *App) InjectPipelineInput(pipelineID, stage, input string) error {
	log.Printf("[App] InjectPipelineInput: pipelineID=%s, stage=%s, input=%s\n", pipelineID, stage, input)

	reqBody := map[string]interface{}{
		"pipeline_id": pipelineID,
		"stage":       stage,
		"input":       input,
	}

	return a.doRequest("POST", "/api/pipeline/input", reqBody, nil)
}

// ResumePipeline 恢复暂停的流水线
func (a *App) ResumePipeline(id string) error {
	log.Printf("[App] ResumePipeline: id=%s\n", id)

	return a.doRequest("POST", "/api/pipeline/resume/"+id, nil, nil)
}

// ReplayPipeline 从指定阶段重放下游
func (a *App) ReplayPipeline(pipelineID, stage, input string) (*Pipeline, error) {
	reqBody := map[string]interface{}{
		"pipeline_id": pipelineID,
		"stage":       stage,
		"input":       input,
	}
	var result Pipeline
	if err := a.doRequest("POST", "/api/pipeline/replay", reqBody, &result); err != nil {
		return nil, fmt.Errorf("重放流水线失败: %w", err)
	}
	a.WatchPipeline(result.ID)
	return &result, nil
}

// ListPipelines 列出流水线
func (a *App) ListPipelines(workspaceID string) ([]*Pipeline, error) {
	log.Printf("[App] ListPipelines: workspaceID=%s\n", workspaceID)

	var result []*Pipeline
	url := "/api/pipeline/list"
	if workspaceID != "" {
		url = fmt.Sprintf("/api/pipeline/list?workspace_id=%s", workspaceID)
	}

	err := a.doRequest("GET", url, nil, &result)
	if err != nil {
		return nil, fmt.Errorf("列出流水线失败: %w", err)
	}

	return result, nil
}

// DeletePipeline 删除流水线
// id: 流水线ID
// 调用后端 DELETE /api/pipeline/:id 接口
func (a *App) DeletePipeline(id string) error {
	log.Printf("[App] ====== 开始删除流水线 ======")
	log.Printf("[App] DeletePipeline: id=%s", id)

	err := a.doRequest("DELETE", "/api/pipeline/"+id, nil, nil)
	if err != nil {
		log.Printf("[App] ERROR 删除流水线失败: id=%s, error=%v", id, err)
		return fmt.Errorf("删除流水线失败: %w", err)
	}

	log.Printf("[App] ✓ 流水线删除成功: id=%s", id)
	log.Printf("[App] ====== 删除流水线结束 ======")
	return nil
}

// AbortPipeline 中止运行中的流水线
// id: 流水线ID
// 调用后端 POST /api/pipeline/abort/:id 接口
func (a *App) AbortPipeline(id string) error {
	log.Printf("[App] AbortPipeline: id=%s", id)

	err := a.doRequest("POST", "/api/pipeline/abort/"+id, nil, nil)
	if err != nil {
		return fmt.Errorf("中止流水线失败: %w", err)
	}

	log.Printf("[App] ✓ 流水线已中止: id=%s", id)
	return nil
}

// ==================== Workspace API 方法 ====================

// ListWorkspaces 列出工作空间
func (a *App) ListWorkspaces() ([]*Workspace, error) {
	log.Printf("[App] ListWorkspaces\n")

	var result []*Workspace
	err := a.doRequest("GET", "/api/workspace/list", nil, &result)
	if err != nil {
		return nil, fmt.Errorf("列出工作空间失败: %w", err)
	}

	return result, nil
}

// CreateWorkspace 创建工作空间
func (a *App) CreateWorkspace(path string) (*Workspace, error) {
	log.Printf("[App] CreateWorkspace: path=%s\n", path)

	reqBody := map[string]interface{}{
		"path": path,
	}

	var result Workspace
	err := a.doRequest("POST", "/api/workspace/create", reqBody, &result)
	if err != nil {
		return nil, fmt.Errorf("创建工作空间失败: %w", err)
	}

	return &result, nil
}

// DeleteWorkspace 删除工作空间
// id: 工作空间ID
// 注意: 只删除工作空间记录，不删除实际文件夹
// 调用后端 DELETE /api/workspace/:id 接口
func (a *App) DeleteWorkspace(id string) error {
	log.Printf("[App] ====== 开始删除工作空间 ======")
	log.Printf("[App] DeleteWorkspace: id=%s", id)

	err := a.doRequest("DELETE", "/api/workspace/"+id, nil, nil)
	if err != nil {
		log.Printf("[App] ERROR 删除工作空间失败: id=%s, error=%v", id, err)
		return fmt.Errorf("删除工作空间失败: %w", err)
	}

	log.Printf("[App] ✓ 工作空间删除成功: id=%s", id)
	log.Printf("[App] ====== 删除工作空间结束 ======")
	return nil
}

// BrowseFolder 浏览文件夹
func (a *App) BrowseFolder() (string, error) {
	log.Printf("[App] BrowseFolder\n")

	// 使用 Wails runtime 打开文件夹选择对话框
	selection, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择工作空间文件夹",
	})

	if err != nil {
		return "", fmt.Errorf("打开文件夹对话框失败: %w", err)
	}

	return selection, nil
}

// ==================== Workspace 文件操作 ====================

// ListWorkspaceFiles 列出工作空间文件
func (a *App) ListWorkspaceFiles(pipelineID string) ([]WorkspaceFile, error) {
	log.Printf("[App] ListWorkspaceFiles: pipelineID=%s\n", pipelineID)

	var result []WorkspaceFile
	err := a.doRequest("GET", "/api/workspace/files/"+pipelineID, nil, &result)
	if err != nil {
		return nil, fmt.Errorf("列出工作空间文件失败: %w", err)
	}

	return result, nil
}

// ReadWorkspaceFile 读取工作空间文件
func (a *App) ReadWorkspaceFile(pipelineID, relPath string) (*WorkspaceFileContent, error) {
	log.Printf("[App] ReadWorkspaceFile: pipelineID=%s, path=%s\n", pipelineID, relPath)

	var result WorkspaceFileContent
	err := a.doRequest("GET", "/api/workspace/file/"+pipelineID+"/"+url.PathEscape(relPath), nil, &result)
	if err != nil {
		return nil, fmt.Errorf("读取工作空间文件失败: %w", err)
	}

	return &result, nil
}

// ==================== Chat API ====================

// Chat 简单聊天功能
func (a *App) Chat(message string) (string, error) {
	log.Printf("[App] Chat: message=%s\n", message)

	reqBody := map[string]interface{}{
		"message": message,
	}

	var result struct {
		Reply string `json:"reply"`
	}

	err := a.doRequest("POST", "/api/chat", reqBody, &result)
	if err != nil {
		return "", fmt.Errorf("聊天请求失败: %w", err)
	}

	return result.Reply, nil
}

// ListSkills 返回 stage skill 和 pattern skill
func (a *App) ListSkills() (map[string]interface{}, error) {
	var result map[string]interface{}
	err := a.doRequest("GET", "/api/skills", nil, &result)
	return result, err
}

// GetMetricsSummary 获取监控摘要
func (a *App) GetMetricsSummary() (map[string]interface{}, error) {
	var result map[string]interface{}
	err := a.doRequest("GET", "/api/metrics/summary", nil, &result)
	return result, err
}

// ListMetrics 获取所有流水线监控记录
func (a *App) ListMetrics() ([]map[string]interface{}, error) {
	var result []map[string]interface{}
	err := a.doRequest("GET", "/api/metrics", nil, &result)
	return result, err
}

// GetPipelineMetrics 获取单条流水线监控记录
func (a *App) GetPipelineMetrics(id string) (map[string]interface{}, error) {
	var result map[string]interface{}
	err := a.doRequest("GET", "/api/metrics/"+id, nil, &result)
	return result, err
}

// GetKnowledgeRecall 获取知识召回命中
func (a *App) GetKnowledgeRecall(id string) ([]map[string]interface{}, error) {
	var result []map[string]interface{}
	err := a.doRequest("GET", "/api/knowledge/recall/"+id, nil, &result)
	return result, err
}

// GetCrossStackFacts 获取通用跨栈事实
func (a *App) GetCrossStackFacts(id string) (map[string]interface{}, error) {
	var result map[string]interface{}
	err := a.doRequest("GET", "/api/crossstack/facts/"+id, nil, &result)
	return result, err
}

// GetRunReport 获取运行报告
func (a *App) GetRunReport(id string) (map[string]interface{}, error) {
	var result map[string]interface{}
	err := a.doRequest("GET", "/api/reports/"+id, nil, &result)
	return result, err
}

// GetPipelineDiffs 获取流水线文件变更 diff
func (a *App) GetPipelineDiffs(id string) (map[string]interface{}, error) {
	var result map[string]interface{}
	err := a.doRequest("GET", "/api/pipeline/diffs/"+id, nil, &result)
	return result, err
}

// ==================== 辅助方法 ====================

// doRequest 执行 HTTP 请求到 backend
// method: HTTP 方法 (GET/POST/DELETE)
// path: API 路径 (如 /api/pipeline/list)
// body: 请求体 (nil 表示无请求体)
// result: 响应解析目标 (nil 表示不需要解析)
func (a *App) doRequest(method, path string, body interface{}, result interface{}) error {
	url := a.backendURL + path
	log.Printf("[doRequest] %s %s", method, url)

	var reqBody io.Reader
	if body != nil {
		jsonData, err := json.Marshal(body)
		if err != nil {
			log.Printf("[doRequest] ERROR 序列化请求失败: %v", err)
			return fmt.Errorf("序列化请求失败: %w", err)
		}
		reqBody = bytes.NewReader(jsonData)
		log.Printf("[doRequest] 请求体: %s", string(jsonData))
	}

	req, err := http.NewRequest(method, url, reqBody)
	if err != nil {
		log.Printf("[doRequest] ERROR 创建请求失败: %v", err)
		return fmt.Errorf("创建请求失败: %w", err)
	}

	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := a.httpClient.Do(req)
	if err != nil {
		log.Printf("[doRequest] ERROR 网络请求失败: %v", err)
		return fmt.Errorf("请求失败: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Printf("[doRequest] ERROR 读取响应失败: %v", err)
		return fmt.Errorf("读取响应失败: %w", err)
	}

	log.Printf("[doRequest] 响应状态: %d, 长度: %d bytes", resp.StatusCode, len(respBody))

	if resp.StatusCode != http.StatusOK {
		log.Printf("[doRequest] ERROR 非成功状态码 %d: %s", resp.StatusCode, string(respBody))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(respBody))
	}

	if result != nil {
		if err := json.Unmarshal(respBody, result); err != nil {
			log.Printf("[doRequest] ERROR 解析响应JSON失败: %v", err)
			return fmt.Errorf("解析响应失败: %w", err)
		}
	}

	log.Printf("[doRequest] %s %s 成功", method, path)
	return nil
}

// ==================== 其他 API 方法 ====================

// Greet 返回问候信息
func (a *App) Greet(name string) string {
	return fmt.Sprintf("Hello %s, 欢迎使用超级个体桌面应用！", name)
}

// ConfirmDelete 弹出确认对话框，返回用户是否确认
func (a *App) ConfirmDelete(title, message string) (bool, error) {
	log.Printf("[App] ConfirmDelete: title=%s", title)
	result, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
		Type:          runtime.QuestionDialog,
		Title:         title,
		Message:       message,
		Buttons:       []string{"No", "Yes"},
		DefaultButton: "No",
		CancelButton:  "No",
	})
	if err != nil {
		log.Printf("[App] ConfirmDelete dialog error: %v", err)
		return false, err
	}
	log.Printf("[App] ConfirmDelete result: %s", result)
	return result == "Yes", nil
}

// ==================== SSE 流式事件监听 ====================

// WatchPipeline 通过 SSE 连接后端，实时接收流水线事件并转发给前端
func (a *App) WatchPipeline(pipelineID string) {
	a.streamMu.Lock()
	// 取消已有的监听
	if cancel, ok := a.streamCancels[pipelineID]; ok {
		cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.streamCancels[pipelineID] = cancel
	a.streamMu.Unlock()

	go a.consumeSSE(ctx, pipelineID)
}

// StopWatchingPipeline 停止监听指定流水线的事件
func (a *App) StopWatchingPipeline(pipelineID string) {
	a.streamMu.Lock()
	if cancel, ok := a.streamCancels[pipelineID]; ok {
		cancel()
		delete(a.streamCancels, pipelineID)
	}
	a.streamMu.Unlock()
}

// consumeSSE 连接后端 SSE 端点，将事件转发给 Wails 前端
func (a *App) consumeSSE(ctx context.Context, pipelineID string) {
	// Panic recovery — prevent goroutine crash from taking down the entire app.
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[SSE] Recovered from panic in consumeSSE (pipeline=%s): %v", pipelineID, r)
		}
	}()

	url := a.backendURL + "/api/pipeline/stream/" + pipelineID
	log.Printf("[SSE] Connecting: %s", url)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		log.Printf("[SSE] Request error: %v", err)
		return
	}

	resp, err := a.httpClient.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("[SSE] Connection error: %v", err)
		}
		return
	}
	defer resp.Body.Close()

	log.Printf("[SSE] Connected: pipeline=%s", pipelineID)

	// SSE 连接建立后，立即拉取当前状态补齐连接前丢失的事件
	a.emitCatchup(pipelineID)

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return
		default:
		}

		line := scanner.Text()

		// SSE 数据行以 "data: " 开头
		if !strings.HasPrefix(line, "data: ") {
			continue
		}

		data := strings.TrimPrefix(line, "data: ")

		// 解析事件并转发给 Wails 前端
		var event map[string]interface{}
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			log.Printf("[SSE] JSON parse error: %v", err)
			continue
		}

		// Check if this is a terminal event — stop SSE after pipeline ends.
		if eventType, ok := event["type"].(string); ok {
			if eventType == "pipeline_complete" || eventType == "pipeline_failed" || eventType == "pipeline_aborted" {
				a.safeEventsEmit(event)
				log.Printf("[SSE] Pipeline terminal event (%s), stopping watcher", eventType)
				go a.StopWatchingPipeline(pipelineID)
				return
			}
		}

		a.safeEventsEmit(event)
	}

	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		log.Printf("[SSE] Scanner error: %v", err)
	}

	log.Printf("[SSE] Disconnected: pipeline=%s", pipelineID)
}

// safeEventsEmit wraps runtime.EventsEmit with panic recovery to prevent app crashes.
func (a *App) safeEventsEmit(event map[string]interface{}) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[SSE] Recovered from panic in EventsEmit: %v", r)
		}
	}()
	runtime.EventsEmit(a.ctx, "pipeline-event", event)
}

// emitCatchup 获取当前 pipeline 状态，将已有的阶段输出作为 catchup 事件发给前端。
// 这解决了 SSE 连接建立前 pipeline goroutine 已跑完早期阶段导致事件丢失的问题。
func (a *App) emitCatchup(pipelineID string) {
	pipeline, err := a.GetPipelineStatus(pipelineID)
	if err != nil {
		log.Printf("[SSE] Catchup fetch failed: %v", err)
		return
	}

	// 发送一个 catchup 事件，包含当前完整状态
	// 前端会用这个事件同步 pipeline 的最新状态
	catchup := map[string]interface{}{
		"type":          "catchup",
		"pipeline_id":   pipelineID,
		"status":        pipeline.Status,
		"stage":         pipeline.CurrentStage,
		"error":         pipeline.Error,
		"workspace_id":  pipeline.WorkspaceID,
		"active_stages": pipeline.ActiveStages,
	}

	// 把已有的 stage_outputs 也发过去
	if pipeline.StageOutputs != nil {
		outputs := make(map[string]interface{})
		for name, output := range pipeline.StageOutputs {
			outputs[name] = output
		}
		catchup["stage_outputs"] = outputs
	}

	a.safeEventsEmit(catchup)
	log.Printf("[SSE] Catchup sent: pipeline=%s status=%s stage=%s outputs=%d",
		pipelineID, pipeline.Status, pipeline.CurrentStage, len(pipeline.StageOutputs))
}

// ==================== 数据结构定义 ====================

// Pipeline 流水线
type Pipeline struct {
	ID           string                 `json:"id"`
	Status       string                 `json:"status"`
	CurrentStage string                 `json:"current_stage"`
	Input        string                 `json:"input"`
	HumanInputs  map[string]string      `json:"human_inputs,omitempty"`
	StageOutputs map[string]StageOutput `json:"stage_outputs"`
	WorkspaceID  string                 `json:"workspace_id,omitempty"`
	CreatedAt    string                 `json:"created_at"`
	UpdatedAt    string                 `json:"updated_at"`
	ActiveStages []string               `json:"active_stages,omitempty"`
	CompletedAt  string                 `json:"completed_at,omitempty"`
	Error        string                 `json:"error,omitempty"`
}

// StageOutput 阶段输出
type StageOutput struct {
	Stage         string                 `json:"stage,omitempty"`
	Result        string                 `json:"result"`
	Data          map[string]interface{} `json:"data,omitempty"`
	Confidence    float64                `json:"confidence"`
	TokenUsage    *TokenUsage            `json:"token_usage,omitempty"`
	CreatedAt     string                 `json:"created_at,omitempty"`
	FilesModified []string               `json:"files_modified,omitempty"`
	TestResults   map[string]interface{} `json:"test_results,omitempty"`
}

// TokenUsage Token 使用统计
type TokenUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// Workspace 工作空间
type Workspace struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	CreatedAt string `json:"created_at"`
}

// WorkspaceFile 工作空间文件
type WorkspaceFile struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	IsDir bool   `json:"is_dir"`
}

// WorkspaceFileContent 文件内容
type WorkspaceFileContent struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Size    int64  `json:"size"`
}
