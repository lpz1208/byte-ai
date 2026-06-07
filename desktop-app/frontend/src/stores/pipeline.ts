import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { pipelineApi, type Pipeline } from '@/api/wails-client'
import { getEventClient, type PipelineEvent } from '@/api/wails-events'

export const usePipelineStore = defineStore('pipeline', () => {
  const pipelines = ref<Record<string, Pipeline>>({})
  const currentPipelineId = ref<string | null>(null)
  const eventClient = ref<ReturnType<typeof getEventClient> | null>(null)
  const streamingText = ref<Record<string, string>>({})

  const currentPipeline = computed(() => {
    if (!currentPipelineId.value) return null
    return pipelines.value[currentPipelineId.value]
  })
  const isRunning = computed(() => currentPipeline.value?.status === 'running')
  const isPaused = computed(() => currentPipeline.value?.status === 'paused')
  const isCompleted = computed(() => currentPipeline.value?.status === 'completed')
  const isFailed = computed(() => currentPipeline.value?.status === 'failed')

  // ---- helpers ----

  function ensureOutputs(p: Pipeline) {
    if (!p.stage_outputs) (p as any).stage_outputs = {}
  }

  function completedOutput(stage: string, data?: any) {
    return data || {
      result: `${stage} completed`,
      data: { completed_without_output: true },
      confidence: 1
    }
  }

  function ensureActiveStage(p: Pipeline, stage?: string) {
    if (!stage) return
    const stages = p.active_stages || []
    if (!stages.includes(stage)) {
      ;(p as any).active_stages = [...stages, stage]
    }
  }

  // ---- SSE event handling ----

  function handleEvent(event: PipelineEvent) {
    const id = event.pipeline_id
    if (!id) return
    const p = pipelines.value[id]
    if (!p) return

    ensureOutputs(p)

    switch (event.type) {
      case 'stage_stream':
        if (event.stage) {
          const key = id + ':' + event.stage
          streamingText.value[key] = (streamingText.value[key] || '') + (event.data?.chunk || '')
        }
        break

      case 'pipeline_start':
        p.status = 'running'
        p.updated_at = new Date().toISOString()
        break

      case 'stage_start':
        p.current_stage = event.stage || p.current_stage
        ensureActiveStage(p, event.stage)
        p.status = 'running'
        p.updated_at = new Date().toISOString()
        break

      case 'stage_complete':
        if (event.stage) {
          p.stage_outputs[event.stage] = completedOutput(event.stage, event.data)
        }
        if (event.stage) {
          delete streamingText.value[id + ':' + event.stage]
        }
        p.updated_at = new Date().toISOString()
        break

      case 'stage_paused':
        p.status = 'paused'
        if (event.stage) p.current_stage = event.stage
        ensureActiveStage(p, event.stage)
        // 不覆盖 stage_outputs — stage_complete 事件已经在之前发出了正确的输出数据
        p.updated_at = new Date().toISOString()
        break

      case 'pipeline_complete':
        p.status = 'completed'
        p.updated_at = new Date().toISOString()
        // Pipeline finished — safe to fetch full state from API
        refreshPipeline(id)
        break

      case 'pipeline_failed':
        p.status = 'failed'
        if (event.data?.error) p.error = event.data.error
        p.updated_at = new Date().toISOString()
        break

      case 'catchup': {
        // SSE 连接建立后后端补发的当前状态，用于补齐连接前丢失的事件
        const data = event.data as any || {}
        if (data.status) p.status = data.status
        if (data.stage) p.current_stage = data.stage
        if (data.error) p.error = data.error
        if (data.workspace_id) (p as any).workspace_id = data.workspace_id
        if (data.active_stages && Array.isArray(data.active_stages)) {
          ;(p as any).active_stages = data.active_stages
        }
        // 补齐已有的 stage_outputs
        if (data.stage_outputs && typeof data.stage_outputs === 'object') {
          const nextOutputs: Record<string, any> = {}
          for (const [name, output] of Object.entries(data.stage_outputs)) {
            nextOutputs[name] = completedOutput(name, output)
          }
          p.stage_outputs = nextOutputs as any
        }
        p.updated_at = new Date().toISOString()
        console.log('[PipelineStore] Catchup applied:', data.status, 'stage:', data.stage, 'outputs:', Object.keys(data.stage_outputs || {}))
        break
      }
    }
  }

  // ---- API actions ----

  async function startPipeline(input: string, workspaceId?: string): Promise<Pipeline> {
    const p = await pipelineApi.start(input, workspaceId)
    ensureOutputs(p)
    pipelines.value[p.id] = p
    currentPipelineId.value = p.id
    connectEventClient()
    return p
  }

  async function refreshPipeline(id: string) {
    try {
      const fresh = await pipelineApi.getStatus(id)
      ensureOutputs(fresh)
      const fullStages = new Set([...(fresh.active_stages || []), ...Object.keys(fresh.stage_outputs || {})])
      if (fresh.current_stage) fullStages.add(fresh.current_stage)
      ;(fresh as any).active_stages = Array.from(fullStages)
      // Preserve workspace_id: the status API might omit it
      const old = pipelines.value[id]
      if (!fresh.workspace_id && old?.workspace_id) {
        (fresh as any).workspace_id = old.workspace_id
      }
      pipelines.value[id] = fresh
    } catch (err) {
      console.error('[PipelineStore] refreshPipeline failed:', err)
    }
    return pipelines.value[id]
  }

  // mergeSummary safely merges a pipeline summary (from list API) into the store.
  // The list API does NOT return stage_outputs, so we must preserve existing
  // stage_outputs when the store already has full pipeline data.
  function mergeSummary(summary: Pipeline) {
    const existing = pipelines.value[summary.id]
    if (existing && existing.stage_outputs && Object.keys(existing.stage_outputs).length > 0) {
      // Save the full stage_outputs before Object.assign overwrites it
      const savedOutputs = existing.stage_outputs
      Object.assign(existing, summary)
      // Restore stage_outputs — the list API never returns it
      existing.stage_outputs = savedOutputs
    } else {
      pipelines.value[summary.id] = summary
    }
  }

  async function loadPipelines() {
    try {
      const list = await pipelineApi.list()
      const map: Record<string, Pipeline> = {}
      for (const p of list) {
        const existing = pipelines.value[p.id]
        if (existing && existing.stage_outputs && Object.keys(existing.stage_outputs).length > 0) {
          const savedOutputs = existing.stage_outputs
          Object.assign(existing, p)
          existing.stage_outputs = savedOutputs
          map[p.id] = existing
        } else {
          map[p.id] = p
        }
      }
      pipelines.value = map
    } catch (err) {
      console.error('[PipelineStore] loadPipelines failed:', err)
    }
  }

  async function loadPipelinesByWorkspace(workspaceId: string) {
    try {
      const list = await pipelineApi.list(workspaceId)
      for (const p of list) mergeSummary(p)
    } catch (err) {
      console.error('[PipelineStore] loadPipelinesByWorkspace failed:', err)
    }
  }

  function getPipelinesForWorkspace(workspaceId: string): Pipeline[] {
    return Object.values(pipelines.value).filter(p => p.workspace_id === workspaceId)
  }

  async function injectInput(stage: string, input: string) {
    if (!currentPipelineId.value) return
    await pipelineApi.injectInput(currentPipelineId.value, stage, input)
  }

  async function resumePipeline() {
    if (!currentPipelineId.value) return
    await pipelineApi.resume(currentPipelineId.value)
  }

  async function replayPipeline(stage: string, input = '') {
    if (!currentPipelineId.value) return
    const fresh = await pipelineApi.replay(currentPipelineId.value, stage, input)
    ensureOutputs(fresh)
    pipelines.value[fresh.id] = fresh
    currentPipelineId.value = fresh.id
  }

  async function deletePipeline(id: string) {
    await pipelineApi.delete(id)
    delete pipelines.value[id]
    if (currentPipelineId.value === id) currentPipelineId.value = null
  }

  async function abortPipeline(id?: string) {
    const pid = id || currentPipelineId.value
    if (!pid) return
    await pipelineApi.abort(pid)
    // Refresh to get the aborted status
    await refreshPipeline(pid)
  }

  // ---- Event client lifecycle ----

  function connectEventClient() {
    if (eventClient.value) return
    const client = getEventClient()
    client.onAny(handleEvent)
    client.connect().catch(err => console.error('[PipelineStore] Event client connect failed:', err))
    eventClient.value = client
  }

  function disconnectEventClient() {
    eventClient.value?.disconnect()
    eventClient.value = null
  }

  function clearEvents() {}

  function setCurrentPipeline(id: string | null) {
    currentPipelineId.value = id
  }

  return {
    pipelines, currentPipelineId, streamingText,
    currentPipeline, isRunning, isPaused, isCompleted, isFailed,
    startPipeline, refreshPipeline, loadPipelines, loadPipelinesByWorkspace,
    getPipelinesForWorkspace,
    injectInput, resumePipeline, replayPipeline, deletePipeline, abortPipeline,
    connectEventClient, disconnectEventClient, clearEvents,
    setCurrentPipeline
  }
})
