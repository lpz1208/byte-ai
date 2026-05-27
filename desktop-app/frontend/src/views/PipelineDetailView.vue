<template>
  <div class="chat-area pipeline-layout" v-if="state">
    <!-- Progress Bar (clickable tabs) + workspace button -->
    <div class="progress-bar">
      <div class="steps-row">
        <template v-for="(s, idx) in allStages" :key="s.name">
          <div
            class="step"
            :class="[getStepClass(s.name), { selected: activeTab === s.name }]"
            @click="selectTab(s.name)"
          >
            <span class="step-text">{{ s.label }}</span>
          </div>
          <div v-if="idx < allStages.length - 1" class="step-arrow">
            <svg width="8" height="12" viewBox="0 0 8 12" fill="none">
              <path d="M1 1L6 6L1 11" stroke="#ccc" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
            </svg>
          </div>
        </template>
      </div>
      <button class="open-ws-btn" @click="openWorkspace" title="打开工作区">
        <svg width="16" height="16" viewBox="0 0 16 16" fill="none"><path d="M2 4h4l2 2h6v7H2V4z" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"/></svg>
        <span>打开工作区</span>
      </button>
    </div>

    <!-- Content area: shows ONLY the active tab -->
    <div ref="messagesEl" class="messages-container">
      <!-- Status banner (non-blocking, shown at top) -->
      <div v-if="state.status === 'paused'" class="status-banner paused-banner">
        <span class="banner-icon">⏸</span>
        <span>流水线在「{{ stageLabel(state.current_stage) }}」阶段暂停，等待您的指示。</span>
      </div>
      <div v-if="state.status === 'failed'" class="status-banner failed-banner">
        <span class="banner-icon">✗</span>
        <span>在「{{ stageLabel(state.current_stage) }}」阶段发生错误。{{ state.error || '' }}</span>
      </div>
      <div v-if="state.status === 'completed' && activeTab === allStages[allStages.length - 1]?.name" class="status-banner completed-banner">
        <span class="banner-icon">✓</span>
        <span>全部阶段已完成，代码已部署。</span>
      </div>

      <!-- Tab content: active tab's stage output -->
      <div class="tab-content-area">
        <!-- Case 1: tab has completed output → show rendered result -->
        <template v-if="activeTabOutput">
          <div class="message assistant">
            <div class="message-inner">
              <div class="message-bubble rendered-output" v-html="renderStage(activeTab, activeTabOutput)"></div>
            </div>
          </div>
        </template>

        <!-- Case 2: running stage with readable streaming text (non-JSON stages) -->
        <template v-else-if="isRunningTab && currentStreamingText && canShowStreaming">
          <div class="message assistant">
            <div class="message-inner">
              <div class="message-bubble streaming-output">
                <div class="streamed-md" v-html="renderedStreamingText"></div>
                <span class="stream-cursor">|</span>
              </div>
            </div>
          </div>
        </template>

        <!-- Case 3: running stage — show progress label (no raw JSON) -->
        <template v-else-if="isRunningTab">
          <div class="message assistant">
            <div class="message-inner">
              <div class="stage-running-placeholder">
                <div class="typing-indicator">
                  <span class="dot"></span>
                  <span class="dot"></span>
                  <span class="dot"></span>
                </div>
                <p class="running-label">{{ runningLabel }}</p>
              </div>
            </div>
          </div>
        </template>

        <!-- Case 4: tab has no output (not started / pending) -->
        <template v-else>
          <div class="empty-tab">
            <div class="empty-tab-icon">{{ stageIcon(activeTab || '') }}</div>
            <p class="empty-tab-title">{{ stageLabel(activeTab || '') }}</p>
            <p class="empty-tab-hint">
              {{ activeTab && isBeforeCurrentStage(activeTab) ? '该阶段已完成但无输出记录' : '等待前序阶段完成后自动执行' }}
            </p>
          </div>
        </template>
      </div>
    </div>

    <!-- Action bar -->
    <div class="action-bar-wrap">
      <!-- Paused: show approve + clarify -->
      <div v-if="state.status === 'paused'" class="action-bar">
        <div class="action-bar-inner">
          <textarea
            v-model="actionInput"
            rows="1"
            :placeholder="actionPlaceholder"
            @input="autoResize($event)"
            @keydown.enter.exact.prevent="handleActionSubmit"
          ></textarea>
          <div class="action-buttons">
            <button class="action-btn approve" @click="approveAndContinue">
              <svg width="16" height="16" viewBox="0 0 16 16" fill="none"><path d="M3 8.5L6.5 12L13 4" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>
              {{ approveLabel }}
            </button>
            <button class="action-btn submit" :disabled="!actionInput.trim()" @click="handleActionSubmit">
              <svg width="14" height="14" viewBox="0 0 14 14" fill="none"><path d="M7 1v12M1 7h12" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>
              补充说明
            </button>
          </div>
        </div>
      </div>

      <!-- Running: compact status -->
      <div v-else-if="state.status === 'running'" class="action-bar compact">
        <div class="action-bar-inner">
          <div class="running-status">
            <span class="running-dot"></span>
            <span>正在执行「{{ stageLabel(state.current_stage) }}」阶段...</span>
          </div>
        </div>
      </div>

      <!-- Completed / Failed -->
      <div v-else-if="state.status === 'completed' || state.status === 'failed'" class="action-bar">
        <div class="action-bar-inner">
          <div class="action-buttons" style="width:100%;justify-content:center">
            <button class="action-btn approve" @click="startNewChat">
              <svg width="14" height="14" viewBox="0 0 14 14" fill="none"><path d="M7 1v12M1 7h12" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>
              开始新对话
            </button>
          </div>
        </div>
      </div>

      <!-- Default -->
      <div v-else class="action-bar">
        <div class="action-bar-inner">
          <textarea
            v-model="inputText"
            rows="1"
            placeholder="继续对话..."
            @input="autoResize($event)"
            @keydown.enter.exact.prevent="sendFollowUp"
          ></textarea>
          <button class="action-btn submit icon-only" :disabled="!inputText.trim()" @click="sendFollowUp">
            <svg width="16" height="16" viewBox="0 0 16 16" fill="none"><path d="M1 8h14M9 2l6 6-6 6" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>
          </button>
        </div>
      </div>
    </div>
  </div>
  <div v-else class="chat-area" style="display: flex; align-items: center; justify-content: center; color: #ccc;">
    对话不存在
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch, nextTick, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { usePipelineStore } from '@/stores/pipeline'
import { useWorkspaceStore } from '@/stores/workspace'
import MarkdownIt from 'markdown-it'

