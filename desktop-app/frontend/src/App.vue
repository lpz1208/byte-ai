<template>
  <div class="app-container">
    <aside class="sidebar">
      <div class="sidebar-header">
        <h2>超级个体</h2>
        <button class="new-chat-btn" @click="handleNewWorkspace" :disabled="creating">
          <span>＋</span> 新建工作空间
        </button>
      </div>
      <div class="sidebar-content">
        <div class="global-nav">
          <div class="new-conv-btn" @click="openMonitor">
            <span>◇</span> 监控面板
          </div>
        </div>
        <div
          v-for="ws in wsStore.workspaces"
          :key="ws.id"
          class="ws-group"
        >
          <!-- Workspace row (click to expand) -->
          <div
            class="conv-item ws-item"
            :class="{ expanded: expandedWs === ws.id }"
          >
            <div class="conv-item-main" @click="toggleExpand(ws.id)">
              <span class="expand-arrow">{{ expandedWs === ws.id ? '▾' : '▸' }}</span>
              <span class="ws-icon">📁</span>
              <div class="conv-info">
                <span class="conv-title">{{ ws.name }}</span>
                <span class="conv-path">{{ ws.path }}</span>
              </div>
            </div>
            <button class="delete-btn" @click.stop="deleteWorkspace(ws.id)" title="删除工作空间">×</button>
          </div>

          <!-- Pipelines inside workspace -->
          <div v-if="expandedWs === ws.id" class="ws-children">
            <div class="new-conv-btn" @click="newPipelineIn(ws.id)">
              <span>＋</span> 新建对话
            </div>
            <div
              v-for="p in getPipelinesFor(ws.id)"
              :key="p.id"
              class="conv-item pipeline-item"
              :class="{ active: store.currentPipelineId === p.id }"
            >
              <div class="conv-item-main" @click="openPipeline(p.id)">
                <span class="conv-dot" :class="p.status"></span>
                <span class="conv-title">{{ truncate(p.input, 28) }}</span>
                <span class="conv-time">{{ formatTime(p.created_at) }}</span>
              </div>
              <button class="delete-btn" @click.stop="deletePipeline(p.id)" title="删除对话">×</button>
            </div>
          </div>
        </div>

        <div v-if="wsStore.workspaces.length === 0" class="empty-sidebar">
          还没有工作空间<br />点击上方按钮创建
        </div>
      </div>
    </aside>

    <div class="chat-area">
      <router-view />
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, watch, onMounted, onUnmounted } from 'vue'
import { useRouter } from 'vue-router'
import { usePipelineStore } from '@/stores/pipeline'
import { useWorkspaceStore } from '@/stores/workspace'
import { ConfirmDelete } from '../wailsjs/go/main/App'
import './App.css'

const router = useRouter()
const store = usePipelineStore()
const wsStore = useWorkspaceStore()
const creating = ref(false)
const expandedWs = ref<string | null>(null)

async function handleNewWorkspace() {
  if (creating.value) return
  creating.value = true
  try {
    const path = await wsStore.pickFolder()
    if (path) {
      const ws = await wsStore.createWorkspace(path)
      expandedWs.value = ws.id
    }
  } catch (err) {
    console.error('Failed to create workspace:', err)
  } finally {
    creating.value = false
  }
}

async function toggleExpand(wsId: string) {
  if (expandedWs.value === wsId) {
    expandedWs.value = null
    return
  }
  expandedWs.value = wsId
  await store.loadPipelinesByWorkspace(wsId)
}

function getPipelinesFor(wsId: string) {
  return store.getPipelinesForWorkspace(wsId)
}

function openPipeline(id: string) {
  store.setCurrentPipeline(id)
  router.push({ name: 'pipeline-detail', params: { id } })
}

function newPipelineIn(wsId: string) {
  wsStore.selectWorkspace(wsId)
  router.push({ name: 'home' })
}

function openMonitor() {
  store.setCurrentPipeline(null)
  router.push({ name: 'monitor' })
}

function truncate(s: string, n: number): string {
  if (!s) return '未命名'
  return s.length > n ? s.slice(0, n) + '...' : s
}

