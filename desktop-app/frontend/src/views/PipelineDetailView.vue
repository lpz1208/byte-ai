<template>
  <div class="chat-area pipeline-layout" v-if="state">
    <div class="progress-bar">
      <div class="steps-row">
        <template v-for="(stage, idx) in allStages" :key="stage.name">
          <div
            class="step"
            :class="[getStepClass(stage.name), { selected: activeTab === stage.name }]"
            @click="selectTab(stage.name)"
          >
            <span class="step-text">{{ stage.label }}</span>
          </div>
          <div v-if="idx < allStages.length - 1" class="step-arrow">
            <svg width="8" height="12" viewBox="0 0 8 12" fill="none">
              <path d="M1 1L6 6L1 11" stroke="#ccc" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
          </div>
        </template>
      </div>
      <button class="open-ws-btn" @click="openWorkspace" title="打开工作区">
        <svg width="16" height="16" viewBox="0 0 16 16" fill="none">
          <path d="M2 4h4l2 2h6v7H2V4z" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round" />
        </svg>
        <span>打开工作区</span>
      </button>
    </div>

    <div ref="messagesEl" class="messages-container">
      <div v-if="state.status === 'paused'" class="status-banner paused-banner">
        <span class="banner-icon">!</span>
        <span>流水线在「{{ stageLabel(state.current_stage) }}」阶段暂停，等待确认。</span>
      </div>
      <div v-if="state.status === 'failed'" class="status-banner failed-banner">
        <span class="banner-icon">x</span>
        <span>「{{ stageLabel(state.current_stage) }}」阶段失败。{{ state.error || '' }}</span>
      </div>
      <div v-if="state.status === 'aborted'" class="status-banner failed-banner">
        <span class="banner-icon">■</span>
        <span>流水线已在「{{ stageLabel(state.current_stage) }}」阶段停止。</span>
      </div>
      <div v-if="state.status === 'completed' && activeTab === lastActiveStage" class="status-banner completed-banner">
        <span class="banner-icon">✓</span>
        <span>流水线已完成，代码已同步到工作区。</span>
      </div>

      <div class="tab-content-area">
        <div v-if="activeTab === 'clarify' && state.input" class="message user">
          <div class="message-inner">
            <div class="message-bubble">{{ state.input }}</div>
          </div>
        </div>

        <template v-if="activeTabOutput">
          <div class="message assistant">
            <div class="message-inner">
              <div class="message-bubble rendered-output" v-html="renderStage(activeTab, activeTabOutput)"></div>
            </div>
          </div>
        </template>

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

        <template v-else>
          <div class="empty-tab">
            <div class="empty-tab-icon">{{ stageIcon(activeTab || '') }}</div>
            <p class="empty-tab-title">{{ stageLabel(activeTab || '') }}</p>
            <p class="empty-tab-hint">{{ emptyTabHint(activeTab || '') }}</p>
          </div>
        </template>
      </div>
    </div>

    <div class="action-bar-wrap">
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
              <svg width="16" height="16" viewBox="0 0 16 16" fill="none">
                <path d="M3 8.5L6.5 12L13 4" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />
              </svg>
              {{ approveLabel }}
            </button>
            <button class="action-btn submit" :disabled="!actionInput.trim()" @click="handleActionSubmit">
              补充说明
            </button>
          </div>
        </div>
      </div>

      <div v-else-if="state.status === 'running'" class="action-bar compact">
        <div class="action-bar-inner">
          <div class="running-status">
            <span class="running-dot"></span>
            <span>正在执行「{{ stageLabel(state.current_stage) }}」阶段...</span>
          </div>
          <button class="action-btn stop" @click="handleAbort" :disabled="aborting">
            {{ aborting ? '停止中...' : '停止' }}
          </button>
        </div>
      </div>

      <div v-else-if="state.status === 'completed' || state.status === 'failed' || state.status === 'aborted'" class="action-bar">
        <div class="action-bar-inner">
          <div class="action-buttons" style="width: 100%; justify-content: center">
            <button class="action-btn approve" @click="startNewChat">开始新对话</button>
          </div>
        </div>
      </div>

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
            <svg width="16" height="16" viewBox="0 0 16 16" fill="none">
              <path d="M1 8h14M9 2l6 6-6 6" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
          </button>
        </div>
      </div>
    </div>
  </div>
  <div v-else class="chat-area empty-state">对话不存在</div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import MarkdownIt from 'markdown-it'
import { usePipelineStore } from '@/stores/pipeline'
import { useWorkspaceStore } from '@/stores/workspace'

const md = new MarkdownIt({ html: false, linkify: true, breaks: true })

