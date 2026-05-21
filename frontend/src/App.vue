<template>
  <div class="app-container">
    <!-- Left Sidebar -->
    <aside class="sidebar sidebar-left">
      <div class="sidebar-header">
        <h2 class="app-title">超级个体</h2>
        <el-button
          type="primary"
          size="small"
          @click="showNewPipeline = true"
          style="width: 100%"
        >
          <el-icon><Plus /></el-icon>
          新建流水线
        </el-button>
      </div>
      <div class="sidebar-content">
        <div class="pipeline-list">
          <div
            v-for="p in sortedPipelines"
            :key="p.id"
            class="pipeline-item"
            :class="{ active: currentPipelineId === p.id }"
            @click="selectPipeline(p.id)"
          >
            <div class="pipeline-item-header">
              <el-tag
                :type="statusTagType(p.status)"
                size="small"
                effect="dark"
              >
                {{ statusLabel(p.status) }}
              </el-tag>
              <span class="pipeline-time">{{ formatTime(p.created_at) }}</span>
            </div>
            <div class="pipeline-item-input">
              {{ truncate(p.input, 60) }}
            </div>
            <div v-if="p.current_stage" class="pipeline-item-stage">
              {{ stageLabel(p.current_stage) }}
            </div>
          </div>
          <el-empty
            v-if="sortedPipelines.length === 0"
            description="暂无流水线"
            :image-size="60"
          />
        </div>
      </div>
    </aside>

    <!-- Center Content -->
    <main class="main-content">
      <router-view />
    </main>

    <!-- Right Sidebar -->
    <aside class="sidebar sidebar-right">
      <div class="sidebar-header">
        <h3>事件流</h3>
      </div>
      <div class="sidebar-content events-panel">
        <div
          v-for="(evt, idx) in recentEvents"
          :key="idx"
          class="event-item"
          :class="'event-' + evt.type"
        >
          <div class="event-header">
            <el-tag
              :type="eventTypeTag(evt.type)"
              size="small"
            >
              {{ eventTypeLabel(evt.type) }}
            </el-tag>
            <span class="event-time">{{ formatTime(evt.timestamp) }}</span>
          </div>
          <div v-if="evt.stage" class="event-stage">
            阶段: {{ stageLabel(evt.stage) }}
          </div>
        </div>
        <el-empty
          v-if="recentEvents.length === 0"
          description="暂无事件"
          :image-size="60"
        />
      </div>
    </aside>

    <!-- New Pipeline Dialog -->
    <el-dialog
      v-model="showNewPipeline"
      title="新建流水线"
      width="520px"
    >
      <el-input
        v-model="newPipelineInput"
        type="textarea"
        :rows="4"
        placeholder="描述你想要构建的功能需求..."
        @keydown.enter.ctrl="startNewPipeline"
      />
      <template #footer>
        <el-button @click="showNewPipeline = false">取消</el-button>
        <el-button
          type="primary"
          :loading="starting"
          @click="startNewPipeline"
        >
          开始
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useRouter } from 'vue-router'
import { usePipelineStore } from '@/stores/pipeline'
import { Plus } from '@element-plus/icons-vue'
import './App.css'

const stageLabels: Record<string, string> = {
  clarify: '需求澄清',
  design: '产品设计',
  plan: '技术规划',
  locate: '文件定位',
  generate: '代码生成',
  develop: '代码写入',
  test: '自动测试',
  review: '代码审查',
  deploy: '部署',
  knowledge: '知识沉淀'
}

const router = useRouter()
const store = usePipelineStore()

const showNewPipeline = ref(false)
const newPipelineInput = ref('')
const starting = ref(false)

const currentPipelineId = computed(() => store.currentPipelineId)

const sortedPipelines = computed(() => {
  return Object.values(store.pipelines).sort((a, b) => {
    return new Date(b.created_at).getTime() - new Date(a.created_at).getTime()
  })
})

const recentEvents = computed(() => {
  return store.events.slice(-50).reverse()
})

function selectPipeline(id: string) {
  store.setCurrentPipeline(id)
  router.push({ name: 'pipeline-detail', params: { id } })
}

async function startNewPipeline() {
  if (!newPipelineInput.value.trim()) return
  starting.value = true
  try {
    const pipeline = await store.startPipeline(newPipelineInput.value.trim())
    newPipelineInput.value = ''
    showNewPipeline.value = false
    router.push({ name: 'pipeline-detail', params: { id: pipeline.id } })
  } catch (err) {
    console.error('Failed to start pipeline:', err)
  } finally {
    starting.value = false
  }
}

function stageLabel(name: string): string {
  return stageLabels[name] || name
}

function statusLabel(status: string): string {
  const map: Record<string, string> = {
    running: '运行中',
    completed: '已完成',
    failed: '失败',
    paused: '已暂停',
    aborted: '已终止',
    pending: '等待中'
  }
  return map[status] || status
}

function statusTagType(status: string): string {
  switch (status) {
    case 'running': return ''
    case 'completed': return 'success'
    case 'failed': return 'danger'
    case 'paused': return 'warning'
    case 'aborted': return 'info'
    default: return 'info'
  }
}

function eventTypeTag(type: string): string {
  switch (type) {
    case 'pipeline_start': return ''
    case 'stage_start': return ''
    case 'stage_complete': return 'success'
    case 'stage_paused': return 'warning'
    case 'pipeline_complete': return 'success'
    case 'pipeline_failed': return 'danger'
    default: return 'info'
  }
}

function eventTypeLabel(type: string): string {
  const map: Record<string, string> = {
    pipeline_start: '流水线启动',
    stage_start: '阶段开始',
    stage_complete: '阶段完成',
    stage_paused: '等待确认',
    pipeline_complete: '流水线完成',
    pipeline_failed: '流水线失败'
  }
  return map[type] || type
}

function truncate(str: string, len: number): string {
  if (!str) return ''
  return str.length > len ? str.slice(0, len) + '...' : str
}

function formatTime(ts: string | number): string {
  if (!ts) return ''
  const d = new Date(ts)
  const now = new Date()
  const diffMs = now.getTime() - d.getTime()
  if (diffMs < 60000) return '刚刚'
  if (diffMs < 3600000) return `${Math.floor(diffMs / 60000)} 分钟前`
  if (diffMs < 86400000) return `${Math.floor(diffMs / 3600000)} 小时前`
  return d.toLocaleDateString('zh-CN')
}

onMounted(async () => {
  store.connectWebSocket()
  await store.loadPipelines()
})

onUnmounted(() => {
  store.disconnectWebSocket()
})
</script>
