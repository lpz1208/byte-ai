<template>
  <div class="pipeline-panel" v-if="state">
    <!-- Header -->
    <div class="pipeline-header">
      <div style="display: flex; align-items: center; gap: 14px;">
        <el-button text @click="$router.push('/')">
          <el-icon><ArrowLeft /></el-icon>
        </el-button>
        <div>
          <h2>流水线 {{ state.id.slice(0, 8) }}...</h2>
          <div class="pipeline-status-text">
            <el-tag :type="statusType(state.status)" size="small" effect="dark">
              {{ statusLabel(state.status) }}
            </el-tag>
            <span v-if="state.current_stage" style="margin-left: 8px;">
              当前: {{ stageLabelFromName(state.current_stage) }}
            </span>
            <span v-if="(state.fix_loop_count ?? 0) > 0" style="margin-left: 8px; color: var(--warning, #fdcb6e);">
              修复循环: {{ state.fix_loop_count }}
            </span>
          </div>
        </div>
      </div>
      <div style="display: flex; gap: 8px;">
        <el-button
          v-if="state.status === 'paused'"
          type="warning"
          size="small"
          @click="resumePipeline"
        >
          继续
        </el-button>
        <el-button
          v-if="state.status === 'running'"
          type="danger"
          size="small"
          @click="abortPipeline"
        >
          终止
        </el-button>
      </div>
    </div>

    <!-- Stage Progress Bar -->
    <div class="stage-progress">
      <h3>阶段进度</h3>
      <div class="stage-progress-bar">
        <template v-for="(stage, idx) in allStages" :key="stage.name">
          <div
            class="stage-node"
            :class="getStageClass(stage.name)"
          >
            <div class="stage-dot">
              <el-icon v-if="isStageCompleted(stage.name)"><Check /></el-icon>
              <el-icon v-else-if="getStageClass(stage.name) === 'running'"><Loading /></el-icon>
              <span v-else>{{ idx + 1 }}</span>
            </div>
            <span class="stage-label">{{ stage.label }}</span>
          </div>
          <div
            v-if="idx < allStages.length - 1"
            class="stage-connector"
            :class="{ completed: isStageCompleted(stage.name) }"
          />
        </template>
      </div>
    </div>

    <!-- Intervention Area (when paused) -->
    <div v-if="interventionPoint" class="intervention-area">
      <h4>需要人工确认</h4>
      <p>{{ interventionPoint.message }}</p>
      <div v-if="interventionPoint.options && interventionPoint.options.length > 0" style="margin-top: 10px;">
        <el-tag
          v-for="opt in interventionPoint.options"
          :key="opt"
          style="margin-right: 6px; margin-bottom: 4px; cursor: pointer;"
          @click="interventionInput = opt"
        >
          {{ opt }}
        </el-tag>
      </div>
      <el-input
        v-model="interventionInput"
        type="textarea"
        :rows="3"
        placeholder="输入你的回复..."
        style="margin-top: 10px;"
      />
      <div class="intervention-actions">
        <el-button type="primary" @click="submitIntervention">提交</el-button>
        <el-button @click="interventionInput = ''">清空</el-button>
      </div>
    </div>

    <!-- Stage Outputs -->
    <div class="stage-outputs">
      <h3>阶段输出</h3>
      <div v-for="stage in completedStages" :key="stage" class="stage-output-section">
        <div class="stage-output-header" @click="toggleSection(stage)">
          <h4>{{ stageLabelFromName(stage) }}</h4>
          <el-icon>
            <ArrowDown v-if="!collapsed[stage]" />
            <ArrowRight v-else />
          </el-icon>
        </div>
        <div v-show="!collapsed[stage]" class="stage-output-body">
          <div v-if="getStageOutput(stage)">
            <pre>{{ formatOutput(getStageOutput(stage)) }}</pre>
            <!-- Code Preview for file-bearing stages -->
            <CodePreview
              v-if="getStageOutput(stage)?.data?.files_modified"
              :files="getStageOutput(stage)!.data!.files_modified"
              :workspace-root="state.input"
            />
          </div>
          <div v-else class="empty-output">暂无输出</div>
        </div>
      </div>
      <el-empty
        v-if="completedStages.length === 0"
        description="暂无阶段输出"
        :image-size="60"
      />
    </div>

    <!-- Token Usage -->
    <div v-if="totalTokens > 0" class="token-usage">
      <div class="token-stat">
        <div class="token-stat-value">{{ totalTokens }}</div>
        <div class="token-stat-label">总 Token 数</div>
      </div>
      <div class="token-stat">
        <div class="token-stat-value">{{ completedStages.length }}/{{ state.active_stages?.length || 10 }}</div>
        <div class="token-stat-label">已完成阶段</div>
      </div>
      <div class="token-stat">
        <div class="token-stat-value">{{ state.fix_loop_count }}</div>
        <div class="token-stat-label">修复循环</div>
      </div>
    </div>

    <!-- Event Log -->
    <div class="event-log">
      <h3>事件日志</h3>
      <div class="event-log-list">
        <div
          v-for="(evt, idx) in pipelineEvents"
          :key="idx"
          class="event-log-item"
        >
          <el-tag :type="eventTypeTag(evt.type)" size="small">
            {{ eventTypeLabel(evt.type) }}
          </el-tag>
          <span v-if="evt.stage" style="color: var(--text-secondary, #9d9db5);">{{ stageLabelFromName(evt.stage) }}</span>
          <span style="margin-left: auto; color: var(--text-muted, #6b6b85); font-size: 12px;">
            {{ formatTime(evt.timestamp) }}
          </span>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch, onMounted } from 'vue'