const md = new MarkdownIt({ html: false, linkify: true, breaks: true })

const stageLabels: Record<string, string> = {
  clarify: '需求澄清', design: '产品设计', plan: '任务规划',
  locate: '文件定位', generate: '代码生成', develop: '代码写入',
  test: '自动测试', review: '质量审查', deploy: '部署上线', knowledge: '知识沉淀'
}

const stageIcons: Record<string, string> = {
  clarify: '📋', design: '🎨', plan: '📌', locate: '📁',
  generate: '⚙️', develop: '⚙️', test: '🧪', review: '🔍',
  deploy: '🚀', knowledge: '💡'
}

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

function getStepClass(name: string): string {
  if (!state.value) return ''
  const completed = state.value.stage_outputs?.[name] != null
  if (completed) return 'done'
  if (state.value.current_stage === name) {
    if (state.value.status === 'failed') return 'fail'
    return 'active'
  }
  return 'pending'
}

const route = useRoute()
const router = useRouter()
const store = usePipelineStore()
const wsStore = useWorkspaceStore()

const pipelineId = computed(() => route.params.id as string)
const state = computed(() => store.pipelines[pipelineId.value])
const messagesEl = ref<HTMLElement | null>(null)
const actionInput = ref('')
const inputText = ref('')
const activeTab = ref<string | null>(null)

// The output data for the currently selected tab
const activeTabOutput = computed(() => {
  const tab = activeTab.value
  if (!tab) return null
  return state.value?.stage_outputs?.[tab] || null
})

// Is the active tab the currently running stage?
const isRunningTab = computed(() => {
  return activeTab.value === state.value?.current_stage && state.value?.status === 'running'
})

const currentStreamingText = computed(() => {
  if (!state.value?.current_stage) return ''
  const key = pipelineId.value + ':' + state.value.current_stage
  return store.streamingText[key] || ''
})

// Render streaming text through markdown
const renderedStreamingText = computed(() => {
  const text = currentStreamingText.value
  if (!text) return ''
  return md.render(text)
})

