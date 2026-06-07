<template>
  <div class="monitor-page">
    <header class="monitor-header">
      <div>
        <h1>监控</h1>
        <p class="monitor-subtitle">最近刷新：{{ lastLoadedText }}</p>
      </div>
      <button class="refresh-btn" @click="load" :disabled="loading">
        {{ loading ? '刷新中' : '刷新' }}
      </button>
    </header>

    <div v-if="error" class="error-banner">
      {{ error }}
    </div>

    <section class="metric-grid">
      <div class="metric-card">
        <span class="metric-label">流水线</span>
        <strong>{{ n(summary.total_pipelines) }}</strong>
      </div>
      <div class="metric-card">
        <span class="metric-label">完成 / 失败</span>
        <strong>{{ n(summary.completed_pipelines) }} / {{ n(summary.failed_pipelines) }}</strong>
      </div>
      <div class="metric-card">
        <span class="metric-label">Tokens</span>
        <strong>{{ n(summary.total_tokens) }}</strong>
      </div>
      <div class="metric-card">
        <span class="metric-label">成本</span>
        <strong>{{ money(summary.total_cost) }}</strong>
      </div>
      <div class="metric-card">
        <span class="metric-label">平均耗时</span>
        <strong>{{ ms(summary.avg_duration_ms) }}</strong>
      </div>
      <div class="metric-card">
        <span class="metric-label">平均 Tokens</span>
        <strong>{{ n(summary.avg_tokens_per_run) }}</strong>
      </div>
    </section>

    <section class="panel">
      <h2>最近运行</h2>
      <table>
        <thead>
          <tr>
            <th>Pipeline</th>
            <th>状态</th>
            <th>Tokens</th>
            <th>耗时</th>
            <th>成本</th>
            <th>阶段调用</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in records" :key="row.pipeline_id">
            <td>{{ short(row.pipeline_id) }}</td>
            <td>{{ row.status }}</td>
            <td>{{ n(row.total_tokens) }}</td>
            <td>{{ ms(row.total_duration_ms) }}</td>
            <td>{{ money(row.total_cost) }}</td>
            <td>{{ stageCalls(row) }}</td>
          </tr>
          <tr v-if="!records.length">
            <td colspan="6" class="empty">
              {{ error ? '监控数据加载失败，请检查后端连接。' : '暂无监控数据，流水线启动或完成后会出现在这里。' }}
            </td>
          </tr>
        </tbody>
      </table>
    </section>

    <section class="panel">
      <h2>Skill 注册</h2>
      <div class="skill-list">
        <span v-for="s in patternSkills" :key="s.name" class="skill-chip">{{ s.label || s.name }}</span>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { observabilityApi } from '@/api/wails-client'
import { getEventClient, type PipelineEvent } from '@/api/wails-events'

const loading = ref(false)
const error = ref('')
const lastLoadedAt = ref<Date | null>(null)
const summary = ref<Record<string, any>>({})
const records = ref<Record<string, any>[]>([])
const skills = ref<Record<string, any>>({})
const patternSkills = computed(() => skills.value.pattern_skills || [])
const lastLoadedText = computed(() => lastLoadedAt.value ? lastLoadedAt.value.toLocaleTimeString('zh-CN') : '尚未刷新')

let timer: number | undefined
let unsubscribeEvents: (() => void) | undefined

async function load() {
  loading.value = true
  error.value = ''
  try {
    const [s, r, k] = await Promise.all([
      observabilityApi.summary(),
      observabilityApi.listMetrics(),
      observabilityApi.skills()
    ])
    summary.value = s || {}
    records.value = r || []
    skills.value = k || {}
    lastLoadedAt.value = new Date()
  } catch (err: any) {
    error.value = normalizeError(err)
    console.error('[Monitoring] load failed:', err)
  } finally {
    loading.value = false
  }
}

function normalizeError(err: any) {
  if (!err) return '监控数据加载失败'
  if (typeof err === 'string') return err
  if (err.message) return err.message
  return String(err)
}

function n(v: any) {
  return Number(v || 0).toLocaleString('zh-CN')
}

function money(v: any) {
  return '$' + Number(v || 0).toFixed(6)
}

function ms(v: any) {
  const num = Number(v || 0)
  if (num >= 1000) return (num / 1000).toFixed(1) + 's'
  return num + 'ms'
}

function short(id: string) {
  return id ? id.slice(0, 8) : '-'
}

function stageCalls(row: any) {
  const stages = row.stages || []
  return stages.map((s: any) => `${s.stage}:${s.model_calls || 0}`).join(' · ') || '-'
}

function handlePipelineEvent(event: PipelineEvent) {
  if ([
    'pipeline_start',
    'stage_complete',
    'stage_paused',
    'pipeline_complete',
    'pipeline_failed',
    'pipeline_aborted'
  ].includes(event.type)) {
    void load()
  }
}

onMounted(async () => {
  await load()
  const eventClient = getEventClient()
  await eventClient.connect()
  unsubscribeEvents = eventClient.onAny(handlePipelineEvent)
  timer = window.setInterval(() => {
    void load()
  }, 5000)
})

onUnmounted(() => {
  if (timer !== undefined) {
    window.clearInterval(timer)
  }
  unsubscribeEvents?.()
})
</script>

<style scoped>
.monitor-page {
  height: 100%;
  overflow-y: auto;
  padding: 24px;
  background: #f7f7f5;
}

.monitor-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 18px;
}

.monitor-header h1 {
  margin: 0;
  font-size: 24px;
}

.monitor-subtitle {
  margin: 4px 0 0;
  color: #777;
  font-size: 12px;
}

.error-banner {
  margin-bottom: 12px;
  padding: 10px 12px;
  border: 1px solid #f1b8b8;
  background: #fff3f3;
  color: #9f2d2d;
  border-radius: 6px;
  font-size: 13px;
}

.refresh-btn {
  border: 1px solid #ddd;
  background: white;
  border-radius: 6px;
  padding: 8px 12px;
  cursor: pointer;
}

.metric-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
  gap: 12px;
  margin-bottom: 18px;
}

.metric-card,
.panel {
  background: #fff;
  border: 1px solid #e5e5e5;
  border-radius: 8px;
}

.metric-card {
  padding: 14px;
}

.metric-label {
  display: block;
  font-size: 12px;
  color: #777;
  margin-bottom: 8px;
}

.metric-card strong {
  font-size: 20px;
}

.panel {
  padding: 16px;
  margin-bottom: 18px;
}

.panel h2 {
  margin: 0 0 12px;
  font-size: 16px;
}

table {
  width: 100%;
  border-collapse: collapse;
  font-size: 13px;
}

th,
td {
  text-align: left;
  padding: 9px 8px;
  border-bottom: 1px solid #eee;
}

th {
  color: #666;
  font-weight: 600;
}

.empty {
  color: #888;
  text-align: center;
}

.skill-list {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.skill-chip {
  border: 1px solid #d8ddd8;
  background: #f5faf7;
  border-radius: 999px;
  padding: 5px 10px;
  font-size: 12px;
}
</style>