const allStages = [
  { name: 'coordinate', label: '工作区协调', icon: '◇' },
  { name: 'clarify', label: '需求澄清', icon: '?' },
  { name: 'design', label: '产品设计', icon: 'D' },
  { name: 'plan', label: '任务规划', icon: 'P' },
  { name: 'locate', label: '文件定位', icon: 'F' },
  { name: 'generate', label: '代码生成', icon: 'G' },
  { name: 'develop', label: '代码写入', icon: 'W' },
  { name: 'test', label: '自动测试', icon: 'T' },
  { name: 'review', label: '质量审查', icon: 'R' },
  { name: 'deploy', label: '部署准备', icon: 'S' },
  { name: 'knowledge', label: '知识沉淀', icon: 'K' }
]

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
const aborting = ref(false)
const userSelectedTab = ref(false)

const activeStageNames = computed(() => {
  const stages = state.value?.active_stages
  return stages && stages.length > 0 ? stages : allStages.map(s => s.name)
})

const lastActiveStage = computed(() => {
  const stages = activeStageNames.value
  return stages[stages.length - 1] || allStages[allStages.length - 1].name
})

const activeTabOutput = computed(() => {
  const tab = activeTab.value
  if (!tab) return null
  const output = state.value?.stage_outputs?.[tab]
  if (output) return output
  if (isStageComplete(tab)) {
    return {
      result: `${stageLabel(tab)} completed`,
      data: { completed_without_output: true },
      confidence: 1
    }
  }
  return null
})

const isRunningTab = computed(() => {
  return activeTab.value === state.value?.current_stage && state.value?.status === 'running'
})

const currentStreamingText = computed(() => {
  if (!state.value?.current_stage) return ''
  return store.streamingText[`${pipelineId.value}:${state.value.current_stage}`] || ''
})

const renderedStreamingText = computed(() => {
  return currentStreamingText.value ? md.render(currentStreamingText.value) : ''
})

const structuredStages = new Set(['coordinate', 'clarify', 'design', 'plan', 'locate', 'review', 'deploy', 'knowledge'])
const canShowStreaming = computed(() => !structuredStages.has(activeTab.value || ''))

const runningLabel = computed(() => {
  const labels: Record<string, string> = {
    coordinate: '正在检查工作区冲突...',
    clarify: '正在分析需求...',
    design: '正在设计方案...',
    plan: '正在规划任务...',
    locate: '正在定位文件...',
    generate: '正在生成代码...',
    develop: '正在写入代码...',
    test: '正在运行测试...',
    review: '正在审查质量...',
    deploy: '正在准备部署...',
    knowledge: '正在沉淀知识...'
  }
  return labels[state.value?.current_stage || ''] || '处理中...'
})

const approveLabel = computed(() => {
  const stage = state.value?.current_stage
  const labels: Record<string, string> = {
    generate: '同意，写入代码',
    test: '同意，继续审查',
    review: '同意，准备部署',
    deploy: '同意，继续',
    knowledge: '完成'
  }
  return labels[stage || ''] || '同意，继续'
})

const actionPlaceholder = computed(() => {
  const stage = state.value?.current_stage
  const labels: Record<string, string> = {
    clarify: '补充需求细节或回答问题...',
    generate: '输入代码生成调整意见...',
    test: '补充测试相关说明...',
    review: '输入审查意见或补充要求...',
    deploy: '输入部署备注...',
    knowledge: '输入知识沉淀备注...'
  }
  return labels[stage || ''] || '补充说明...'
})

function getStepClass(name: string): string {
  if (!state.value) return ''
  const active = activeStageNames.value
  if (active.length > 0 && !active.includes(name)) return 'skipped'
  if (state.value.current_stage === name) {
    if (state.value.status === 'failed' || state.value.status === 'aborted') return 'fail'
    if (state.value.status === 'running' || state.value.status === 'paused') return 'active'
  }
  if (isStageComplete(name)) return 'done'
  return 'pending'
}

function isStageComplete(name: string): boolean {
  if (!state.value) return false
  if (state.value.stage_outputs?.[name] != null) return true
  if (!activeStageNames.value.includes(name)) return false
  if (state.value.status === 'completed') return true

  const currentIdx = activeStageNames.value.indexOf(state.value.current_stage)
  const stageIdx = activeStageNames.value.indexOf(name)
  return currentIdx >= 0 && stageIdx >= 0 && stageIdx < currentIdx
}

function emptyTabHint(name: string): string {
  if (!activeStageNames.value.includes(name)) return '该阶段已跳过'
  if (isStageComplete(name)) return '该阶段已完成，但没有详细输出'
  return '等待前序阶段完成后自动执行'
}