// Stages that return structured JSON — don't show raw streaming text
const structuredStages = new Set(['clarify', 'design', 'plan', 'locate', 'review', 'deploy', 'knowledge'])

const canShowStreaming = computed(() => {
  return !structuredStages.has(activeTab.value || '')
})

// Human-readable progress label for the running stage
const runningLabel = computed(() => {
  const stage = state.value?.current_stage
  const labels: Record<string, string> = {
    coordinate: '协调工作空间...',
    clarify: '正在分析需求...',
    design: '正在设计产品方案...',
    plan: '正在规划任务...',
    locate: '正在定位文件...',
    generate: '正在生成代码...',
    develop: '正在写入代码...',
    test: '正在运行测试...',
    review: '正在进行质量审查...',
    deploy: '正在部署...',
    knowledge: '正在沉淀知识...',
  }
  return labels[stage || ''] || '处理中...'
})

function isBeforeCurrentStage(name: string): boolean {
  if (!state.value?.current_stage) return false
  const currentIdx = allStages.findIndex(s => s.name === state.value!.current_stage)
  const thisIdx = allStages.findIndex(s => s.name === name)
  return thisIdx < currentIdx
}

function startNewChat() {
  // Preserve workspace context so the new pipeline appears in the same workspace
  if (state.value?.workspace_id) {
    wsStore.selectWorkspace(state.value.workspace_id)
  }
  router.push('/')
}

// Watchers
watch(() => state.value?.stage_outputs, (outputs) => {
  if (!outputs) return
  const currentStage = state.value?.current_stage
  if (currentStage && outputs[currentStage]) {
    activeTab.value = currentStage
  }
}, { deep: true })

function selectTab(name: string) {
  activeTab.value = name
}

watch(() => state.value?.current_stage, (stage) => {
  if (!stage) return
  activeTab.value = stage
})

watch(pipelineId, () => {
  if (state.value?.current_stage) {
    activeTab.value = state.value.current_stage
  }
}, { immediate: true })

async function openWorkspace() {
  console.log('Open workspace:', pipelineId.value)
}

// ---- Stage rendering ----

function stageLabel(name: string): string {
  return stageLabels[name] || name
}

function stageIcon(name: string): string {
  return stageIcons[name] || '📄'
}

/**
 * Main render dispatcher.
 * Always renders something useful - structured data if available,
 * otherwise falls back to markdown-rendered `result` text.
 */
function renderStage(stageName: string | null, output: any): string {
  if (!stageName || !output) return '<p style="color:#999">无输出</p>'

  const d = output.data || {}
  const result = output.result || ''

  switch (stageName) {
    case 'clarify': return renderClarify(d, result)
    case 'coordinate': return renderCoordinate(d, result)
    case 'design': return renderDesign(d, result)
    case 'plan': return renderPlan(d, result)
    case 'locate': return renderLocate(d, result)
    case 'generate':
    case 'develop': return renderDevelop(stageName, d, result)
    case 'test': return renderTest(d, output.test_results, result)
    case 'review': return renderReview(d, result)
    case 'deploy': return renderDeploy(d, result)
    case 'knowledge': return renderKnowledge(d, result)
    default: return renderFallback(stageName, result)
  }
}

function renderFallback(stageName: string, result: string): string {
  const label = stageLabel(stageName)
  if (result) {
    return `<div class="stage-card"><div class="stage-card-header">${label}</div><div class="stage-card-body"><div class="md-body">${md.render(result)}</div></div></div>`
  }
  return `<div class="stage-card"><div class="stage-card-header">${label}</div><div class="stage-card-body"><p style="color:#999">该阶段无详细输出</p></div></div>`
}

/**
 * Check if structured data has any meaningful content.
 * Returns true if at least one expected field exists.
 */
function hasStructuredData(d: any, keys: string[]): boolean {
  return keys.some(k => {
    const v = d[k]
    if (v == null) return false
    if (Array.isArray(v)) return v.length > 0
    if (typeof v === 'object') return Object.keys(v).length > 0
    return true
  })
}

