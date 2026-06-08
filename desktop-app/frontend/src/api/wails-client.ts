// Wails API 客户端 - 替代 axios HTTP 调用
// 所有 API 调用都通过 Wails 桥接调用 Go 后端

import {
  StartPipeline,
  GetPipelineStatus,
  InjectPipelineInput,
  ResumePipeline,
  ReplayPipeline,
  ListPipelines,
  DeletePipeline,
  AbortPipeline,
  ListWorkspaces,
  CreateWorkspace,
  DeleteWorkspace as DeleteWorkspaceAPI,
  BrowseFolder,
  ListWorkspaceFiles,
  ReadWorkspaceFile,
  Chat,
  GetMetricsSummary,
  ListMetrics,
  GetPipelineMetrics,
  ListSkills,
  GetKnowledgeRecall,
  GetCrossStackFacts,
  GetRunReport,
  GetPipelineDiffs
} from '../../wailsjs/go/main/App'

// 从 Wails 生成的类型定义
import { main } from '../../wailsjs/go/models'

// 类型导出
export type Pipeline = main.Pipeline
export type StageOutput = main.StageOutput
export type Workspace = main.Workspace

// Pipeline API
export const pipelineApi = {
  // 启动流水线
  start: async (input: string, workspaceId?: string): Promise<Pipeline> => {
    try {
      return await StartPipeline(input, workspaceId || '')
    } catch (error) {
      console.error('[PipelineAPI] Start failed:', error)
      throw error
    }
  },

  // 获取流水线状态
  getStatus: async (id: string): Promise<Pipeline> => {
    try {
      return await GetPipelineStatus(id)
    } catch (error) {
      console.error('[PipelineAPI] GetStatus failed:', error)
      throw error
    }
  },

  // 注入人工输入
  injectInput: async (pipelineId: string, stage: string, input: string): Promise<void> => {
    try {
      await InjectPipelineInput(pipelineId, stage, input)
    } catch (error) {
      console.error('[PipelineAPI] InjectInput failed:', error)
      throw error
    }
  },

  // 恢复暂停的流水线
  resume: async (id: string): Promise<void> => {
    try {
      await ResumePipeline(id)
    } catch (error) {
      console.error('[PipelineAPI] Resume failed:', error)
      throw error
    }
  },

  replay: async (pipelineId: string, stage: string, input = ''): Promise<Pipeline> => {
    try {
      return await ReplayPipeline(pipelineId, stage, input)
    } catch (error) {
      console.error('[PipelineAPI] Replay failed:', error)
      throw error
    }
  },

  // 列出流水线
  list: async (workspaceId?: string): Promise<Pipeline[]> => {
    try {
      return await ListPipelines(workspaceId || '')
    } catch (error) {
      console.error('[PipelineAPI] List failed:', error)
      throw error
    }
  },

  // 删除流水线
  delete: async (id: string): Promise<void> => {
    try {
      console.log('[PipelineAPI] 调用 Wails DeletePipeline: id=', id)
      await DeletePipeline(id)
      console.log('[PipelineAPI] ✓ Wails DeletePipeline 成功: id=', id)
    } catch (error) {
      console.error('[PipelineAPI] ✗ DeletePipeline 调用失败:', error)
      throw error
    }
  },

  // 中止流水线
  abort: async (id: string): Promise<void> => {
    try {
      await AbortPipeline(id)
    } catch (error) {
      console.error('[PipelineAPI] Abort failed:', error)
      throw error
    }
  }
}

export const observabilityApi = {
  summary: async (): Promise<Record<string, any>> => GetMetricsSummary(),
  listMetrics: async (): Promise<Record<string, any>[]> => ListMetrics(),
  pipelineMetrics: async (id: string): Promise<Record<string, any>> => GetPipelineMetrics(id),
  skills: async (): Promise<Record<string, any>> => ListSkills(),
  knowledgeRecall: async (id: string): Promise<Record<string, any>[]> => GetKnowledgeRecall(id),
  crossStackFacts: async (id: string): Promise<Record<string, any>> => GetCrossStackFacts(id),
  runReport: async (id: string): Promise<Record<string, any>> => GetRunReport(id),
  pipelineDiffs: async (id: string): Promise<Record<string, any>> => GetPipelineDiffs(id)
}

// Workspace API
export const workspaceApi = {
  // 列出工作空间
  list: async (): Promise<Workspace[]> => {
    try {
      return await ListWorkspaces()
    } catch (error) {
      console.error('[WorkspaceAPI] List failed:', error)
      throw error
    }
  },

  // 创建工作空间
  create: async (path: string): Promise<Workspace> => {
    try {
      return await CreateWorkspace(path)
    } catch (error) {
      console.error('[WorkspaceAPI] Create failed:', error)
      throw error
    }
  },

  // 删除工作空间（仅删除记录，不删除磁盘文件夹）
  delete: async (id: string): Promise<void> => {
    try {
      console.log('[WorkspaceAPI] 调用 Wails DeleteWorkspace: id=', id)
      await DeleteWorkspaceAPI(id)
      console.log('[WorkspaceAPI] ✓ Wails DeleteWorkspace 成功: id=', id)
    } catch (error) {
      console.error('[WorkspaceAPI] ✗ DeleteWorkspace 调用失败:', error)
      throw error
    }
  },

  // 浏览文件夹
  browse: async (): Promise<string> => {
    try {
      return await BrowseFolder()
    } catch (error) {
      console.error('[WorkspaceAPI] Browse failed:', error)
      throw error
    }
  },

  // 列出工作空间文件
  listFiles: async (pipelineId: string): Promise<any[]> => {
    try {
      return await ListWorkspaceFiles(pipelineId)
    } catch (error) {
      console.error('[WorkspaceAPI] ListFiles failed:', error)
      throw error
    }
  },

  // 读取工作空间文件
  readFile: async (pipelineId: string, relPath: string): Promise<any> => {
    try {
      return await ReadWorkspaceFile(pipelineId, relPath)
    } catch (error) {
      console.error('[WorkspaceAPI] ReadFile failed:', error)
      throw error
    }
  }
}

// Chat API
export const chatApi = {
  // 发送聊天消息
  send: async (message: string): Promise<string> => {
    try {
      return await Chat(message)
    } catch (error) {
      console.error('[ChatAPI] Send failed:', error)
      throw error
    }
  }
}