import { usePipelineStore } from '@/stores/pipeline'
import CodePreview from '@/components/CodePreview.vue'
import {
  ArrowLeft, ArrowDown, ArrowRight, Check, Loading
} from '@element-plus/icons-vue'

const props = defineProps<{
  pipelineId: string
}>()

const store = usePipelineStore()
const collapsed = ref<Record<string, boolean>>({})

const allStages = [
  { name: 'clarify', label: '需求澄清' },
  { name: 'design', label: '产品设计' },
  { name: 'plan', label: '技术规划' },
  { name: 'locate', label: '文件定位' },
  { name: 'generate', label: '代码生成' },
  { name: 'develop', label: '代码写入' },
  { name: 'test', label: '自动测试' },
  { name: 'review', label: '代码审查' },
  { name: 'deploy', label: '部署' },
  { name: 'knowledge', label: '知识沉淀' }
]

const state = computed(() => store.pipelines[props.pipelineId])

const completedStages = computed(() => {
  if (!state.value?.stage_outputs) return []
  return Object.keys(state.value.stage_outputs).filter(
    k => state.value.stage_outputs[k] != null
  )
})

const totalTokens = computed(() => {
  let total = 0
  if (!state.value?.stage_outputs) return 0
  for (const output of Object.values(state.value.stage_outputs)) {
    if (output?.token_usage?.total_tokens) {
      total += output.token_usage.total_tokens
    }
  }
  return total
})

const interventionPoint = computed(() => {
  if (state.value?.status !== 'paused') return null
  const stage = state.value.current_stage
  if (!stage) return null
  return {
    stage_name: stage,
    message: `流水线在「${stageLabelFromName(stage)}」阶段暂停，请提供输入以继续。`,
    options: [] as string[],
    data: null as any
  }
})

const interventionInput = ref('')

const pipelineEvents = computed(() => {
  return store.events
    .filter(e => e.pipeline_id === props.pipelineId)
    .slice(-30)
})

function getStageClass(stageName: string): string {
  if (!state.value) return ''
  if (isStageCompleted(stageName)) return 'completed'
  if (state.value.current_stage === stageName) {
    if (state.value.status === 'paused') return 'paused'
    if (state.value.status === 'failed') return 'failed'
    if (state.value.status === 'running') return 'running'
  }
  return ''
}

