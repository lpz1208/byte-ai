import axios from 'axios'

const API_BASE = '/api'

export interface Pipeline {
  id: string
  status: string
  current_stage: string
  input: string
  stage_outputs: Record<string, StageOutput>
  human_inputs: Record<string, string>
  active_stages?: string[]
  fix_loop_count?: number
  error?: string
  created_at: string
  updated_at: string
  completed_at?: string
}

export interface StageOutput {
  stage?: string
  result: string
  data?: Record<string, any>
  confidence: number
  token_usage?: TokenUsage
  duration?: number
  error?: string
  created_at?: string
  files_modified?: string[]
  test_results?: {
    total: number
    passed: number
    failed: number
    output: string
    coverage: number
  }
}

export interface TokenUsage {
  prompt_tokens: number
  completion_tokens: number
  total_tokens: number
}

const api = axios.create({
  baseURL: API_BASE,
  headers: {
    'Content-Type': 'application/json'
  }
})

export const pipelineApi = {
  start: async (input: string): Promise<Pipeline> => {
    const { data } = await api.post('/pipeline/start', { input })
    return data
  },

  getStatus: async (id: string): Promise<Pipeline> => {
    const { data } = await api.get(`/pipeline/status/${id}`)
    return data
  },

  injectInput: async (pipelineId: string, stage: string, input: string): Promise<void> => {
    await api.post('/pipeline/input', { pipeline_id: pipelineId, stage, input })
  },

  resume: async (id: string): Promise<void> => {
    await api.post(`/pipeline/resume/${id}`)
  },

  list: async (): Promise<Pipeline[]> => {
    const { data } = await api.get('/pipeline/list')
    return data
  },

  delete: async (id: string): Promise<void> => {
    await api.delete(`/pipeline/${id}`)
  }
}

export const chatApi = {
  send: async (message: string): Promise<string> => {
    const { data } = await api.post('/chat', { message })
    return data.reply
  }
}
