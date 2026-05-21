<template>
  <div class="pipeline-panel" v-if="state">
    <!-- Header -->
    <div class="pipeline-header">
      <div class="header-left">
        <el-button text @click="$router.push('/')">
          <el-icon><ArrowLeft /></el-icon>
        </el-button>
        <div>
          <h2>流水线 {{ state.id.slice(0, 8) }}</h2>
          <div class="pipeline-status-text">
            <el-tag :type="statusType(state.status)" size="small" effect="dark">
              {{ statusLabel(state.status) }}
            </el-tag>
            <span v-if="state.current_stage" class="current-stage-tag">
              {{ stageLabelFromName(state.current_stage) }}
            </span>
          </div>
        </div>
      </div>
      <div class="header-actions">
        <el-button v-if="state.status === 'paused'" type="warning" size="small" round @click="resumePipeline">
          继续执行
        </el-button>
        <el-button v-if="state.status === 'running'" type="danger" size="small" round @click="abortPipeline">
          终止
        </el-button>
      </div>
    </div>

    <!-- Stage Progress -->
    <div class="stage-progress">
      <div class="stage-progress-bar">
        <template v-for="(stage, idx) in allStages" :key="stage.name">
          <div class="stage-node" :class="getStageClass(stage.name)">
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

    <!-- Intervention Area -->
    <div v-if="interventionPoint" class="intervention-area">
      <div class="intervention-icon">!</div>
      <div class="intervention-content">
        <h4>需要您的确认</h4>
        <p>{{ interventionPoint.message }}</p>
      </div>
      <el-input
        v-model="interventionInput"
        type="textarea"
        :rows="3"
        placeholder="输入您的回复..."
      />
      <div class="intervention-actions">
        <el-button type="primary" round @click="submitIntervention">确认提交</el-button>
        <el-button round @click="interventionInput = ''">清空</el-button>
      </div>
    </div>

    <!-- PM-Friendly Stage Outputs -->
    <div class="stage-outputs">
      <!-- Clarify: Requirement Card -->
      <div v-if="clarifyOutput" class="pm-card clarify-card">
        <div class="pm-card-header">
          <span class="pm-card-icon">📋</span>
          <h3>需求分析</h3>
          <el-tag v-if="clarifyOutput.complexity" :type="complexityType(clarifyOutput.complexity)" size="small" effect="dark" round>
            {{ complexityLabel(clarifyOutput.complexity) }}
          </el-tag>
        </div>
        <div class="pm-card-body">
          <div v-if="clarifyOutput.user_story" class="story-block">
            <label>用户故事</label>
            <p>{{ clarifyOutput.user_story }}</p>
          </div>
          <div v-if="clarifyOutput.acceptance_criteria?.length" class="checklist-block">
            <label>验收标准</label>
            <ul class="checklist">
              <li v-for="(c, i) in clarifyOutput.acceptance_criteria" :key="i">
                <span class="check-icon">✓</span>
                {{ c }}
              </li>
            </ul>
          </div>
          <div v-if="clarifyOutput.affected_areas?.length" class="areas-block">
            <label>涉及模块</label>
            <div class="tag-list">
              <span v-for="a in clarifyOutput.affected_areas" :key="a" class="pm-tag">{{ a }}</span>
            </div>
          </div>
          <div v-if="clarifyOutput.questions?.length" class="questions-block">
            <label>待澄清问题</label>
            <ul class="question-list">
              <li v-for="(q, i) in clarifyOutput.questions" :key="i">{{ i + 1 }}. {{ q }}</li>
            </ul>
          </div>
        </div>
      </div>

      <!-- Design: Product Design Preview -->
      <div v-if="designOutput" class="pm-card design-card">
        <div class="pm-card-header">
          <span class="pm-card-icon">🎨</span>
          <h3>产品设计</h3>
        </div>
        <div class="pm-card-body">
          <p v-if="designOutput.description" class="design-desc">{{ designOutput.description }}</p>
          <div v-if="designOutput.ux_flow?.length" class="flow-block">
            <label>用户流程</label>
            <div class="flow-steps">
              <div v-for="(step, i) in designOutput.ux_flow" :key="i" class="flow-step">
                <div class="step-number">{{ i + 1 }}</div>
                <div class="step-content">{{ step }}</div>
              </div>
            </div>
          </div>
          <div v-if="designOutput.ui_components?.length" class="components-block">
            <label>页面组件</label>
            <div class="component-grid">
              <div v-for="(comp, i) in designOutput.ui_components" :key="i" class="component-item">
                <div class="comp-name">{{ comp.name }}</div>
                <div class="comp-desc">{{ comp.description }}</div>
              </div>
            </div>
          </div>
          <div v-if="designOutput.edge_cases?.length" class="edge-block">
            <label>边界场景</label>
            <div class="tag-list warning">
              <span v-for="e in designOutput.edge_cases" :key="e" class="pm-tag warn">{{ e }}</span>
            </div>
          </div>
        </div>
      </div>

      <!-- Plan: Task Board -->
      <div v-if="planOutput" class="pm-card plan-card">
        <div class="pm-card-header">
          <span class="pm-card-icon">📌</span>
          <h3>任务看板</h3>
          <span class="task-count">{{ planOutput.sub_tasks?.length || 0 }} 个子任务</span>
        </div>
        <div class="pm-card-body">
          <div v-if="planOutput.sub_tasks?.length" class="task-board">
            <div v-for="task in planOutput.sub_tasks" :key="task.id" class="task-item">
              <div class="task-header">
                <span class="task-id">#{{ task.id }}</span>
                <span class="task-title">{{ task.title }}</span>
                <el-tag :type="difficultyType(task.difficulty)" size="small" effect="dark" round>
                  {{ task.difficulty }}
                </el-tag>
              </div>
              <p v-if="task.description" class="task-desc">{{ task.description }}</p>
              <div v-if="task.file_paths?.length" class="task-files">
                <span v-for="f in task.file_paths" :key="f" class="file-tag">{{ f }}</span>
              </div>
            </div>
          </div>
          <div v-if="planOutput.api_endpoints?.length" class="api-block">
            <label>API 接口</label>
            <div class="api-list">
              <div v-for="(api, i) in planOutput.api_endpoints" :key="i" class="api-item">
                <span class="api-method" :class="api.method?.toLowerCase()">{{ api.method }}</span>
                <span class="api-path">{{ api.path }}</span>
                <span class="api-desc">{{ api.description }}</span>
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- Locate: File Map -->
      <div v-if="locateOutput" class="pm-card locate-card">
        <div class="pm-card-header">
          <span class="pm-card-icon">📁</span>
          <h3>文件定位</h3>
          <span class="task-count">{{ locateOutput.locations?.length || 0 }} 处变更</span>
        </div>
        <div class="pm-card-body">
          <div v-if="locateOutput.locations?.length" class="location-list">
            <div v-for="(loc, i) in locateOutput.locations" :key="i" class="location-item">
              <el-tag :type="loc.change_type === 'add' ? 'success' : 'warning'" size="small" effect="dark" round>
                {{ loc.change_type === 'add' ? '新增' : '修改' }}
              </el-tag>
              <span class="loc-path">{{ loc.file_path }}</span>
              <span class="loc-reason">{{ loc.reason }}</span>
            </div>
          </div>
        </div>
      </div>

      <!-- Generate + Develop: Progress Summary -->
      <div v-if="developOutput" class="pm-card develop-card">
        <div class="pm-card-header">
          <span class="pm-card-icon">⚙️</span>
          <h3>代码生成与写入</h3>
          <el-tag type="success" size="small" effect="dark" round>
            {{ developOutput.success_files?.length || 0 }} 个文件已写入
          </el-tag>
        </div>
        <div class="pm-card-body">
          <div v-if="developOutput.success_files?.length" class="file-list">
            <div v-for="f in developOutput.success_files" :key="f" class="file-item success">
              <span class="file-icon">✓</span>
              {{ f }}
            </div>
          </div>
          <div v-if="developOutput.failure_files?.length" class="file-list">
            <div v-for="f in developOutput.failure_files" :key="f" class="file-item failure">
              <span class="file-icon">✗</span>
              {{ f }}
            </div>
          </div>
        </div>
      </div>

      <!-- Test: Test Results -->
      <div v-if="testOutput" class="pm-card test-card">
        <div class="pm-card-header">
          <span class="pm-card-icon">🧪</span>
          <h3>测试结果</h3>
          <el-tag :type="testPassed ? 'success' : 'danger'" size="small" effect="dark" round>
            {{ testPassed ? '测试通过' : '测试未通过' }}
          </el-tag>
        </div>
        <div class="pm-card-body">
          <div class="test-stats">
            <div v-if="testOutput.total !== undefined" class="test-stat">
              <span class="test-num">{{ testOutput.total }}</span>
              <span class="test-label">总用例</span>
            </div>
            <div v-if="testOutput.passed !== undefined" class="test-stat pass">
              <span class="test-num">{{ testOutput.passed }}</span>
              <span class="test-label">通过</span>
            </div>
            <div v-if="testOutput.failed !== undefined" class="test-stat fail">
              <span class="test-num">{{ testOutput.failed }}</span>
              <span class="test-label">失败</span>
            </div>
            <div v-if="testOutput.coverage !== undefined" class="test-stat">
              <span class="test-num">{{ (testOutput.coverage * 100).toFixed(1) }}%</span>
              <span class="test-label">覆盖率</span>
            </div>
          </div>
          <div v-if="testOutput.fix_suggestions" class="fix-block">
            <label>修复建议</label>
            <p>{{ testOutput.fix_suggestions }}</p>
          </div>
        </div>
      </div>

      <!-- Review: Quality Score -->
      <div v-if="reviewOutput" class="pm-card review-card">
        <div class="pm-card-header">
          <span class="pm-card-icon">🔍</span>
          <h3>代码审查</h3>
          <el-tag :type="reviewOutput.approved ? 'success' : 'warning'" size="small" effect="dark" round>
            {{ reviewOutput.approved ? '已通过' : '需关注' }}
          </el-tag>
        </div>
        <div class="pm-card-body">
          <div class="score-ring" :class="scoreLevel">
            <svg viewBox="0 0 36 36">
              <path class="ring-bg" d="M18 2.0845 a 15.9155 15.9155 0 0 1 0 31.831 a 15.9155 15.9155 0 0 1 0 -31.831" />
              <path class="ring-fill" :stroke-dasharray="`${(reviewOutput.score || 0) * 100}, 100`" d="M18 2.0845 a 15.9155 15.9155 0 0 1 0 31.831 a 15.9155 15.9155 0 0 1 0 -31.831" />
            </svg>
            <div class="score-text">{{ Math.round((reviewOutput.score || 0) * 100) }}</div>
          </div>
          <p v-if="reviewOutput.summary" class="review-summary">{{ reviewOutput.summary }}</p>
          <div v-if="reviewOutput.issues?.length" class="issues-list">
            <div v-for="(issue, i) in reviewOutput.issues" :key="i" class="issue-item" :class="issue.severity">
              <span class="issue-badge">{{ issueSeverity(issue.severity) }}</span>
              <span class="issue-desc">{{ issue.description }}</span>
            </div>
          </div>
        </div>
      </div>

      <!-- Deploy: Deployment Status -->
      <div v-if="deployOutput" class="pm-card deploy-card">
        <div class="pm-card-header">
          <span class="pm-card-icon">🚀</span>
          <h3>部署状态</h3>
          <el-tag type="success" size="small" effect="dark" round>已就绪</el-tag>
        </div>
        <div class="pm-card-body">
          <div v-if="deployOutput.commit_message" class="commit-block">
            <label>提交信息</label>
            <div class="commit-msg">{{ deployOutput.commit_message }}</div>
          </div>
          <div v-if="deployOutput.staged_files?.length" class="deploy-files">
            <label>变更文件 ({{ deployOutput.staged_files.length }})</label>
            <div class="tag-list">
              <span v-for="f in deployOutput.staged_files" :key="f" class="pm-tag">{{ f }}</span>
            </div>
          </div>
          <div v-if="deployOutput.rollback_point" class="rollback-info">
            <span class="rollback-icon">↩</span>
            {{ deployOutput.rollback_point }}
          </div>
        </div>
      </div>

      <!-- Knowledge: Summary -->
      <div v-if="knowledgeOutput" class="pm-card knowledge-card">
        <div class="pm-card-header">
          <span class="pm-card-icon">💡</span>
          <h3>知识沉淀</h3>
        </div>
        <div class="pm-card-body">
          <p v-if="knowledgeOutput.knowledge_path" class="knowledge-path">已保存至 {{ knowledgeOutput.knowledge_path }}</p>
          <div v-if="knowledgeOutput.patterns" class="patterns-grid">
            <div v-if="knowledgeOutput.patterns.RequirementType" class="pattern-item">
              <label>需求类型</label>
              <span>{{ knowledgeOutput.patterns.RequirementType }}</span>
            </div>
            <div v-if="knowledgeOutput.patterns.Complexity" class="pattern-item">
              <label>复杂度</label>
              <span>{{ knowledgeOutput.patterns.Complexity }}</span>
            </div>
            <div v-if="knowledgeOutput.patterns.SolutionPattern" class="pattern-item">
              <label>解决方案</label>
              <span>{{ knowledgeOutput.patterns.SolutionPattern }}</span>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- Stats Bar -->
    <div v-if="totalTokens > 0" class="stats-bar">
      <div class="stat-item">
        <span class="stat-value">{{ totalTokens.toLocaleString() }}</span>
        <span class="stat-label">Token 消耗</span>
      </div>
      <div class="stat-item">
        <span class="stat-value">{{ completedStages.length }}/{{ state.active_stages?.length || 10 }}</span>
        <span class="stat-label">已完成阶段</span>
      </div>
      <div class="stat-item">
        <span class="stat-value">{{ elapsedTime }}</span>
        <span class="stat-label">已用时间</span>
      </div>
    </div>

    <!-- Event Log (collapsed by default) -->
    <div class="event-section">
      <div class="event-section-header" @click="showEvents = !showEvents">
        <h3>事件日志</h3>
        <el-icon>
          <ArrowDown v-if="showEvents" />
          <ArrowRight v-else />
        </el-icon>
      </div>
      <div v-show="showEvents" class="event-log-list">
        <div v-for="(evt, idx) in pipelineEvents" :key="idx" class="event-log-item">
          <el-tag :type="eventTypeTag(evt.type)" size="small">{{ eventTypeLabel(evt.type) }}</el-tag>
          <span v-if="evt.stage" class="event-stage-name">{{ stageLabelFromName(evt.stage) }}</span>
          <span class="event-time">{{ formatTime(evt.timestamp) }}</span>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch, onMounted } from 'vue'