function isStageCompleted(stageName: string): boolean {
  if (!state.value?.stage_outputs) return false
  return state.value.stage_outputs[stageName] != null
}

function getStageOutput(stageName: string) {
  return state.value?.stage_outputs?.[stageName] || null
}

function stageLabelFromName(name: string): string {
  const s = allStages.find(s => s.name === name)
  return s ? s.label : name
}

function formatOutput(output: any): string {
  if (!output) return ''
  if (typeof output === 'string') return output
  if (output.result) return output.result
  try {
    return JSON.stringify(output, null, 2)
  } catch {
    return String(output)
  }
}

function toggleSection(stage: string) {
  collapsed.value[stage] = !collapsed.value[stage]
}

function statusType(status: string): string {
  switch (status) {
    case 'running': return ''
    case 'completed': return 'success'
    case 'failed': return 'danger'
    case 'paused': return 'warning'
    case 'aborted': return 'info'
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
    pipeline_start: '启动',
    stage_start: '开始',
    stage_complete: '完成',
    stage_paused: '暂停',
    pipeline_complete: '完成',
    pipeline_failed: '失败'
  }
  return map[type] || type
}

function formatTime(ts: string | number): string {
  if (!ts) return ''
  const d = new Date(ts)
  return d.toLocaleTimeString('zh-CN')
}

async function submitIntervention() {
  if (!interventionInput.value.trim() || !state.value) return
  try {
    await store.injectInput(
      state.value.current_stage,
      interventionInput.value.trim()
    )
    interventionInput.value = ''
    await store.resumePipeline()
  } catch (err) {
    console.error('Failed to submit intervention:', err)
  }
}

async function resumePipeline() {
  try {
    await store.resumePipeline()
  } catch (err) {
    console.error('Failed to resume:', err)
  }
}

async function abortPipeline() {
  try {
    await store.deletePipeline(props.pipelineId)
  } catch (err) {
    console.error('Failed to abort:', err)
  }
}

onMounted(async () => {
  if (state.value) {
    await store.refreshPipeline(props.pipelineId)
  }
})

watch(() => props.pipelineId, async (newId) => {
  if (newId) {
    await store.refreshPipeline(newId)
  }
})
</script>

<style scoped>
.pipeline-panel {
  padding: 28px;
  max-width: 960px;
  margin: 0 auto;
}

.pipeline-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  margin-bottom: 28px;
}