function renderClarify(d: any, result: string): string {
  const expectedKeys = ['user_story', 'complexity', 'acceptance_criteria', 'questions', 'affected_areas']
  if (!hasStructuredData(d, expectedKeys)) {
    return renderFallback('clarify', result)
  }

  let html = '<div class="stage-card"><div class="stage-card-header">📋 需求分析</div><div class="stage-card-body">'
  if (d.user_story) {
    html += `<div class="md-body">${md.render(d.user_story)}</div>`
  }
  if (d.complexity) {
    const cls: Record<string, string> = { trivial: 'green', simple: 'green', normal: 'yellow', complex: 'red' }
    const c = cls[d.complexity as string] || ''
    html += `<p>复杂度: <span class="tag ${c}">${complexityText(d.complexity)}</span></p>`
  }
  if (d.acceptance_criteria?.length) {
    html += '<p style="margin-top:12px;font-weight:600">验收标准:</p><ul class="checklist">'
    for (const c of d.acceptance_criteria) html += `<li>${c}</li>`
    html += '</ul>'
  }
  if (d.questions?.length) {
    html += '<p style="margin-top:12px;font-weight:600">待确认问题:</p><ol style="padding-left:20px">'
    for (const q of d.questions) html += `<li style="margin-bottom:4px">${q}</li>`
    html += '</ol>'
  }
  html += '</div></div>'
  return html
}

function renderCoordinate(d: any, result: string): string {
  if (!hasStructuredData(d, ['has_conflict', 'conflicts', 'coordination_notes'])) {
    return renderFallback('coordinate', result)
  }
  let html = '<div class="stage-card"><div class="stage-card-header">🤝 工作空间协调</div><div class="stage-card-body">'
  if (d.has_conflict) {
    html += '<p style="margin-bottom:12px"><span class="tag red">检测到冲突</span></p>'
    if (d.conflicts?.length) {
      html += '<p style="font-weight:600">冲突详情:</p><ul style="padding-left:20px;margin:8px 0">'
      for (const c of d.conflicts) html += `<li style="margin-bottom:4px">${c}</li>`
      html += '</ul>'
    }
    if (d.coordination_notes) {
      html += `<p style="margin-top:8px;color:#a16207"><strong>协调建议:</strong> ${d.coordination_notes}</p>`
    }
  } else {
    html += '<p><span class="tag green">无冲突</span></p>'
    html += '<p style="margin-top:8px;color:#666">当前工作空间内无其他正在进行的任务与此任务冲突，可以独立执行。</p>'
  }
  html += '</div></div>'
  return html
}

function renderDesign(d: any, result: string): string {
  if (!hasStructuredData(d, ['description', 'ux_flow', 'ui_components', 'edge_cases'])) {
    return renderFallback('design', result)
  }
  let html = '<div class="stage-card"><div class="stage-card-header">🎨 产品设计</div><div class="stage-card-body">'
  if (d.description) html += `<p style="margin-bottom:12px">${d.description}</p>`
  if (d.ux_flow?.length) {
    html += '<p style="font-weight:600">用户流程:</p><ol style="padding-left:20px;margin:8px 0">'
    for (const s of d.ux_flow) html += `<li style="margin-bottom:4px">${s}</li>`
    html += '</ol>'
  }
  if (d.ui_components?.length) {
    html += '<p style="font-weight:600;margin-top:8px">页面组件:</p>'
    for (const c of d.ui_components) {
      html += `<p style="margin:4px 0"><strong>${c.name}</strong>: ${c.description}</p>`
    }
  }
  if (d.edge_cases?.length) {
    html += '<p style="font-weight:600;margin-top:8px">边界场景:</p><div>'
    for (const e of d.edge_cases) html += `<span class="tag yellow">${e}</span> `
    html += '</div>'
  }
  html += '</div></div>'
  return html
}

function renderPlan(d: any, result: string): string {
  if (!hasStructuredData(d, ['sub_tasks', 'api_endpoints'])) {
    return renderFallback('plan', result)
  }
  let html = '<div class="stage-card"><div class="stage-card-header">📌 任务规划</div><div class="stage-card-body">'
  if (d.sub_tasks?.length) {
    html += `<p style="margin-bottom:8px">共 ${d.sub_tasks.length} 个子任务:</p>`
    for (const t of d.sub_tasks) {
      const cls: Record<string, string> = { easy: 'green', medium: 'yellow', hard: 'red' }
      const dc = cls[t.difficulty as string] || ''
      html += `<p style="margin:6px 0"><strong>#${t.id}</strong> ${t.title} <span class="tag ${dc}">${t.difficulty}</span></p>`
      if (t.description) html += `<p style="color:#888;font-size:13px">${t.description}</p>`
    }
  }
  if (d.api_endpoints?.length) {
    html += '<p style="font-weight:600;margin-top:12px">API 接口:</p>'
    for (const a of d.api_endpoints) {
      const m = (a.method || 'GET').toLowerCase()
      const mcls: Record<string, string> = { get: 'green', post: 'blue', put: 'yellow', delete: 'red', patch: 'yellow' }
      const mc = mcls[m] || ''
      html += `<p style="margin:4px 0"><span class="tag ${mc}" style="text-transform:uppercase">${a.method}</span> <code>${a.path}</code> ${a.description || ''}</p>`
    }
  }
  html += '</div></div>'
  return html
}

