<template>
  <div class="chat-area" v-if="state">
    <!-- Progress Bar -->
    <div class="progress-bar">
      <template v-for="(s, idx) in allStages" :key="s.name">
        <div
          class="step"
          :class="getStepClass(s.name)"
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

    <!-- Messages -->
    <div ref="messagesEl" class="messages-container">
      <!-- User's original input -->
      <div class="message user">
        <div class="message-inner">
          <div class="message-bubble">{{ state.input }}</div>
        </div>
      </div>

      <!-- Stage outputs as chat messages -->
      <div v-for="stage in visibleStages" :key="stage.name" class="message assistant">
        <div class="message-inner">
          <div class="message-bubble" v-html="renderStage(stage)"></div>
        </div>
      </div>

      <!-- Running indicator -->
      <div v-if="state.status === 'running'" class="message assistant">
        <div class="message-inner">
          <div class="typing-indicator">
            <span class="dot"></span>
            <span class="dot"></span>
            <span class="dot"></span>
          </div>
        </div>
      </div>

      <!-- Intervention prompt -->
      <div v-if="state.status === 'paused'" class="message assistant">
        <div class="message-inner">
          <div class="message-bubble">
            <div class="stage-card">
              <div class="stage-card-header">⏸ 需要您的确认</div>
              <div class="stage-card-body">
                <p style="margin-bottom: 12px;">流水线在「{{ stageLabel(state.current_stage) }}」阶段暂停，请输入确认内容后继续。</p>
                <div style="display: flex; gap: 8px;">
                  <input
                    v-model="interventionInput"
                    placeholder="输入确认内容..."
                    style="flex:1; padding: 8px 14px; border: 1px solid #e5e5e5; border-radius: 8px; font-size: 14px; outline: none;"
                    @keydown.enter="submitIntervention"
                  />
                  <button
                    class="send-btn"
                    style="border-radius: 8px; width: auto; padding: 0 16px; font-size: 14px;"
                    @click="submitIntervention"
                  >
                    确认
                  </button>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- Failed message -->
      <div v-if="state.status === 'failed'" class="message assistant">
        <div class="message-inner">
          <div class="message-bubble">
            <div class="stage-card">
              <div class="stage-card-header" style="color: #ef4444;">✗ 流水线执行失败</div>
              <div class="stage-card-body">
                <p>在「{{ stageLabel(state.current_stage) }}」阶段发生错误。</p>
                <p v-if="state.error" style="color: #999; margin-top: 8px; font-size: 13px;">{{ state.error }}</p>
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- Completed message -->
      <div v-if="state.status === 'completed'" class="message assistant">
        <div class="message-inner">
          <div class="message-bubble">
            <div class="stage-card">
              <div class="stage-card-header" style="color: #10a37f;">✓ 全部完成</div>
              <div class="stage-card-body">
                <p>流水线已成功完成所有阶段，代码已部署。</p>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- Input bar -->
    <div class="input-bar">
      <div class="input-bar-inner">
        <textarea
          v-model="inputText"
          rows="1"
          placeholder="继续对话..."
          @keydown.enter.exact.prevent="sendFollowUp"
        ></textarea>
        <button class="send-btn" :disabled="!inputText.trim()" @click="sendFollowUp">
          ↑
        </button>
      </div>
    </div>
  </div>
  <div v-else class="chat-area" style="display: flex; align-items: center; justify-content: center; color: #ccc;">
    对话不存在
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch, nextTick, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import { usePipelineStore } from '@/stores/pipeline'
import MarkdownIt from 'markdown-it'

const md = new MarkdownIt({ html: false, linkify: true, breaks: true })

const stageLabels: Record<string, string> = {
  clarify: '需求澄清', design: '产品设计', plan: '任务规划',
  locate: '文件定位', generate: '代码生成', develop: '代码写入',
  test: '自动测试', review: '质量审查', deploy: '部署上线', knowledge: '知识沉淀'
}