.pipeline-header h2 {
  font-size: 20px;
  font-weight: 700;
  margin: 0;
  color: var(--text-primary, #e8e8f0);
}

.pipeline-status-text {
  display: flex;
  align-items: center;
  font-size: 13px;
  color: var(--text-muted, #6b6b85);
  margin-top: 4px;
}

.stage-progress h3,
.stage-outputs h3,
.event-log h3 {
  font-size: 15px;
  font-weight: 600;
  margin-bottom: 14px;
  color: var(--text-secondary, #9d9db5);
}

.stage-progress {
  margin-bottom: 28px;
}

.stage-progress-bar {
  display: flex;
  align-items: center;
  gap: 0;
  overflow-x: auto;
  padding: 12px 0;
}

.stage-node {
  display: flex;
  flex-direction: column;
  align-items: center;
  min-width: 76px;
  position: relative;
}

.stage-node .stage-dot {
  width: 36px;
  height: 36px;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 12px;
  font-weight: 600;
  color: #fff;
  background: var(--border-color, #2a2a42);
  transition: all 0.3s cubic-bezier(0.4, 0, 0.2, 1);
}

.stage-node.completed .stage-dot {
  background: var(--success, #00cec9);
  box-shadow: 0 0 12px rgba(0, 206, 201, 0.3);
}

.stage-node.running .stage-dot {
  background: var(--accent, #6c5ce7);
  animation: pulse 2s infinite;
}

.stage-node.paused .stage-dot {
  background: var(--warning, #fdcb6e);
  box-shadow: 0 0 12px rgba(253, 203, 110, 0.3);
}

.stage-node.failed .stage-dot {
  background: var(--danger, #ff7675);
  box-shadow: 0 0 12px rgba(255, 118, 117, 0.3);
}

.stage-node .stage-label {
  font-size: 11px;
  color: var(--text-muted, #6b6b85);
  margin-top: 8px;
  text-align: center;
  max-width: 76px;
}

.stage-connector {
  width: 20px;
  height: 2px;
  background: var(--border-color, #2a2a42);
  flex-shrink: 0;
  transition: background 0.3s;
}

.stage-connector.completed {
  background: var(--success, #00cec9);
}

@keyframes pulse {
  0% { box-shadow: 0 0 0 0 rgba(108, 92, 231, 0.4); }
  70% { box-shadow: 0 0 0 10px rgba(108, 92, 231, 0); }
  100% { box-shadow: 0 0 0 0 rgba(108, 92, 231, 0); }
}

.intervention-area {
  margin-bottom: 28px;
  padding: 20px;
  background: var(--warning-bg, rgba(253, 203, 110, 0.12));
  border: 1px solid rgba(253, 203, 110, 0.3);
  border-radius: 16px;
}

.intervention-area h4 {
  color: var(--warning, #fdcb6e);
  margin-bottom: 10px;
  font-weight: 600;
}

.intervention-area p {
  font-size: 14px;
  color: var(--text-secondary, #9d9db5);
  line-height: 1.5;
}

.intervention-actions {
  display: flex;
  gap: 8px;
  margin-top: 14px;
}

.stage-outputs {
  margin-bottom: 28px;
}

.stage-output-section {
  margin-bottom: 10px;
  border: 1px solid var(--border-subtle, #1f1f35);
  border-radius: 12px;
  overflow: hidden;
  background: var(--bg-card, #1c1c2e);
  transition: border-color 0.2s;
}

.stage-output-section:hover {
  border-color: var(--border-color, #2a2a42);
}

.stage-output-header {
  padding: 14px 18px;
  background: var(--bg-card, #1c1c2e);
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: space-between;
  user-select: none;
  transition: background 0.2s;
}

.stage-output-header:hover {
  background: var(--bg-card-hover, #23233a);
}

.stage-output-header h4 {
  font-size: 14px;
  font-weight: 600;
  color: var(--text-primary, #e8e8f0);
  margin: 0;
}

.stage-output-body {
  padding: 16px 18px;
  background: var(--bg-secondary, #161625);
  max-height: 400px;
  overflow-y: auto;
}

.stage-output-body pre {
  white-space: pre-wrap;
  word-break: break-word;
  font-size: 13px;
  line-height: 1.6;
  color: var(--text-secondary, #9d9db5);
  font-family: 'JetBrains Mono', 'Menlo', 'Monaco', monospace;
  margin: 0;
}

.empty-output {
  color: var(--text-muted, #6b6b85);
  font-size: 13px;
}

.token-usage {
  display: flex;
  gap: 28px;
  padding: 18px 22px;
  background: var(--bg-card, #1c1c2e);
  border: 1px solid var(--border-subtle, #1f1f35);
  border-radius: 16px;
  margin-bottom: 28px;
}

.token-stat {
  text-align: center;
}

.token-stat-value {
  font-size: 22px;
  font-weight: 700;
  color: var(--accent-light, #a29bfe);
}

.token-stat-label {
  font-size: 12px;
  color: var(--text-muted, #6b6b85);
  margin-top: 4px;
}

.event-log {
  margin-top: 28px;
}

.event-log-list {
  max-height: 300px;
  overflow-y: auto;
  border: 1px solid var(--border-subtle, #1f1f35);
  border-radius: 12px;
  background: var(--bg-card, #1c1c2e);
}

.event-log-item {
  padding: 10px 14px;
  border-bottom: 1px solid var(--border-subtle, #1f1f35);
  font-size: 13px;
  display: flex;
  align-items: center;
  gap: 8px;
}

.event-log-item:last-child {
  border-bottom: none;
}
</style>