function selectTab(name: string) {
  activeTab.value = name
  userSelectedTab.value = true
}

function stageLabel(name: string): string {
  return allStages.find(s => s.name === name)?.label || name
}

function stageIcon(name: string): string {
  return allStages.find(s => s.name === name)?.icon || '-'
}

function startNewChat() {
  if (state.value?.workspace_id) {
    wsStore.selectWorkspace(state.value.workspace_id)
  }
  router.push('/')
}

async function openWorkspace() {
  console.log('Open workspace:', pipelineId.value)
}

function renderStage(stageName: string | null, output: any): string {
  if (!stageName || !output) return renderFallback(stageName || '', '')
  const d = output.data || {}
  const result = output.result || ''
  switch (stageName) {
    case 'coordinate':
      return renderCoordinate(d, result)
    case 'clarify':
      return renderClarify(d, result)
    case 'generate':
    case 'develop':
      return renderCodeStage(stageName, d, result)
    case 'test':
      return renderTest(d, output.test_results, result)
    case 'review':
      return renderReview(d, result)
    case 'deploy':
      return renderDeploy(d, result)
    case 'knowledge':
      return renderKnowledge(d, result)
    default:
      return renderFallback(stageName, result, d)
  }
}

function renderFallback(stageName: string, result: string, data: any = {}): string {
  const label = stageLabel(stageName)
  if (data.completed_without_output) {
    return card(label, '<p class="muted">该阶段已完成，但没有详细输出。</p>')
  }
  if (result) {
    return card(label, `<div class="md-body">${md.render(result)}</div>`)
  }
  return card(label, '<p class="muted">暂无输出。</p>')
}

function renderCoordinate(d: any, result: string): string {
  if (!hasData(d, ['has_conflict', 'conflicts', 'coordination_notes'])) return renderFallback('coordinate', result, d)
  const ok = !d.has_conflict
  let html = `<p><span class="tag ${ok ? 'green' : 'red'}">${ok ? '无冲突' : '检测到冲突'}</span></p>`
  if (d.conflicts?.length) html += renderList(d.conflicts)
  if (d.coordination_notes) html += `<p class="muted">${escHtml(d.coordination_notes)}</p>`
  return card('工作区协调', html)
}

function renderClarify(d: any, result: string): string {
  if (!hasData(d, ['user_story', 'complexity', 'acceptance_criteria', 'questions', 'affected_areas'])) {
    return renderFallback('clarify', result, d)
  }
  let html = ''
  if (d.user_story) html += `<div class="md-body">${md.render(String(d.user_story))}</div>`
  if (d.complexity) html += `<p>复杂度 <span class="tag ${complexityClass(d.complexity)}">${escHtml(complexityText(d.complexity))}</span></p>`
  if (d.acceptance_criteria?.length) html += `<p class="section-title">验收标准</p>${renderList(d.acceptance_criteria)}`
  if (d.questions?.length) html += `<p class="section-title">待确认问题</p>${renderList(d.questions, 'ol')}`
  return card('需求澄清', html)
}

function renderCodeStage(stageName: string, d: any, result: string): string {
  const label = stageLabel(stageName)
  if (d.completed_without_output) return renderFallback(stageName, result, d)

  let files: string[] = []
  let html = ''
  if (stageName === 'generate') {
    files = Object.keys(d.generated_files || {})
    if (files.length === 0 && Array.isArray(d.files_modified)) files = d.files_modified
    html += `<p><span class="tag green">${files.length} 个文件已生成</span></p>`
  } else {
    const success = arrayOfStrings(d.success_files)
    const failed = arrayOfStrings(d.failure_files)
    files = success
    html += `<p><span class="tag green">${success.length} 个文件已写入</span></p>`
    if (failed.length) html += `<p><span class="tag red">${failed.length} 个文件写入失败</span></p>${renderFileList(failed)}`
    if (d.validation_notice) html += `<p class="muted">${escHtml(d.validation_notice)}</p>`
  }
  if (files.length) html += renderFileList(files)
  if (!files.length && result) html += `<div class="md-body">${md.render(result)}</div>`
  return card(label, html)
}

