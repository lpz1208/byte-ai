<template>
  <div class="home-view">
    <div class="home-hero">
      <h1>超级个体</h1>
      <p class="hero-subtitle">AI 驱动的全栈交付平台</p>
      <p class="hero-desc">描述你的产品需求，AI 将自动完成从需求分析、产品设计到代码部署的全流程。</p>
    </div>

    <div class="quick-start">
      <div class="input-card">
        <el-input
          v-model="quickInput"
          type="textarea"
          :rows="4"
          placeholder="描述你想要构建的功能...&#10;&#10;例如：为博客平台添加点赞功能，用户可以在文章详情页点赞，个人主页显示获赞总数"
          resize="none"
          @keydown.enter.ctrl="handleQuickStart"
        />
        <div class="input-footer">
          <span class="input-hint">Ctrl + Enter 快速提交</span>
          <el-button
            type="primary"
            size="large"
            :loading="starting"
            round
            @click="handleQuickStart"
          >
            启动流水线
          </el-button>
        </div>
      </div>
    </div>

    <!-- Example Requirements -->
    <div class="examples-section">
      <h3>试试这些需求</h3>
      <div class="example-grid">
        <div
          v-for="ex in examples"
          :key="ex.title"
          class="example-card"
          @click="quickInput = ex.text"
        >
          <div class="example-icon">{{ ex.icon }}</div>
          <div class="example-content">
            <div class="example-title">{{ ex.title }}</div>
            <div class="example-desc">{{ ex.desc }}</div>
          </div>
        </div>
      </div>
    </div>

    <!-- Recent Pipelines -->
    <div v-if="recentPipelines.length > 0" class="recent-section">
      <h3>近期项目</h3>
      <div class="pipeline-grid">
        <div
          v-for="p in recentPipelines"
          :key="p.id"
          class="pipeline-card"
          @click="goToPipeline(p)"
        >
          <div class="pipeline-card-header">
            <el-tag :type="statusType(p.status)" size="small" effect="dark" round>
              {{ statusLabel(p.status) }}
            </el-tag>
            <span class="pipeline-card-time">{{ formatDate(p.created_at) }}</span>
          </div>
          <div class="pipeline-card-input">{{ truncate(p.input, 100) }}</div>
          <div v-if="p.current_stage" class="pipeline-card-stage">
            <span class="stage-dot-small" :class="statusDotClass(p.status)"></span>
            {{ stageLabelFromName(p.current_stage) }}
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { usePipelineStore } from '@/stores/pipeline'

const stageLabels: Record<string, string> = {
  clarify: '需求澄清', design: '产品设计', plan: '任务规划',
  locate: '文件定位', generate: '代码生成', develop: '代码写入',
  test: '自动测试', review: '质量审查', deploy: '部署上线', knowledge: '知识沉淀'
}

const router = useRouter()
const store = usePipelineStore()

const quickInput = ref('')
const starting = ref(false)

const examples = [
  {
    icon: '📝',
    title: '博客评论功能',
    desc: '为文章添加评论和回复功能',
    text: '为博客平台添加评论功能，用户可以在文章下方发表评论，支持回复和点赞，按时间排序展示'
  },
  {
    icon: '🔐',
    title: '用户权限系统',
    desc: '角色化权限管理和访问控制',
    text: '实现基于角色的权限管理系统，支持管理员、编辑、普通用户三种角色，不同角色有不同的操作权限'
  },
  {
    icon: '📊',
    title: '数据统计仪表盘',
    desc: '可视化展示关键业务指标',
    text: '为后台管理系统添加数据统计仪表盘，展示用户增长趋势、文章发布量、活跃用户等关键指标'
  },
  {
    icon: '🔔',
    title: '消息通知系统',
    desc: '站内通知和邮件提醒',
    text: '实现消息通知系统，当文章被评论、点赞或有新粉丝时，通过站内信通知用户，并支持邮件提醒'
  }
]