function formatTime(ts: string): string {
  if (!ts) return ''
  const d = new Date(ts)
  const now = new Date()
  const diffMs = now.getTime() - d.getTime()
  if (diffMs < 60000) return '刚刚'
  if (diffMs < 3600000) return `${Math.floor(diffMs / 60000)}分前`
  if (diffMs < 86400000) return `${Math.floor(diffMs / 3600000)}时前`
  return d.toLocaleDateString('zh-CN')
}

async function deletePipeline(id: string) {
  console.log('[App] ====== 用户请求删除对话 ======')
  console.log('[App] deletePipeline: id=', id)
  // 使用 Wails 运行时对话框（浏览器 confirm() 在 WebView 中不可用）
  const confirmed = await ConfirmDelete('删除对话', '确定要删除这个对话吗？此操作不可恢复。')
  if (!confirmed) {
    console.log('[App] 用户取消了删除操作')
    return
  }
  try {
    await store.deletePipeline(id)
    console.log('[App] 对话删除成功，刷新列表')
    if (expandedWs.value) {
      await store.loadPipelinesByWorkspace(expandedWs.value)
    }
    if (store.currentPipelineId === id) {
      router.push({ name: 'home' })
    }
    console.log('[App] ✓ 删除对话流程完成')
  } catch (err) {
    console.error('[App] ✗ 删除对话失败:', err)
  }
}

async function deleteWorkspace(id: string) {
  console.log('[App] ====== 用户请求删除工作空间 ======')
  console.log('[App] deleteWorkspace: id=', id)
  // 使用 Wails 运行时对话框（浏览器 confirm() 在 WebView 中不可用）
  const confirmed = await ConfirmDelete('删除工作空间', '确定要删除这个工作空间吗？这不会删除实际文件夹。')
  if (!confirmed) {
    console.log('[App] 用户取消了删除操作')
    return
  }
  try {
    await wsStore.deleteWorkspace(id)
    console.log('[App] 工作空间删除成功')
    if (expandedWs.value === id) {
      expandedWs.value = null
    }
    console.log('[App] ✓ 删除工作空间流程完成')
  } catch (err) {
    console.error('[App] ✗ 删除工作空间失败:', err)
  }
}

onMounted(async () => {
  store.connectEventClient()
  await wsStore.loadWorkspaces()
  if (wsStore.workspaces.length > 0) {
    expandedWs.value = wsStore.workspaces[0].id
    await store.loadPipelinesByWorkspace(wsStore.workspaces[0].id)
  }
})

// When a new pipeline is created, refresh the sidebar for the pipeline's workspace
watch(() => store.currentPipelineId, async (newId, oldId) => {
  if (!newId || newId === oldId) return
  const p = store.pipelines[newId]
  if (!p?.workspace_id) return
  // Expand and refresh the workspace this pipeline belongs to
  expandedWs.value = p.workspace_id
  await store.loadPipelinesByWorkspace(p.workspace_id)
})

onUnmounted(() => {
  store.disconnectEventClient()
})
</script>

<style scoped>
.ws-group {
  margin-bottom: 2px;
}

.global-nav {
  margin-bottom: 8px;
  padding-bottom: 8px;
  border-bottom: 1px solid #ececec;
}

.ws-item {
  border-radius: 8px;
}

.expand-arrow {
  font-size: 10px;
  color: #999;
  width: 12px;
  flex-shrink: 0;
}

.ws-icon {
  font-size: 14px;
  flex-shrink: 0;
}

.ws-children {
  padding-left: 20px;
}

.pipeline-item {
  padding: 8px 12px;
}

.empty-children {
  font-size: 12px;
  color: #bbb;
  padding: 8px 12px;
}

.new-conv-btn {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 6px 12px;
  margin: 4px 0;
  border-radius: 6px;
  font-size: 12px;
  color: #666;
  cursor: pointer;
  transition: background 0.15s;
}

.new-conv-btn:hover {
  background: #eee;
  color: #333;
}

.conv-dot.running { background: #2563eb; }
</style>