function renderTest(d: any, testResults: any, result: string): string {
  const tr = testResults || {}
  const failed = Number(pick(tr, 'failed', 'Failed', d.test_failed) || 0)
  const passed = Number(pick(tr, 'passed', 'Passed', d.test_passed) || 0)
  const total = Number(pick(tr, 'total', 'Total', d.test_total) || passed + failed || 0)
  const skipped = d.test_command === '' || String(result).includes('skipped')
  let html = `<p><span class="tag ${failed > 0 ? 'red' : 'green'}">${skipped ? '已跳过' : failed > 0 ? '存在失败' : '通过'}</span></p>`
  if (total > 0) html += `<p class="muted">总数: ${total} 通过: ${passed} 失败: ${failed}</p>`
  if (d.test_output) html += `<pre class="compact-pre">${escHtml(String(d.test_output))}</pre>`
  if (d.fix_suggestions) html += `<div class="md-body">${md.render(String(d.fix_suggestions))}</div>`
  if (!d.test_output && result) html += `<div class="md-body">${md.render(result)}</div>`
  return card('自动测试', html)
}

function renderReview(d: any, result: string): string {
  if (!hasData(d, ['score', 'approved', 'summary', 'issues'])) return renderFallback('review', result, d)
  const score = Math.round(Number(d.score || 0) * 100)
  let html = `<p><span class="tag ${d.approved ? 'green' : 'yellow'}">${d.approved ? '通过' : '需关注'}</span> ${score || '-'} 分</p>`
  if (d.summary) html += `<p>${escHtml(String(d.summary))}</p>`
  if (d.issues?.length) {
    html += '<p class="section-title">问题</p>'
    for (const issue of d.issues) {
      html += `<p><span class="tag ${issueClass(issue.severity)}">${escHtml(String(issue.severity || 'info'))}</span> ${escHtml(String(issue.description || ''))}</p>`
    }
  }
  return card('质量审查', html)
}

function renderDeploy(d: any, result: string): string {
  if (!hasData(d, ['commit_message', 'staged_files', 'git_status'])) return renderFallback('deploy', result, d)
  let html = '<p><span class="tag green">已准备</span></p>'
  if (d.commit_message) html += `<p class="muted">${escHtml(String(d.commit_message).split('\n')[0])}</p>`
  if (d.staged_files?.length) html += renderFileList(d.staged_files)
  if (d.diff_stat) html += `<pre class="compact-pre">${escHtml(String(d.diff_stat))}</pre>`
  return card('部署准备', html)
}

function renderKnowledge(d: any, result: string): string {
  if (!hasData(d, ['knowledge_path', 'patterns'])) return renderFallback('knowledge', result, d)
  let html = ''
  if (d.knowledge_path) html += `<p>文件 <code>${escHtml(String(d.knowledge_path))}</code></p>`
  const p = d.patterns || {}
  if (p.RequirementType) html += `<p>类型 <span class="tag">${escHtml(String(p.RequirementType))}</span></p>`
  if (p.Complexity) html += `<p>复杂度 <span class="tag">${escHtml(String(p.Complexity))}</span></p>`
  return card('知识沉淀', html || md.render(result || 'Knowledge captured.'))
}

function card(title: string, body: string): string {
  return `<div class="stage-card"><div class="stage-card-header">${escHtml(title)}</div><div class="stage-card-body">${body}</div></div>`
}

function hasData(d: any, keys: string[]): boolean {
  return keys.some(key => {
    const value = d?.[key]
    if (value == null) return false
    if (Array.isArray(value)) return value.length > 0
    if (typeof value === 'object') return Object.keys(value).length > 0
    return String(value).length > 0
  })
}

function renderList(items: any[], tag = 'ul'): string {
  const children = items.map(item => `<li>${escHtml(String(item))}</li>`).join('')
  return `<${tag} class="compact-list">${children}</${tag}>`
}

function renderFileList(files: string[]): string {
  return `<div class="file-list">${files.map(file => `<div class="file-item"><span class="file-icon">-</span><code>${escHtml(file)}</code></div>`).join('')}</div>`
}

function arrayOfStrings(value: any): string[] {
  return Array.isArray(value) ? value.map(String) : []
}

function pick(obj: any, ...keys: any[]) {
  for (const key of keys) {
    if (typeof key !== 'string') {
      if (key != null) return key
      continue
    }
    if (obj && obj[key] != null) return obj[key]
  }
  return undefined
}

function complexityClass(value: string): string {
  return { trivial: 'green', simple: 'green', normal: 'yellow', complex: 'red' }[value] || ''
}

function complexityText(value: string): string {
  return { trivial: '简单', simple: '较简单', normal: '中等', complex: '复杂' }[value] || value
}

function issueClass(value: string): string {
  return { critical: 'red', warning: 'yellow', info: 'blue' }[value] || 'blue'
}

function escHtml(value: string): string {
  return value
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
}

async function handleAbort() {
  if (!state.value || aborting.value) return
  aborting.value = true
  try {
    await store.abortPipeline(state.value.id || pipelineId.value)
  } finally {
    aborting.value = false
  }
}