function renderLocate(d: any, result: string): string {
  if (!hasStructuredData(d, ['locations', 'files_modified'])) {
    return renderFallback('locate', result)
  }
  let html = '<div class="stage-card"><div class="stage-card-header">📁 文件定位</div><div class="stage-card-body">'
  if (d.locations?.length) {
    for (const l of d.locations) {
      const cls = l.change_type === 'add' ? 'green' : 'yellow'
      const label = l.change_type === 'add' ? '新增' : '修改'
      html += `<p style="margin:4px 0"><span class="tag ${cls}">${label}</span> <code>${l.file_path}</code></p>`
      if (l.reason) html += `<p style="color:#888;font-size:13px">${l.reason}</p>`
    }
  }
  html += '</div></div>'
  return html
}

function renderDevelop(name: string, d: any, result: string): string {
  const label = name === 'generate' ? '代码生成' : '代码写入'
  if (!hasStructuredData(d, ['frontend_files', 'backend_files', 'generated_files', 'success_files', 'failure_files'])) {
    return renderFallback(name, result)
  }
  let html = `<div class="stage-card"><div class="stage-card-header">⚙️ ${label}</div><div class="stage-card-body">`

  if (name === 'generate' && (d.frontend_files != null || d.backend_files != null)) {
    const fe = d.frontend_files || 0
    const be = d.backend_files || 0
    html += '<div style="display:flex;gap:16px;align-items:center">'
    if (fe > 0) {
      html += `<div style="text-align:center"><div style="font-size:24px;font-weight:700;color:#10a37f">${fe}</div><div style="font-size:12px;color:#888">前端文件</div></div>`
    }
    if (be > 0) {
      html += `<div style="text-align:center"><div style="font-size:24px;font-weight:700;color:#6366f1">${be}</div><div style="font-size:12px;color:#888">后端文件</div></div>`
    }
    html += '</div>'
    if (d.frontend_error) html += `<p style="margin-top:8px;color:#ef4444;font-size:13px">前端生成: ${d.frontend_error}</p>`
    if (d.backend_error) html += `<p style="margin-top:4px;color:#ef4444;font-size:13px">后端生成: ${d.backend_error}</p>`
  } else if (name === 'generate') {
    const genFiles = d.generated_files || {}
    const count = Object.keys(genFiles).length
    html += `<p><span class="tag green">${count} 个文件已生成</span></p>`
  } else {
    const successCount = d.success_files?.length || 0
    const failCount = d.failure_files?.length || 0
    html += `<p><span class="tag green">${successCount} 个文件已写入</span></p>`
    if (failCount > 0) html += `<p style="margin-top:4px"><span class="tag red">${failCount} 个文件写入失败</span></p>`
  }

  html += '</div></div>'
  return html
}

function renderTest(d: any, testResults: any, result: string): string {
  const tr = testResults || {}
  const hasData = hasStructuredData(d, ['test_total', 'test_passed', 'test_failed']) || tr.total !== undefined
  if (!hasData && !result) {
    return renderFallback('test', result)
  }
  const passed = (tr.failed ?? d.test_failed ?? 1) === 0
  let html = '<div class="stage-card"><div class="stage-card-header">🧪 自动测试</div><div class="stage-card-body">'
  html += `<p><span class="tag ${passed ? 'green' : 'red'}">${passed ? '全部通过' : '存在失败'}</span></p>`
  if (tr.total !== undefined) {
    html += `<p style="margin-top:8px">总用例: ${tr.total}　通过: ${tr.passed ?? '-'}　失败: ${tr.failed ?? '-'}　覆盖率: ${tr.coverage ? (tr.coverage * 100).toFixed(1) + '%' : '-'}</p>`
  }
  if (d.fix_suggestions) {
    html += `<p style="margin-top:8px;color:#a16207">${d.fix_suggestions}</p>`
  }
  html += '</div></div>'
  return html
}