import { usePipelineStore } from '@/stores/pipeline'
import {
  ArrowLeft, ArrowDown, ArrowRight, Check, Loading
} from '@element-plus/icons-vue'

const props = defineProps<{
  pipelineId: string
}>()

const store = usePipelineStore()
const showEvents = ref(false)

const allStages = [
  { name: 'clarify', label: '需求澄清' },
  { name: 'design', label: '产品设计' },
  { name: 'plan', label: '任务规划' },
  { name: 'locate', label: '文件定位' },
  { name: 'generate', label: '代码生成' },
  { name: 'develop', label: '代码写入' },
  { name: 'test', label: '自动测试' },
  { name: 'review', label: '质量审查' },
  { name: 'deploy', label: '部署上线' },
  { name: 'knowledge', label: '知识沉淀' }
]

const state = computed(() => store.pipelines[props.pipelineId])

const completedStages = computed(() => {
  if (!state.value?.stage_outputs) return []
  return Object.keys(state.value.stage_outputs).filter(
    k => state.value.stage_outputs[k] != null
  )
})

// Extract structured data from each stage
const stageData = (name: string) => {
  const output = state.value?.stage_outputs?.[name]
  if (!output) return null
  if (output.data) return output.data
  return null
}

const clarifyOutput = computed(() => stageData('clarify'))
const designOutput = computed(() => stageData('design'))
const planOutput = computed(() => stageData('plan'))
const locateOutput = computed(() => stageData('locate'))
const developOutput = computed(() => stageData('develop'))
const testOutput = computed(() => {
  const d = stageData('test')
  if (!d) return null
  // Also check stage_output.test_results
  const output = state.value?.stage_outputs?.['test']
  if (output?.test_results) {
    return { ...d, ...output.test_results }
  }
  return d
})
const reviewOutput = computed(() => stageData('review'))
const deployOutput = computed(() => stageData('deploy'))
const knowledgeOutput = computed(() => stageData('knowledge'))

