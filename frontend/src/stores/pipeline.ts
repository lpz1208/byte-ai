import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { pipelineApi, type Pipeline } from '@/api/client'
import { PipelineWebSocket, type PipelineEvent } from '@/api/ws'

export const usePipelineStore = defineStore('pipeline', () => {
  // State
  const pipelines = ref<Record<string, Pipeline>>({})
  const currentPipelineId = ref<string | null>(null)
  const events = ref<PipelineEvent[]>([])
  const ws = ref<PipelineWebSocket | null>(null)

  // Computed
  const currentPipeline = computed(() => {
    if (!currentPipelineId.value) return null
    return pipelines.value[currentPipelineId.value]
  })

  const isRunning = computed(() => {
    return currentPipeline.value?.status === 'running'
  })

  const isPaused = computed(() => {
    return currentPipeline.value?.status === 'paused'
  })

  const isCompleted = computed(() => {
    return currentPipeline.value?.status === 'completed'
  })

  const isFailed = computed(() => {
    return currentPipeline.value?.status === 'failed'
  })

  // Actions
  async function startPipeline(input: string) {
    try {
      const pipeline = await pipelineApi.start(input)
      pipelines.value[pipeline.id] = pipeline
      currentPipelineId.value = pipeline.id
      return pipeline
    } catch (error) {
      console.error('Failed to start pipeline:', error)
      throw error
    }
  }

  async function refreshPipeline(id: string) {
    try {
      const pipeline = await pipelineApi.getStatus(id)
      pipelines.value[pipeline.id] = pipeline
      return pipeline
    } catch (error) {
      console.error('Failed to refresh pipeline:', error)
      throw error
    }
  }

  async function loadPipelines() {
    try {
      const list = await pipelineApi.list()
      pipelines.value = {}
      list.forEach(p => {
        pipelines.value[p.id] = p
      })
    } catch (error) {
      console.error('Failed to load pipelines:', error)
      throw error
    }
  }

  async function injectInput(stage: string, input: string) {
    if (!currentPipelineId.value) {
      throw new Error('No current pipeline')
    }
    try {
      await pipelineApi.injectInput(currentPipelineId.value, stage, input)
      await refreshPipeline(currentPipelineId.value)
    } catch (error) {
      console.error('Failed to inject input:', error)
      throw error
    }
  }

  async function resumePipeline() {
    if (!currentPipelineId.value) {
      throw new Error('No current pipeline')
    }
    try {
      await pipelineApi.resume(currentPipelineId.value)
      await refreshPipeline(currentPipelineId.value)
    } catch (error) {
      console.error('Failed to resume pipeline:', error)
      throw error
    }
  }

  async function deletePipeline(id: string) {
    try {
      await pipelineApi.delete(id)
      delete pipelines.value[id]
      if (currentPipelineId.value === id) {
        currentPipelineId.value = null
      }
    } catch (error) {
      console.error('Failed to delete pipeline:', error)
      throw error
    }
  }

  function connectWebSocket() {
    if (!ws.value) {
      ws.value = new PipelineWebSocket()

      ws.value.on('pipeline_start', (event) => {
        events.value.push(event)
      })

      ws.value.on('stage_start', (event) => {
        events.value.push(event)
        if (event.pipeline_id === currentPipelineId.value) {
          refreshPipeline(event.pipeline_id)
        }
      })

      ws.value.on('stage_complete', (event) => {
        events.value.push(event)
        if (event.pipeline_id === currentPipelineId.value) {
          refreshPipeline(event.pipeline_id)
        }
      })

      ws.value.on('stage_paused', (event) => {
        events.value.push(event)
        if (event.pipeline_id === currentPipelineId.value) {
          refreshPipeline(event.pipeline_id)
        }
      })

      ws.value.on('pipeline_complete', (event) => {
        events.value.push(event)
        if (event.pipeline_id === currentPipelineId.value) {
          refreshPipeline(event.pipeline_id)
        }
      })

      ws.value.on('pipeline_failed', (event) => {
        events.value.push(event)
        if (event.pipeline_id === currentPipelineId.value) {
          refreshPipeline(event.pipeline_id)
        }
      })

      ws.value.connect().catch(console.error)
    }
  }

  function disconnectWebSocket() {
    if (ws.value) {
      ws.value.disconnect()
      ws.value = null
    }
  }

  function clearEvents() {
    events.value = []
  }

  function setCurrentPipeline(id: string | null) {
    currentPipelineId.value = id
  }

  return {
    // State
    pipelines,
    currentPipelineId,
    events,
    currentPipeline,
    isRunning,
    isPaused,
    isCompleted,
    isFailed,

    // Actions
    startPipeline,
    refreshPipeline,
    loadPipelines,
    injectInput,
    resumePipeline,
    deletePipeline,
    connectWebSocket,
    disconnectWebSocket,
    clearEvents,
    setCurrentPipeline
  }
})