function renderReview(d: any, result: string): string {
  if (!hasStructuredData(d, ['score', 'approved', 'summary', 'issues'])) {
    return renderFallback('review', result)
  }
  const score = Math.round((d.score || 0) * 100)
  const passed = d.approved
  let html = '<div class="stage-card"><div class="stage-card-header">🔍 质量审查</div><div class="stage-card-body">'
  html += `<p style="font-size:20px;font-weight:700;${passed ? 'color:#10a37f' : 'color:#a16207'}">${score} 分 <span class="tag ${passed ? 'green' : 'yellow'}">${passed ? '已通过' : '需关注'}</span></p>`
  if (d.summary) html += `<p style="margin-top:8px">${d.summary}</p>`
  if (d.issues?.length) {
    html += '<p style="font-weight:600;margin-top:8px">问题:</p>'
    for (const i of d.issues) {
      const scls: Record<string, string> = { critical: 'red', warning: 'yellow', info: 'blue' }
      const sc = scls[i.severity as string] || ''
      html += `<p style="margin:4px 0"><span class="tag ${sc}">${issueText(i.severity)}</span> ${i.description}</p>`
    }
  }
  html += '</div></div>'
  return html
}

function renderDeploy(d: any, result: string): string {
  if (!hasStructuredData(d, ['commit_message', 'staged_files'])) {
    return renderFallback('deploy', result)
  }
  let html = '<div class="stage-card"><div class="stage-card-header">🚀 部署上线</div><div class="stage-card-body">'
  html += '<p><span class="tag green">已就绪</span></p>'
  if (d.commit_message) {
    const msg = d.commit_message.split('\n')[0]
    html += `<p style="margin-top:8px;font-size:13px;color:#666">${msg}</p>`
  }
  if (d.staged_files?.length) {
    html += `<p style="margin-top:8px;color:#888;font-size:13px">共 ${d.staged_files.length} 个文件待提交</p>`
  }
  html += '</div></div>'
  return html
}

function renderKnowledge(d: any, result: string): string {
  if (!hasStructuredData(d, ['patterns'])) {
    return renderFallback('knowledge', result)
  }
  let html = '<div class="stage-card"><div class="stage-card-header">💡 知识沉淀</div><div class="stage-card-body">'
  if (d.patterns) {
    const p = d.patterns
    if (p.RequirementType) html += `<p>需求类型: <span class="tag">${p.RequirementType}</span></p>`
    if (p.Complexity) html += `<p>复杂度: <span class="tag">${p.Complexity}</span></p>`
    if (p.TestPassed !== undefined) html += `<p>测试: <span class="tag ${p.TestPassed ? 'green' : 'red'}">${p.TestPassed ? '通过' : '未通过'}</span></p>`
  }
  html += '</div></div>'
  return html
}

function complexityText(c: string): string {
  return { trivial: '简单', simple: '较简单', normal: '中等', complex: '复杂' }[c] || c
}

function issueText(s: string): string {
  return { critical: '严重', warning: '警告', info: '建议' }[s] || s
}

const approveLabel = computed(() => {
  const stage = state.value?.current_stage
  if (stage === 'generate') return '同意，写入代码'
  if (stage === 'deploy') return '同意，提交部署'
  return '同意，继续'
})

const actionPlaceholder = computed(() => {
  const stage = state.value?.current_stage
  if (stage === 'clarify') return '补充需求细节或回答问题...'
  if (stage === 'generate') return '修改建议或补充要求...'
  if (stage === 'deploy') return '部署备注...'
  return '补充说明...'
})

async function approveAndContinue() {
  if (!state.value) return
  try {
    await store.injectInput(state.value.current_stage, 'approved')
    try {
      await store.resumePipeline()
    } catch (resumeErr: any) {
      // If already running, that's fine - pipeline is proceeding
      if (!String(resumeErr).includes('not paused')) throw resumeErr
    }
  } catch (err) {
    console.error(err)
  }
}

async function handleActionSubmit() {
  if (!actionInput.value.trim() || !state.value) return
  try {
    await store.injectInput(state.value.current_stage, actionInput.value.trim())
    actionInput.value = ''
    try {
      await store.resumePipeline()
    } catch (resumeErr: any) {
      if (!String(resumeErr).includes('not paused')) throw resumeErr
    }
  } catch (err) {
    console.error(err)
  }
}

