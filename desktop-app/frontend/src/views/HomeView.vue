<template>
  <div class="welcome">
    <h1>超级个体</h1>
    <p>描述你的产品需求，AI 自动完成从需求分析到代码部署的全流程</p>
    <div class="example-grid">
      <div class="example-card" v-for="ex in examples" :key="ex.title" @click="quickInput = ex.text">
        <div class="example-title">{{ ex.title }}</div>
        <div class="example-desc">{{ ex.desc }}</div>
      </div>
    </div>
    <div class="input-bar" style="max-width: 720px; width: 100%; margin-top: 24px; padding: 0;">
      <div class="input-bar-inner">
        <textarea
          v-model="quickInput"
          rows="1"
          placeholder="描述你想要构建的功能..."
          @keydown.enter.exact.prevent="handleSend"
        ></textarea>
        <button class="send-btn" :disabled="!quickInput.trim() || sending" @click="handleSend">
          ↑
        </button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { usePipelineStore } from '@/stores/pipeline'
import { useWorkspaceStore } from '@/stores/workspace'

const router = useRouter()
const store = usePipelineStore()
const wsStore = useWorkspaceStore()
const quickInput = ref('')
const sending = ref(false)

const examples = [
  { title: '博客评论功能', desc: '用户可以在文章下方发表评论、回复和点赞', text: '为博客平台添加评论功能，用户可以在文章下方发表评论，支持回复和点赞，按时间排序' },
  { title: '用户权限管理', desc: '管理员、编辑、普通用户三种角色权限', text: '实现基于角色的权限管理，支持管理员、编辑、普通用户三种角色，不同角色有不同的操作权限' },
  { title: '数据统计仪表盘', desc: '用户增长、文章发布量等关键指标', text: '为后台管理添加数据统计仪表盘，展示用户增长趋势、文章发布量、活跃用户等指标' },
  { title: '消息通知系统', desc: '评论、点赞、新粉丝等站内通知', text: '实现消息通知系统，文章被评论或点赞时通过站内信通知用户，支持邮件提醒' }
]

async function handleSend() {
  if (!quickInput.value.trim() || sending.value) return
  sending.value = true
  try {
    // Use selected workspace, or fall back to the first available workspace
    let wsId = wsStore.currentWorkspaceId
    if (!wsId && wsStore.workspaces.length > 0) {
      wsId = wsStore.workspaces[0].id
    }
    const p = await store.startPipeline(quickInput.value.trim(), wsId || undefined)
    quickInput.value = ''
    router.push({ name: 'pipeline-detail', params: { id: p.id } })
  } catch (err) {
    console.error('Failed to start pipeline:', err)
  } finally {
    sending.value = false
  }
}
</script>