const testPassed = computed(() => {
  const t = testOutput.value
  if (!t) return false
  if (t.failed !== undefined) return t.failed === 0
  return true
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

const elapsedTime = computed(() => {
  if (!state.value) return '-'
  const start = new Date(state.value.created_at).getTime()
  const end = state.value.completed_at
    ? new Date(state.value.completed_at).getTime()
    : Date.now()
  const diff = Math.floor((end - start) / 1000)
  if (diff < 60) return `${diff}秒`
  if (diff < 3600) return `${Math.floor(diff / 60)}分${diff % 60}秒`
  return `${Math.floor(diff / 3600)}时${Math.floor((diff % 3600) / 60)}分`
})

const scoreLevel = computed(() => {
  const s = reviewOutput.value?.score || 0
  if (s >= 0.8) return 'good'
  if (s >= 0.6) return 'ok'
  return 'bad'
})

const interventionPoint = computed(() => {
  if (state.value?.status !== 'paused') return null
  const stage = state.value.current_stage
  if (!stage) return null
  return {
    stage_name: stage,
    message: `流水线在「${stageLabelFromName(stage)}」阶段暂停，请确认后继续。`,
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

function stageLabelFromName(name: string): string {
  const s = allStages.find(s => s.name === name)
  return s ? s.label : name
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
    running: '运行中', completed: '已完成', failed: '失败',
    paused: '等待确认', aborted: '已终止', pending: '准备中'
  }
  return map[status] || status
}

function complexityLabel(c: string): string {
  const map: Record<string, string> = {
    trivial: '简单', simple: '较简单', normal: '中等', complex: '复杂'
  }
  return map[c] || c
}

function complexityType(c: string): string {
  switch (c) {
    case 'trivial': return 'success'
    case 'simple': return ''
    case 'normal': return 'warning'
    case 'complex': return 'danger'
    default: return 'info'
  }
}

function difficultyType(d: string): string {
  switch (d) {
    case 'easy': return 'success'
    case 'medium': return 'warning'
    case 'hard': return 'danger'
    default: return 'info'
  }
}

function issueSeverity(s: string): string {
  switch (s) {
    case 'critical': return '严重'
    case 'warning': return '警告'
    case 'info': return '建议'
    default: return s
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
    pipeline_start: '启动', stage_start: '开始', stage_complete: '完成',
    stage_paused: '暂停', pipeline_complete: '完成', pipeline_failed: '失败'
  }
  return map[type] || type
}

function formatTime(ts: string | number): string {
  if (!ts) return ''
  return new Date(ts).toLocaleTimeString('zh-CN')
}

async function submitIntervention() {
  if (!interventionInput.value.trim() || !state.value) return
  try {
    await store.injectInput(state.value.current_stage, interventionInput.value.trim())
    interventionInput.value = ''
    await store.resumePipeline()
  } catch (err) {
    console.error('Failed to submit intervention:', err)
  }
}

async function resumePipeline() {
  try { await store.resumePipeline() } catch (err) { console.error(err) }
}

async function abortPipeline() {
  try { await store.deletePipeline(props.pipelineId) } catch (err) { console.error(err) }
}

onMounted(async () => {
  if (state.value) await store.refreshPipeline(props.pipelineId)
})

watch(() => props.pipelineId, async (newId) => {
  if (newId) await store.refreshPipeline(newId)
})
</script>

<style scoped>
.pipeline-panel {
  padding: 28px 32px;
  max-width: 900px;
  margin: 0 auto;
}

/* Header */
.pipeline-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  margin-bottom: 28px;
}

.header-left {
  display: flex;
  align-items: center;
  gap: 12px;
}

.pipeline-header h2 {
  font-size: 20px;
  font-weight: 700;
  margin: 0;
  color: var(--text-primary);
}

.pipeline-status-text {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 6px;
}

.current-stage-tag {
  font-size: 13px;
  color: var(--text-muted);
}

/* Stage Progress */
.stage-progress {
  margin-bottom: 32px;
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
  background: var(--border-color);
  transition: all 0.3s cubic-bezier(0.4, 0, 0.2, 1);
}

.stage-node.completed .stage-dot {
  background: var(--success);
  box-shadow: 0 0 12px rgba(0, 206, 201, 0.3);
}

.stage-node.running .stage-dot {
  background: var(--accent);
  animation: pulse 2s infinite;
}

.stage-node.paused .stage-dot {
  background: var(--warning);
  box-shadow: 0 0 12px rgba(253, 203, 110, 0.3);
}

.stage-node.failed .stage-dot {
  background: var(--danger);
  box-shadow: 0 0 12px rgba(255, 118, 117, 0.3);
}

.stage-label {
  font-size: 11px;
  color: var(--text-muted);
  margin-top: 8px;
  text-align: center;
  max-width: 76px;
}

.stage-connector {
  width: 20px;
  height: 2px;
  background: var(--border-color);
  flex-shrink: 0;
  transition: background 0.3s;
}

.stage-connector.completed {
  background: var(--success);
}

@keyframes pulse {
  0% { box-shadow: 0 0 0 0 rgba(108, 92, 231, 0.4); }
  70% { box-shadow: 0 0 0 10px rgba(108, 92, 231, 0); }
  100% { box-shadow: 0 0 0 0 rgba(108, 92, 231, 0); }
}

/* Intervention */
.intervention-area {
  margin-bottom: 28px;
  padding: 24px;
  background: var(--warning-bg);
  border: 1px solid rgba(253, 203, 110, 0.3);
  border-radius: 16px;
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.intervention-icon {
  display: none;
}

.intervention-content h4 {
  color: var(--warning);
  font-weight: 600;
  margin-bottom: 6px;
}

.intervention-content p {
  color: var(--text-secondary);
  font-size: 14px;
  line-height: 1.5;
}

.intervention-actions {
  display: flex;
  gap: 8px;
}

/* ===== PM Cards ===== */
.stage-outputs {
  display: flex;
  flex-direction: column;
  gap: 20px;
  margin-bottom: 28px;
}

.pm-card {
  background: var(--bg-card);
  border: 1px solid var(--border-subtle);
  border-radius: 16px;
  overflow: hidden;
  transition: border-color 0.2s;
}

.pm-card:hover {
  border-color: var(--border-color);
}

.pm-card-header {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 18px 22px;
  border-bottom: 1px solid var(--border-subtle);
}

.pm-card-icon {
  font-size: 18px;
  flex-shrink: 0;
}

.pm-card-header h3 {
  font-size: 16px;
  font-weight: 600;
  color: var(--text-primary);
  margin: 0;
  flex: 1;
}

.task-count {
  font-size: 13px;
  color: var(--text-muted);
}

.pm-card-body {
  padding: 20px 22px;
}

.pm-card-body label {
  display: block;
  font-size: 12px;
  font-weight: 600;
  color: var(--text-muted);
  text-transform: uppercase;
  letter-spacing: 0.5px;
  margin-bottom: 10px;
}

/* Story */
.story-block {
  margin-bottom: 20px;
}

.story-block p {
  font-size: 15px;
  color: var(--text-primary);
  line-height: 1.6;
  background: var(--accent-bg);
  padding: 14px 18px;
  border-radius: 12px;
  border-left: 3px solid var(--accent);
}

/* Checklist */
.checklist-block {
  margin-bottom: 20px;
}

.checklist {
  list-style: none;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.checklist li {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  font-size: 14px;
  color: var(--text-secondary);
  line-height: 1.5;
}

.check-icon {
  color: var(--success);
  font-weight: 700;
  flex-shrink: 0;
  margin-top: 1px;
}

/* Tags */
.tag-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.pm-tag {
  display: inline-block;
  padding: 4px 12px;
  background: var(--bg-secondary);
  border: 1px solid var(--border-subtle);
  border-radius: 20px;
  font-size: 12px;
  color: var(--text-secondary);
}

.pm-tag.warn {
  background: var(--warning-bg);
  border-color: rgba(253, 203, 110, 0.3);
  color: var(--warning);
}

/* Questions */
.questions-block {
  margin-top: 16px;
}

.question-list {
  list-style: none;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.question-list li {
  font-size: 14px;
  color: var(--text-secondary);
  line-height: 1.5;
  padding-left: 4px;
}

/* Flow Steps */
.design-desc {
  font-size: 14px;
  color: var(--text-secondary);
  line-height: 1.6;
  margin-bottom: 20px;
}

.flow-block {
  margin-bottom: 20px;
}

.flow-steps {
  display: flex;
  flex-direction: column;
  gap: 0;
  position: relative;
}

.flow-step {
  display: flex;
  align-items: flex-start;
  gap: 14px;
  padding: 10px 0;
}

.step-number {
  width: 28px;
  height: 28px;
  border-radius: 50%;
  background: var(--accent-bg);
  color: var(--accent-light);
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 13px;
  font-weight: 600;
  flex-shrink: 0;
}

.step-content {
  font-size: 14px;
  color: var(--text-secondary);
  line-height: 1.5;
  padding-top: 3px;
}

/* Components Grid */
.components-block {
  margin-bottom: 20px;
}

.component-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
  gap: 10px;
}

.component-item {
  padding: 14px 16px;
  background: var(--bg-secondary);
  border-radius: 12px;
  border: 1px solid var(--border-subtle);
}

.comp-name {
  font-size: 14px;
  font-weight: 600;
  color: var(--text-primary);
  margin-bottom: 4px;
}

.comp-desc {
  font-size: 12px;
  color: var(--text-muted);
  line-height: 1.4;
}

/* Task Board */
.task-board {
  display: flex;
  flex-direction: column;
  gap: 10px;
  margin-bottom: 20px;
}

.task-item {
  padding: 16px;
  background: var(--bg-secondary);
  border-radius: 12px;
  border: 1px solid var(--border-subtle);
}

.task-header {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 6px;
}

.task-id {
  font-size: 12px;
  font-weight: 700;
  color: var(--accent-light);
}

.task-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--text-primary);
  flex: 1;
}

.task-desc {
  font-size: 13px;
  color: var(--text-muted);
  margin-bottom: 8px;
  line-height: 1.4;
}

.task-files {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.file-tag {
  font-size: 11px;
  padding: 2px 8px;
  background: var(--bg-card);
  border-radius: 6px;
  color: var(--text-muted);
  font-family: 'JetBrains Mono', monospace;
}

/* API List */
.api-block label {
  margin-top: 16px;
}

.api-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.api-item {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 14px;
  background: var(--bg-secondary);
  border-radius: 10px;
}

.api-method {
  font-size: 11px;
  font-weight: 700;
  padding: 3px 8px;
  border-radius: 6px;
  text-transform: uppercase;
}

.api-method.get { background: var(--success-bg); color: var(--success); }
.api-method.post { background: var(--accent-bg); color: var(--accent-light); }
.api-method.put { background: var(--warning-bg); color: var(--warning); }
.api-method.delete { background: var(--danger-bg); color: var(--danger); }
.api-method.patch { background: var(--warning-bg); color: var(--warning); }

.api-path {
  font-size: 13px;
  font-family: 'JetBrains Mono', monospace;
  color: var(--text-primary);
}

.api-desc {
  font-size: 12px;
  color: var(--text-muted);
  margin-left: auto;
}

/* Location List */
.location-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.location-item {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 14px;
  background: var(--bg-secondary);
  border-radius: 10px;
}

.loc-path {
  font-size: 13px;
  font-family: 'JetBrains Mono', monospace;
  color: var(--text-primary);
}

.loc-reason {
  font-size: 12px;
  color: var(--text-muted);
  margin-left: auto;
}

/* File List */
.file-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.file-item {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 14px;
  border-radius: 8px;
  font-size: 13px;
  font-family: 'JetBrains Mono', monospace;
}

.file-item.success {
  background: var(--success-bg);
  color: var(--success);
}

.file-item.failure {
  background: var(--danger-bg);
  color: var(--danger);
}

.file-icon {
  font-weight: 700;
}

/* Test Stats */
.test-stats {
  display: flex;
  gap: 20px;
  margin-bottom: 16px;
}

.test-stat {
  display: flex;
  flex-direction: column;
  align-items: center;
  padding: 14px 20px;
  background: var(--bg-secondary);
  border-radius: 12px;
  min-width: 80px;
}

.test-stat.pass .test-num { color: var(--success); }
.test-stat.fail .test-num { color: var(--danger); }

.test-num {
  font-size: 24px;
  font-weight: 700;
  color: var(--text-primary);
}

.test-label {
  font-size: 12px;
  color: var(--text-muted);
  margin-top: 2px;
}

.fix-block {
  margin-top: 16px;
}

.fix-block p {
  font-size: 13px;
  color: var(--text-secondary);
  line-height: 1.5;
  background: var(--warning-bg);
  padding: 12px 16px;
  border-radius: 10px;
}

/* Review Score Ring */
.score-ring {
  width: 80px;
  height: 80px;
  position: relative;
  margin-bottom: 16px;
}

.score-ring svg {
  width: 100%;
  height: 100%;
  transform: rotate(-90deg);
}

.ring-bg {
  fill: none;
  stroke: var(--border-color);
  stroke-width: 3;
}

.ring-fill {
  fill: none;
  stroke: var(--accent);
  stroke-width: 3;
  stroke-linecap: round;
  transition: stroke-dasharray 0.6s ease;
}

.score-ring.good .ring-fill { stroke: var(--success); }
.score-ring.ok .ring-fill { stroke: var(--warning); }
.score-ring.bad .ring-fill { stroke: var(--danger); }

.score-text {
  position: absolute;
  top: 50%;
  left: 50%;
  transform: translate(-50%, -50%);
  font-size: 20px;
  font-weight: 700;
  color: var(--text-primary);
}

.review-summary {
  font-size: 14px;
  color: var(--text-secondary);
  line-height: 1.5;
  margin-bottom: 16px;
}

/* Issues */
.issues-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.issue-item {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 14px;
  border-radius: 10px;
  background: var(--bg-secondary);
}

.issue-item.critical { border-left: 3px solid var(--danger); }
.issue-item.warning { border-left: 3px solid var(--warning); }
.issue-item.info { border-left: 3px solid var(--accent); }

.issue-badge {
  font-size: 11px;
  font-weight: 600;
  padding: 2px 8px;
  border-radius: 6px;
  background: var(--bg-card);
  color: var(--text-muted);
  flex-shrink: 0;
}

.issue-desc {
  font-size: 13px;
  color: var(--text-secondary);
}

/* Deploy */
.commit-block {
  margin-bottom: 16px;
}

.commit-msg {
  font-size: 13px;
  color: var(--text-secondary);
  background: var(--bg-secondary);
  padding: 12px 16px;
  border-radius: 10px;
  white-space: pre-wrap;
  line-height: 1.5;
}

.deploy-files {
  margin-bottom: 12px;
}

.rollback-info {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--text-muted);
}

.rollback-icon {
  color: var(--accent-light);
}

/* Knowledge */
.knowledge-path {
  font-size: 13px;
  color: var(--text-muted);
  margin-bottom: 14px;
}

.patterns-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(160px, 1fr));
  gap: 10px;
}

.pattern-item {
  padding: 12px;
  background: var(--bg-secondary);
  border-radius: 10px;
}

.pattern-item label {
  margin-bottom: 4px;
}

.pattern-item span {
  font-size: 14px;
  color: var(--text-primary);
  font-weight: 600;
}

/* Stats Bar */
.stats-bar {
  display: flex;
  gap: 24px;
  padding: 18px 24px;
  background: var(--bg-card);
  border: 1px solid var(--border-subtle);
  border-radius: 16px;
  margin-bottom: 28px;
}

.stat-item {
  display: flex;
  flex-direction: column;
  align-items: center;
}

.stat-value {
  font-size: 20px;
  font-weight: 700;
  color: var(--accent-light);
}

.stat-label {
  font-size: 12px;
  color: var(--text-muted);
  margin-top: 2px;
}

/* Event Section */
.event-section {
  margin-top: 8px;
}

.event-section-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 0;
  cursor: pointer;
  color: var(--text-muted);
}

.event-section-header h3 {
  font-size: 14px;
  font-weight: 600;
  margin: 0;
}

.event-log-list {
  max-height: 200px;
  overflow-y: auto;
  border: 1px solid var(--border-subtle);
  border-radius: 12px;
  background: var(--bg-card);
}

.event-log-item {
  padding: 8px 14px;
  border-bottom: 1px solid var(--border-subtle);
  font-size: 13px;
  display: flex;
  align-items: center;
  gap: 8px;
}

.event-log-item:last-child {
  border-bottom: none;
}

.event-stage-name {
  color: var(--text-secondary);
}

.event-time {
  margin-left: auto;
  color: var(--text-muted);
  font-size: 12px;
}
</style>