async function approveAndContinue() {
  if (!state.value) return
  await store.injectInput(state.value.current_stage, 'approved')
  try {
    await store.resumePipeline()
  } catch (err: any) {
    if (!String(err).includes('not paused')) throw err
  }
}

async function handleActionSubmit() {
  if (!actionInput.value.trim() || !state.value) return
  await store.injectInput(state.value.current_stage, actionInput.value.trim())
  actionInput.value = ''
  try {
    await store.resumePipeline()
  } catch (err: any) {
    if (!String(err).includes('not paused')) throw err
  }
}

function autoResize(event: Event) {
  const el = event.target as HTMLTextAreaElement
  el.style.height = 'auto'
  el.style.height = Math.min(el.scrollHeight, 150) + 'px'
}

async function sendFollowUp() {
  if (!inputText.value.trim() || !state.value) return
  await store.injectInput(state.value.current_stage || 'clarify', inputText.value.trim())
  inputText.value = ''
  if (state.value.status === 'paused') await store.resumePipeline()
}

function scrollToBottom() {
  nextTick(() => {
    if (messagesEl.value) messagesEl.value.scrollTop = messagesEl.value.scrollHeight
  })
}

watch(() => state.value?.current_stage, stage => {
  if (!stage || userSelectedTab.value) return
  activeTab.value = stage
})

watch(() => state.value?.stage_outputs, outputs => {
  if (!outputs) return
  const currentStage = state.value?.current_stage
  if (currentStage && !userSelectedTab.value) activeTab.value = currentStage
  scrollToBottom()
}, { deep: true })

watch(() => state.value?.status, scrollToBottom)

watch(pipelineId, async newId => {
  userSelectedTab.value = false
  if (newId) {
    await store.refreshPipeline(newId)
    store.connectEventClient()
    activeTab.value = state.value?.current_stage || activeStageNames.value[0] || 'clarify'
  }
  scrollToBottom()
}, { immediate: true })

onMounted(async () => {
  if (pipelineId.value) {
    await store.refreshPipeline(pipelineId.value)
    store.connectEventClient()
    activeTab.value = state.value?.current_stage || activeStageNames.value[0] || 'clarify'
  }
  scrollToBottom()
})
</script>

<style scoped>
.pipeline-layout {
  display: flex;
  flex-direction: column;
}

.tab-content-area {
  flex: 1;
  overflow-y: auto;
  padding: 4px 0;
}

.empty-state {
  display: flex;
  align-items: center;
  justify-content: center;
  color: #999;
}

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

.stage-running-placeholder {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 12px;
  padding: 16px 0;
}

.running-label,
.muted {
  font-size: 14px;
  color: #666;
  margin: 6px 0;
}

.section-title {
  margin: 12px 0 6px;
  font-weight: 600;
}

.streamed-md {
  line-height: 1.7;
  font-size: 14px;
  white-space: pre-wrap;
  word-break: break-word;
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

.empty-tab {
  display: flex;
  flex-direction: column;
  align-items: center;
  padding: 32px 20px;
  color: #aaa;
}

.empty-tab-icon {
  font-size: 32px;
  margin-bottom: 12px;
  opacity: 0.65;
}

.empty-tab-title {
  font-size: 16px;
  font-weight: 600;
  color: #666;
  margin: 0 0 6px;
}

.empty-tab-hint {
  font-size: 13px;
  color: #999;
  margin: 0;
}

.file-list {
  display: flex;
  flex-direction: column;
  gap: 3px;
  margin-top: 10px;
}

.file-item {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 3px 0;
  font-size: 13px;
}

.file-icon {
  flex-shrink: 0;
  color: #10a37f;
  font-size: 11px;
  width: 14px;
  text-align: center;
}

.file-item code {
  background: rgba(0, 0, 0, 0.04);
  padding: 2px 8px;
  border-radius: 4px;
  font-size: 12.5px;
  color: #333;
  word-break: break-all;
}

.compact-pre {
  background: rgba(0, 0, 0, 0.05);
  border-radius: 6px;
  padding: 10px;
  overflow-x: auto;
  white-space: pre-wrap;
  font-size: 12px;
}

.compact-list {
  padding-left: 20px;
  margin: 6px 0;
}

.action-btn.stop {
  padding: 6px 14px;
  border-radius: 8px;
  border: 1px solid #ef4444;
  background: transparent;
  color: #ef4444;
  font-size: 13px;
  cursor: pointer;
}

.action-btn.stop:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.action-bar.compact .action-bar-inner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
</style>
