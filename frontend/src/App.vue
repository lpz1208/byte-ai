<template>
  <div class="app-container">
    <!-- Left Sidebar -->
    <aside class="sidebar">
      <div class="sidebar-header">
        <h2>超级个体</h2>
        <button class="new-chat-btn" @click="newConversation">
          <span>＋</span> 新建对话
        </button>
      </div>
      <div class="sidebar-content">
        <div class="conv-label">对话记录</div>
        <div class="conv-list">
          <div
            v-for="p in sortedPipelines"
            :key="p.id"
            class="conv-item"
            :class="{ active: currentPipelineId === p.id }"
            @click="selectPipeline(p.id)"
          >
            <span class="conv-dot" :class="p.status"></span>
            <span class="conv-title">{{ pipelineTitle(p) }}</span>
            <span class="conv-time">{{ formatTime(p.created_at) }}</span>
          </div>
          <div v-if="sortedPipelines.length === 0" class="empty-sidebar">
            还没有对话记录<br />点击上方按钮开始
          </div>
        </div>
      </div>
    </aside>

    <!-- Main Chat Area -->
    <div class="chat-area">
      <router-view />
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted } from 'vue'
import { useRouter } from 'vue-router'
import { usePipelineStore } from '@/stores/pipeline'
import './App.css'

const router = useRouter()
const store = usePipelineStore()

const currentPipelineId = computed(() => store.currentPipelineId)

const sortedPipelines = computed(() => {
  return Object.values(store.pipelines).sort((a, b) => {
    return new Date(b.created_at).getTime() - new Date(a.created_at).getTime()
  })
})

function pipelineTitle(p: any): string {
  const clarifyData = p.stage_outputs?.clarify?.data
  if (clarifyData?.user_story) {
    const s = clarifyData.user_story as string
    return s.length > 30 ? s.slice(0, 30) + '...' : s
  }
  if (!p.input) return '未命名对话'
  return p.input.length > 30 ? p.input.slice(0, 30) + '...' : p.input
}

function newConversation() {
  router.push('/')
}

function selectPipeline(id: string) {
  store.setCurrentPipeline(id)
  router.push({ name: 'pipeline-detail', params: { id } })
}

function formatTime(ts: string | number): string {
  if (!ts) return ''
  const d = new Date(ts)
  const now = new Date()
  const diffMs = now.getTime() - d.getTime()
  if (diffMs < 60000) return '刚刚'
  if (diffMs < 3600000) return `${Math.floor(diffMs / 60000)}分前`
  if (diffMs < 86400000) return `${Math.floor(diffMs / 3600000)}时前`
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