const recentPipelines = computed(() => {
  return Object.values(store.pipelines)
    .sort((a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime())
    .slice(0, 6)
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

function goToPipeline(p: { id: string }) {
  store.setCurrentPipeline(p.id)
  router.push({ name: 'pipeline-detail', params: { id: p.id } })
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
    running: '运行中', completed: '已完成', failed: '失败',
    paused: '等待确认', aborted: '已终止', pending: '准备中'
  }
  return map[status] || status
}

function statusDotClass(status: string): string {
  switch (status) {
    case 'running': return 'running'
    case 'completed': return 'completed'
    case 'failed': return 'failed'
    case 'paused': return 'paused'
    default: return ''
  }
}

function stageLabelFromName(name: string): string {
  return stageLabels[name] || name || '-'
}

function truncate(str: string, len: number): string {
  if (!str) return ''
  return str.length > len ? str.slice(0, len) + '...' : str
}

function formatDate(ts: string): string {
  if (!ts) return ''
  const d = new Date(ts)
  return d.toLocaleString('zh-CN', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
}

onMounted(async () => {
  await store.loadPipelines()
})
</script>

<style scoped>
.home-view {
  padding: 48px 40px;
  max-width: 860px;
  margin: 0 auto;
}

/* Hero */
.home-hero {
  text-align: center;
  margin-bottom: 40px;
}

.home-hero h1 {
  font-size: 36px;
  font-weight: 700;
  color: var(--text-primary);
  margin-bottom: 8px;
  letter-spacing: -0.5px;
}

.hero-subtitle {
  font-size: 18px;
  color: var(--accent-light);
  font-weight: 500;
  margin-bottom: 10px;
}

.hero-desc {
  font-size: 15px;
  color: var(--text-muted);
  line-height: 1.6;
  max-width: 480px;
  margin: 0 auto;
}

/* Quick Start */
.quick-start {
  margin-bottom: 36px;
}

.input-card {
  background: var(--bg-card);
  border: 1px solid var(--border-subtle);
  border-radius: 20px;
  padding: 20px;
  transition: border-color 0.2s;
}

.input-card:focus-within {
  border-color: var(--accent);
}

.input-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-top: 14px;
}

.input-hint {
  font-size: 12px;
  color: var(--text-muted);
}

/* Examples */
.examples-section {
  margin-bottom: 36px;
}

.examples-section h3 {
  font-size: 15px;
  font-weight: 600;
  color: var(--text-secondary);
  margin-bottom: 14px;
}

.example-grid {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: 12px;
}

.example-card {
  display: flex;
  align-items: flex-start;
  gap: 14px;
  padding: 16px;
  background: var(--bg-card);
  border: 1px solid var(--border-subtle);
  border-radius: 14px;
  cursor: pointer;
  transition: all 0.2s;
}

.example-card:hover {
  border-color: var(--accent);
  background: var(--bg-card-hover);
  transform: translateY(-1px);
}

.example-icon {
  font-size: 24px;
  flex-shrink: 0;
  margin-top: 2px;
}

.example-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--text-primary);
  margin-bottom: 4px;
}

.example-desc {
  font-size: 12px;
  color: var(--text-muted);
  line-height: 1.4;
}

/* Recent Pipelines */
.recent-section h3 {
  font-size: 15px;
  font-weight: 600;
  color: var(--text-secondary);
  margin-bottom: 14px;
}

.pipeline-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
  gap: 12px;
}

.pipeline-card {
  padding: 16px;
  background: var(--bg-card);
  border: 1px solid var(--border-subtle);
  border-radius: 14px;
  cursor: pointer;
  transition: all 0.2s;
}

.pipeline-card:hover {
  border-color: var(--accent);
  transform: translateY(-1px);
}

.pipeline-card-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 10px;
}

.pipeline-card-time {
  font-size: 12px;
  color: var(--text-muted);
}

.pipeline-card-input {
  font-size: 13px;
  color: var(--text-secondary);
  line-height: 1.5;
  margin-bottom: 10px;
}

.pipeline-card-stage {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--text-muted);
}

.stage-dot-small {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--border-color);
}

.stage-dot-small.running {
  background: var(--accent);
  animation: dot-pulse 2s infinite;
}

.stage-dot-small.completed { background: var(--success); }
.stage-dot-small.paused { background: var(--warning); }
.stage-dot-small.failed { background: var(--danger); }

@keyframes dot-pulse {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.4; }
}
</style>
