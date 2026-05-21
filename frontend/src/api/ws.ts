export type PipelineEventType =
  | 'pipeline_start'
  | 'stage_start'
  | 'stage_complete'
  | 'stage_paused'
  | 'pipeline_complete'
  | 'pipeline_failed'
  | 'error'

export interface PipelineEvent {
  type: PipelineEventType
  pipeline_id: string
  stage?: string
  data?: any
  timestamp: number
}

export type EventHandler = (event: PipelineEvent) => void

export class PipelineWebSocket {
  private ws: WebSocket | null = null
  private url: string
  private handlers: Map<PipelineEventType, Set<EventHandler>>
  private reconnectAttempts = 0
  private maxReconnectAttempts = 5
  private reconnectDelay = 1000

  constructor(url: string = '/ws/pipeline') {
    this.url = url
    this.handlers = new Map()
  }

  connect(): Promise<void> {
    return new Promise((resolve, reject) => {
      const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
      const host = window.location.host
      const wsUrl = `${protocol}//${host}${this.url}`

      this.ws = new WebSocket(wsUrl)

      this.ws.onopen = () => {
        console.log('WebSocket connected')
        this.reconnectAttempts = 0
        resolve()
      }

      this.ws.onmessage = (event) => {
        try {
          const message: PipelineEvent = JSON.parse(event.data)
          this.emit(message)
        } catch (error) {
          console.error('Failed to parse WebSocket message:', error)
        }
      }

      this.ws.onerror = (error) => {
        console.error('WebSocket error:', error)
        reject(error)
      }

      this.ws.onclose = () => {
        console.log('WebSocket disconnected')
        this.attemptReconnect()
      }
    })
  }

  private attemptReconnect(): void {
    if (this.reconnectAttempts < this.maxReconnectAttempts) {
      this.reconnectAttempts++
      const delay = this.reconnectDelay * Math.pow(2, this.reconnectAttempts - 1)
      console.log(`Reconnecting in ${delay}ms... (attempt ${this.reconnectAttempts})`)
      setTimeout(() => {
        this.connect().catch(console.error)
      }, delay)
    }
  }

  on(eventType: PipelineEventType, handler: EventHandler): () => void {
    if (!this.handlers.has(eventType)) {
      this.handlers.set(eventType, new Set())
    }
    this.handlers.get(eventType)!.add(handler)

    // Return unsubscribe function
    return () => {
      this.handlers.get(eventType)?.delete(handler)
    }
  }

  onAny(handler: EventHandler): () => void {
    const wrappedHandler = (event: PipelineEvent) => {
      if (event.type.startsWith('pipeline_') || event.type.startsWith('stage_')) {
        handler(event)
      }
    }
    return this.on('pipeline_start' as PipelineEventType, wrappedHandler)
  }

  private emit(event: PipelineEvent): void {
    const handlers = this.handlers.get(event.type)
    if (handlers) {
      handlers.forEach(handler => handler(event))
    }

    // Also emit to wildcard handlers
    const wildcardHandlers = this.handlers.get('pipeline_start' as PipelineEventType)
    if (wildcardHandlers) {
      wildcardHandlers.forEach(handler => handler(event))
    }
  }

  disconnect(): void {
    if (this.ws) {
      this.ws.close()
      this.ws = null
    }
  }

  isConnected(): boolean {
    return this.ws !== null && this.ws.readyState === WebSocket.OPEN
  }
}