const stageOrder = ['clarify', 'design', 'plan', 'locate', 'generate', 'develop', 'test', 'review', 'deploy', 'knowledge']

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
  return ''
}

const route = useRoute()
const store = usePipelineStore()

const pipelineId = computed(() => route.params.id as string)
const state = computed(() => store.pipelines[pipelineId.value])
const messagesEl = ref<HTMLElement | null>(null)
const interventionInput = ref('')
const inputText = ref('')

const visibleStages = computed(() => {
  if (!state.value?.stage_outputs) return []
  return stageOrder
    .filter(name => state.value.stage_outputs[name] != null)
    .map(name => ({ name, output: state.value.stage_outputs[name] }))
})

function stageLabel(name: string): string {
  return stageLabels[name] || name
}

function renderStage(stage: { name: string; output: any }): string {
  const d = stage.output?.data || {}
  switch (stage.name) {
    case 'clarify': return renderClarify(d)
    case 'design': return renderDesign(d)
    case 'plan': return renderPlan(d)
    case 'locate': return renderLocate(d)
    case 'generate':
    case 'develop': return renderDevelop(stage.name, d)
    case 'test': return renderTest(d, stage.output?.test_results)
    case 'review': return renderReview(d)
    case 'deploy': return renderDeploy(d)
    case 'knowledge': return renderKnowledge(d)
    default: return `<p>${stage.output?.result || ''}</p>`
  }
}

function renderClarify(d: any): string {
  let html = '<div class="stage-card"><div class="stage-card-header">📋 需求分析</div><div class="stage-card-body">'
  if (d.user_story) {
    html += `<p style="margin-bottom:12px">${md.render(d.user_story)}</p>`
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

function renderDesign(d: any): string {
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

function renderPlan(d: any): string {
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

function renderLocate(d: any): string {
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

function renderDevelop(name: string, d: any): string {
  const label = name === 'generate' ? '代码生成' : '代码写入'
  const files = d.success_files || d.file_paths || []
  let html = `<div class="stage-card"><div class="stage-card-header">⚙️ ${label}</div><div class="stage-card-body">`
  if (files.length) {
    html += `<p style="margin-bottom:8px"><span class="tag green">${files.length} 个文件</span></p>`
    for (const f of files) html += `<p style="margin:2px 0;font-size:13px"><code>${f}</code></p>`
  }
  if (d.failure_files?.length) {
    html += `<p style="margin-top:8px"><span class="tag red">${d.failure_files.length} 个失败</span></p>`
  }
  html += '</div></div>'
  return html
}

function renderTest(d: any, testResults: any): string {
  const tr = testResults || {}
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

function renderReview(d: any): string {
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

function renderDeploy(d: any): string {
  let html = '<div class="stage-card"><div class="stage-card-header">🚀 部署上线</div><div class="stage-card-body">'
  html += '<p><span class="tag green">已就绪</span></p>'
  if (d.commit_message) {
    html += `<p style="margin-top:8px;font-size:13px;color:#888;white-space:pre-wrap">${d.commit_message}</p>`
  }
  if (d.staged_files?.length) {
    html += `<p style="margin-top:8px">变更文件 (${d.staged_files.length}):</p>`
    for (const f of d.staged_files) html += `<span class="tag">${f}</span> `
  }
  html += '</div></div>'
  return html
}

function renderKnowledge(d: any): string {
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

async function submitIntervention() {
  if (!interventionInput.value.trim() || !state.value) return
  try {
    await store.injectInput(state.value.current_stage, interventionInput.value.trim())
    interventionInput.value = ''
    await store.resumePipeline()
  } catch (err) {
    console.error(err)
  }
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
  if (state.value) await store.refreshPipeline(pipelineId.value)
  scrollToBottom()
})

watch(pipelineId, async (newId) => {
  if (newId) await store.refreshPipeline(newId)
  scrollToBottom()
})
</script>