function autoResize(e: Event) {
  const el = e.target as HTMLTextAreaElement
  el.style.height = 'auto'
  el.style.height = Math.min(el.scrollHeight, 150) + 'px'
}

async function sendFollowUp() {
  if (!inputText.value.trim() || !state.value) return
  try {
    await store.injectInput(state.value.current_stage || 'clarify', inputText.value.trim())
    inputText.value = ''
    if (state.value.status === 'paused') {
      await store.resumePipeline()
    }
  } catch (err) {
    console.error(err)
  }
}

function scrollToBottom() {
  nextTick(() => {
    if (messagesEl.value) {
      messagesEl.value.scrollTop = messagesEl.value.scrollHeight
    }
  })
}

watch(() => state.value?.stage_outputs, scrollToBottom, { deep: true })
watch(() => state.value?.status, scrollToBottom)

onMounted(async () => {
  if (pipelineId.value) {
    await store.refreshPipeline(pipelineId.value)
    store.connectEventClient()
  }
  scrollToBottom()
})

watch(pipelineId, async (newId) => {
  if (newId) {
    await store.refreshPipeline(newId)
    store.connectEventClient()
  }
  scrollToBottom()
})
</script>

<style scoped>
.pipeline-layout {
  display: flex;
  flex-direction: column;
}

/* Tab content area */
.tab-content-area {
  flex: 1;
  overflow-y: auto;
  padding: 4px 0;
}

/* Rendered output: ensure markdown content looks good */
.rendered-output {
  max-width: 100%;
}

.rendered-output :deep(.md-body) {
  line-height: 1.7;
  font-size: 14px;
}

.rendered-output :deep(.md-body p) {
  margin: 6px 0;
}

.rendered-output :deep(.md-body ul),
.rendered-output :deep(.md-body ol) {
  padding-left: 20px;
  margin: 6px 0;
}

.rendered-output :deep(.md-body code) {
  background: rgba(0,0,0,0.06);
  padding: 2px 6px;
  border-radius: 3px;
  font-size: 13px;
}

.rendered-output :deep(.md-body pre) {
  background: rgba(0,0,0,0.06);
  padding: 12px;
  border-radius: 6px;
  overflow-x: auto;
  margin: 8px 0;
}

.rendered-output :deep(.md-body pre code) {
  background: none;
  padding: 0;
}

/* Running stage placeholder */
.stage-running-placeholder {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 12px;
  padding: 24px 0;
}

.running-label {
  font-size: 14px;
  color: #888;
  margin: 0;
}

/* Streaming output */
.streaming-output {
  white-space: normal;
}

.streamed-md {
  line-height: 1.7;
  font-size: 14px;
  white-space: pre-wrap;
  word-break: break-word;
}

.streamed-md :deep(p) {
  margin: 4px 0;
}

.stream-cursor {
  animation: blink 0.8s infinite;
  color: #2563eb;
  font-weight: 700;
}

@keyframes blink {
  0%, 100% { opacity: 1; }
  50% { opacity: 0; }
}

/* Status banners */
.status-banner {
  padding: 10px 16px;
  border-radius: 8px;
  margin-bottom: 12px;
  font-size: 14px;
  display: flex;
  align-items: center;
  gap: 8px;
}

.paused-banner {
  background: rgba(234, 179, 8, 0.1);
  border: 1px solid rgba(234, 179, 8, 0.3);
  color: #a16207;
}

.failed-banner {
  background: rgba(239, 68, 68, 0.1);
  border: 1px solid rgba(239, 68, 68, 0.3);
  color: #dc2626;
}

.completed-banner {
  background: rgba(16, 163, 127, 0.1);
  border: 1px solid rgba(16, 163, 127, 0.3);
  color: #059669;
}

.banner-icon {
  font-size: 16px;
  flex-shrink: 0;
}

/* Empty tab placeholder */
.empty-tab {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  padding: 60px 20px;
  color: #aaa;
}

.empty-tab-icon {
  font-size: 40px;
  margin-bottom: 12px;
  opacity: 0.5;
}

.empty-tab-title {
  font-size: 16px;
  font-weight: 600;
  color: #888;
  margin: 0 0 6px;
}

.empty-tab-hint {
  font-size: 13px;
  color: #aaa;
  margin: 0;
}
</style>
