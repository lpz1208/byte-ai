<template>
  <div class="app-container">
    <!-- Left Sidebar -->
    <aside class="sidebar sidebar-left">
      <div class="sidebar-header">
        <h2 class="app-title">
          <span class="app-logo">S</span>
          超级个体
        </h2>
        <el-button
          type="primary"
          size="small"
          round
          @click="showNewPipeline = true"
          style="width: 100%"
        >
          <el-icon><Plus /></el-icon>
          新建需求
        </el-button>
      </div>
      <div class="sidebar-content">
        <div class="sidebar-label">我的项目</div>
        <div class="pipeline-list">
          <div
            v-for="p in sortedPipelines"
            :key="p.id"
            class="pipeline-item"
            :class="{ active: currentPipelineId === p.id }"
            @click="selectPipeline(p.id)"
          >
            <div class="pipeline-item-header">
              <span class="pipeline-status-dot" :class="p.status"></span>
              <span class="pipeline-item-title">{{ pipelineTitle(p) }}</span>
              <span class="pipeline-time">{{ formatTime(p.created_at) }}</span>
            </div>
            <div v-if="p.current_stage" class="pipeline-item-stage">
              {{ stageLabel(p.current_stage) }}
            </div>
          </div>
          <div v-if="sortedPipelines.length === 0" class="empty-sidebar">
            <p>还没有项目</p>
            <span>点击上方按钮创建第一个需求</span>
          </div>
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
        <h3>实时动态</h3>
      </div>
      <div class="sidebar-content events-panel">
        <div
          v-for="(evt, idx) in recentEvents"
          :key="idx"
          class="event-item"
          :class="'event-' + evt.type"
        >
          <div class="event-header">
            <span class="event-dot" :class="evt.type"></span>
            <span class="event-type-label">{{ eventTypeLabel(evt.type) }}</span>
            <span class="event-time">{{ formatTime(evt.timestamp) }}</span>
          </div>
          <div v-if="evt.stage" class="event-stage">
            {{ stageLabel(evt.stage) }}
          </div>
        </div>
        <div v-if="recentEvents.length === 0" class="empty-sidebar">
          <p>暂无动态</p>
          <span>启动流水线后这里会显示实时进展</span>
        </div>
      </div>
    </aside>

    <!-- New Pipeline Dialog -->
    <el-dialog
      v-model="showNewPipeline"
      title="描述你的需求"
      width="540px"
    >
      <p class="dialog-desc">用自然语言描述你想要构建的产品功能，AI 会自动完成需求分析到代码部署的全流程。</p>
      <el-input
        v-model="newPipelineInput"
        type="textarea"
        :rows="5"
        placeholder="例如：为博客平台添加评论功能，用户可以在文章下方发表评论，支持回复和点赞..."
        @keydown.enter.ctrl="startNewPipeline"
      />
      <template #footer>
        <el-button round @click="showNewPipeline = false">取消</el-button>
        <el-button
          type="primary"
          round
          :loading="starting"
          @click="startNewPipeline"
        >
          启动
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
  clarify: '需求澄清', design: '产品设计', plan: '任务规划',
  locate: '文件定位', generate: '代码生成', develop: '代码写入',
  test: '自动测试', review: '质量审查', deploy: '部署上线', knowledge: '知识沉淀'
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

function pipelineTitle(p: any): string {
  // Try to use clarify output's user_story, fall back to input
  const clarifyData = p.stage_outputs?.clarify?.data
  if (clarifyData?.user_story) {
    const story = clarifyData.user_story as string
    return story.length > 50 ? story.slice(0, 50) + '...' : story
  }
  if (!p.input) return '未命名项目'
  return p.input.length > 50 ? p.input.slice(0, 50) + '...' : p.input
}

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

function formatTime(ts: string | number): string {
  if (!ts) return ''
  const d = new Date(ts)
  const now = new Date()
  const diffMs = now.getTime() - d.getTime()
  if (diffMs < 60000) return '刚刚'
  if (diffMs < 3600000) return `${Math.floor(diffMs / 60000)}分钟前`
  if (diffMs < 86400000) return `${Math.floor(diffMs / 3600000)}小时前`
  return d.toLocaleDateString('zh-CN')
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

onMounted(async () => {
  store.connectWebSocket()
  await store.loadPipelines()
})

onUnmounted(() => {
  store.disconnectWebSocket()
})
</script>
