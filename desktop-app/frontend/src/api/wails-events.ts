// Wails 事件系统 - 替代 WebSocket
// 使用 Wails runtime 事件系统实现实时通信

import { EventsOn, EventsOff } from '../../wailsjs/runtime/runtime'

// 事件类型定义
export type PipelineEventType =
  | 'pipeline_start'
  | 'stage_start'
  | 'stage_stream'
  | 'stage_complete'
  | 'stage_paused'
  | 'pipeline_complete'
  | 'pipeline_failed'
  | 'pipeline_aborted'
  | 'catchup'

// 事件数据结构
export interface PipelineEvent {
  type: PipelineEventType
  pipeline_id: string
  stage?: string
  data?: any
  timestamp: number
}

// 事件处理器类型
export type EventHandler = (event: PipelineEvent) => void

/**
 * Wails 事件客户端
 * 替代 WebSocket，使用 Wails runtime 事件系统
 */
export class PipelineEventClient {
  private handlers: Map<PipelineEventType, Set<EventHandler>>
  private anyHandlers: Set<EventHandler>
  private connected: boolean = false

  constructor() {
    this.handlers = new Map()
    this.anyHandlers = new Set()
  }

  /**
   * 连接到事件系统
   * 在 Wails 中，事件系统始终可用，不需要真正的"连接"
   */
  connect(): Promise<void> {
    return new Promise((resolve) => {
      if (this.connected) {
        resolve()
        return
      }

      // 监听来自 Go 后端的流水线事件
      EventsOn('pipeline-event', (event: PipelineEvent) => {
        console.log('[WailsEvent] Received:', event)
        this.emit(event)
      })

      this.connected = true
      console.log('[WailsEvent] Connected to event system')
      resolve()
    })
  }

  /**
   * 监听特定类型的事件
   */
  on(eventType: PipelineEventType, handler: EventHandler): () => void {
    if (!this.handlers.has(eventType)) {
      this.handlers.set(eventType, new Set())
    }
    this.handlers.get(eventType)!.add(handler)

    // 返回取消监听函数
    return () => {
      this.handlers.get(eventType)?.delete(handler)
    }
  }

  /**
   * 监听所有事件
   */
  onAny(handler: EventHandler): () => void {
    this.anyHandlers.add(handler)
    return () => {
      this.anyHandlers.delete(handler)
    }
  }

  /**
   * 发射事件到处理器
   */
  private emit(event: PipelineEvent): void {
    // 调用特定类型的处理器
    const handlers = this.handlers.get(event.type)
    if (handlers) {
      handlers.forEach(h => {
        try {
          h(event)
        } catch (error) {
          console.error('[WailsEvent] Handler error:', error)
        }
      })
    }

    // 调用通用处理器
    this.anyHandlers.forEach(h => {
      try {
        h(event)
      } catch (error) {
        console.error('[WailsEvent] AnyHandler error:', error)
      }
    })
  }

  /**
   * 断开连接
   */
  disconnect(): void {
    if (!this.connected) return

    EventsOff('pipeline-event')
    this.handlers.clear()
    this.anyHandlers.clear()
    this.connected = false
    console.log('[WailsEvent] Disconnected from event system')
  }

  /**
   * 检查连接状态
   * Wails 事件系统始终连接
   */
  isConnected(): boolean {
    return this.connected
  }
}

// 创建单例实例
let eventClient: PipelineEventClient | null = null

export function getEventClient(): PipelineEventClient {
  if (!eventClient) {
    eventClient = new PipelineEventClient()
  }
  return eventClient
}
