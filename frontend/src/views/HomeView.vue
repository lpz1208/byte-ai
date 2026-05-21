<template>
  <div class="home-view">
    <div class="home-welcome">
      <h1>超级个体</h1>
      <p>AI 驱动的全栈交付系统。描述你想要构建的功能，让流水线自动完成从需求澄清到代码部署的全流程。</p>
    </div>

    <div class="quick-start">
      <h3>快速开始</h3>
      <div class="quick-start-input">
        <el-input
          v-model="quickInput"
          type="textarea"
          :rows="3"
          placeholder="描述你的项目需求，例如：构建一个博客平台的 REST API，包含用户认证、文章增删改查和评论系统..."
          @keydown.enter.ctrl="handleQuickStart"
        />
        <el-button
          type="primary"
          size="large"
          :loading="starting"
          style="margin-top: 14px; width: 100%"
          @click="handleQuickStart"
        >
          <el-icon><VideoPlay /></el-icon>
          启动流水线
        </el-button>
      </div>
    </div>

    <div class="chat-section">
      <h3>AI 对话</h3>
      <ChatPanel />
    </div>

    <div class="recent-section">
      <h3>近期流水线</h3>
      <el-table
        :data="recentPipelines"
        style="width: 100%"
        @row-click="goToPipeline"
      >
        <el-table-column prop="input" label="需求描述" min-width="200">
          <template #default="{ row }">
            {{ truncate(row.input, 80) }}
          </template>
        </el-table-column>
        <el-table-column prop="status" label="状态" width="120">
          <template #default="{ row }">
            <el-tag :type="statusType(row.status)" size="small">
              {{ statusLabel(row.status) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="current_stage" label="当前阶段" width="140">
          <template #default="{ row }">
            {{ stageLabel(row.current_stage) }}
          </template>
        </el-table-column>
        <el-table-column label="创建时间" width="160">
          <template #default="{ row }">
            {{ formatDate(row.created_at) }}
          </template>
        </el-table-column>
      </el-table>
      <el-empty
        v-if="recentPipelines.length === 0"
        description="暂无流水线记录，点击上方按钮开始创建"
        :image-size="80"
      />
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { usePipelineStore } from '@/stores/pipeline'
import { VideoPlay } from '@element-plus/icons-vue'
import ChatPanel from '@/components/ChatPanel.vue'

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

const quickInput = ref('')
const starting = ref(false)

const recentPipelines = computed(() => {
  return Object.values(store.pipelines)
    .sort((a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime())
    .slice(0, 10)
})

async function handleQuickStart() {
  if (!quickInput.value.trim()) return
  starting.value = true
  try {
    const pipeline = await store.startPipeline(quickInput.value.trim())
    quickInput.value = ''
    router.push({ name: 'pipeline-detail', params: { id: pipeline.id } })
  } catch (err) {
    console.error('Failed to start pipeline:', err)
  } finally {
    starting.value = false
  }
}

function goToPipeline(row: { id: string }) {
  store.setCurrentPipeline(row.id)
  router.push({ name: 'pipeline-detail', params: { id: row.id } })
}

function statusType(status: string): string {
  switch (status) {
    case 'running': return ''
    case 'completed': return 'success'
    case 'failed': return 'danger'
    case 'paused': return 'warning'
    default: return 'info'
  }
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

function stageLabel(name: string): string {
  return stageLabels[name] || name || '-'
}

function truncate(str: string, len: number): string {
  if (!str) return ''
  return str.length > len ? str.slice(0, len) + '...' : str
}

function formatDate(ts: string): string {
  if (!ts) return ''
  return new Date(ts).toLocaleString('zh-CN')
}

onMounted(async () => {
  await store.loadPipelines()
})
</script>

<style scoped>
.chat-section {
  margin-bottom: 32px;
}
</style>
