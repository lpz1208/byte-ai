<template>
  <div class="diff-viewer">
    <div v-for="(file, idx) in files" :key="file.path" class="diff-file">
      <div class="diff-file-header" @click="toggleFile(idx)">
        <span class="diff-toggle">{{ expanded[idx] ? '▼' : '▶' }}</span>
        <span class="diff-path">{{ file.path }}</span>
        <span v-if="file.status === 'added'" class="diff-badge diff-badge-green">+ 新增</span>
        <span v-else-if="file.status === 'modified'" class="diff-badge diff-badge-blue">~ 修改</span>
        <span v-else-if="file.status === 'unchanged'" class="diff-badge diff-badge-gray">= 未变更</span>
        <span v-if="file.additions > 0" class="diff-stat diff-stat-add">+{{ file.additions }}</span>
        <span v-if="file.deletions > 0" class="diff-stat diff-stat-del">-{{ file.deletions }}</span>
      </div>
      <div v-show="expanded[idx]" class="diff-file-content">
        <div v-if="file.status === 'added' || !file.original" class="diff-editor-single" :ref="el => setEditorRef(idx, el)"></div>
        <div v-else class="diff-editor-diff" :ref="el => setDiffEditorRef(idx, el)"></div>
      </div>
    </div>
    <div v-if="!files.length" class="diff-empty">暂无文件变更</div>
  </div>
</template>

<script setup lang="ts">
import { ref, watch, onMounted, onBeforeUnmount, nextTick } from 'vue'
import * as monaco from 'monaco-editor'

export interface DiffFile {
  path: string
  status: 'added' | 'modified' | 'deleted' | 'unchanged'
  original?: string
  modified?: string
  additions: number
  deletions: number
}

const props = defineProps<{
  files: DiffFile[]
}>()

const expanded = ref<Record<number, boolean>>({})
const editorRefs = ref<Record<number, HTMLElement | null>>({})
const diffEditorRefs = ref<Record<number, HTMLElement | null>>({})
const editors = ref<monaco.editor.IStandaloneCodeEditor[]>([])
const diffEditors = ref<monaco.editor.IStandaloneDiffEditor[]>([])

function toggleFile(idx: number) {
  expanded.value[idx] = !expanded.value[idx]
  if (expanded.value[idx]) {
    nextTick(() => createEditors())
  }
}

function setEditorRef(idx: number, el: any) {
  if (el) editorRefs.value[idx] = el as HTMLElement
}

function setDiffEditorRef(idx: number, el: any) {
  if (el) diffEditorRefs.value[idx] = el as HTMLElement
}

function getLanguage(path: string): string {
  const ext = path.split('.').pop()?.toLowerCase() || ''
  const map: Record<string, string> = {
    ts: 'typescript', tsx: 'typescript', js: 'javascript', jsx: 'javascript',
    vue: 'html', html: 'html', css: 'css', scss: 'scss', less: 'less',
    json: 'json', md: 'markdown', py: 'python', go: 'go', rs: 'rust',
    java: 'java', xml: 'xml', yaml: 'yaml', yml: 'yaml', sql: 'sql',
    sh: 'shell', bash: 'shell', dockerfile: 'dockerfile',
  }
  return map[ext] || 'plaintext'
}

function createEditors() {
  disposeEditors()
  props.files.forEach((file, idx) => {
    if (!expanded.value[idx]) return
    const lang = getLanguage(file.path)

    // Single editor for new files
    if (file.status === 'added' || !file.original) {
      const container = editorRefs.value[idx]
      if (!container) return
      const editor = monaco.editor.create(container, {
        value: file.modified || '',
        language: lang,
        theme: 'vs',
        readOnly: true,
        minimap: { enabled: false },
        scrollBeyondLastLine: false,
        lineNumbers: 'on',
        fontSize: 13,
        renderLineHighlight: 'none',
        overviewRulerLanes: 0,
        hideCursorInOverviewRuler: true,
        scrollbar: { verticalScrollbarSize: 8, horizontalScrollbarSize: 8 },
        automaticLayout: true,
      })
      editors.value.push(editor)
    } else {
      // Diff editor for modified files
      const container = diffEditorRefs.value[idx]
      if (!container) return
      const diffEditor = monaco.editor.createDiffEditor(container, {
        theme: 'vs',
        readOnly: true,
        renderSideBySide: true,
        minimap: { enabled: false },
        scrollBeyondLastLine: false,
        fontSize: 13,
        overviewRulerLanes: 0,
        scrollbar: { verticalScrollbarSize: 8, horizontalScrollbarSize: 8 },
        automaticLayout: true,
        folding: true,
        renderMarginRevertIcon: false,
      })
      const originalModel = monaco.editor.createModel(file.original || '', lang)
      const modifiedModel = monaco.editor.createModel(file.modified || '', lang)
      diffEditor.setModel({ original: originalModel, modified: modifiedModel })
      diffEditors.value.push(diffEditor)
    }
  })
}

function disposeEditors() {
  editors.value.forEach(e => e.dispose())
  diffEditors.value.forEach(e => e.dispose())
  editors.value = []
  diffEditors.value = []
}

// Auto-expand first file
onMounted(() => {
  if (props.files.length > 0) {
    expanded.value[0] = true
    nextTick(() => createEditors())
  }
})

onBeforeUnmount(() => {
  disposeEditors()
})

watch(() => props.files, () => {
  expanded.value = {}
  disposeEditors()
  if (props.files.length > 0) {
    expanded.value[0] = true
    nextTick(() => createEditors())
  }
}, { deep: true })
</script>

<style scoped>
.diff-viewer {
  margin-top: 12px;
  border: 1px solid #e0e0e0;
  border-radius: 6px;
  overflow: hidden;
}

.diff-file {
  border-bottom: 1px solid #e0e0e0;
}
.diff-file:last-child {
  border-bottom: none;
}

.diff-file-header {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 12px;
  background: #f8f9fa;
  cursor: pointer;
  user-select: none;
  font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif;
  font-size: 13px;
  transition: background 0.15s;
}
.diff-file-header:hover {
  background: #eef0f2;
}

.diff-toggle {
  font-size: 10px;
  color: #666;
  width: 14px;
  text-align: center;
}

.diff-path {
  flex: 1;
  font-weight: 500;
  color: #333;
  font-family: 'SF Mono', 'Fira Code', 'Consolas', monospace;
  font-size: 12px;
}

.diff-badge {
  padding: 1px 8px;
  border-radius: 10px;
  font-size: 11px;
  font-weight: 500;
}
.diff-badge-green { background: #e6ffed; color: #1a7f37; }
.diff-badge-blue { background: #ddf4ff; color: #0969da; }
.diff-badge-gray { background: #f0f0f0; color: #666; }

.diff-stat {
  font-family: 'SF Mono', monospace;
  font-size: 12px;
  font-weight: 600;
}
.diff-stat-add { color: #1a7f37; }
.diff-stat-del { color: #cf222e; }

.diff-file-content {
  border-top: 1px solid #eaeaea;
}

.diff-editor-single {
  height: 300px;
  min-height: 100px;
}

.diff-editor-diff {
  height: 400px;
  min-height: 150px;
}

.diff-empty {
  padding: 24px;
  text-align: center;
  color: #999;
  font-size: 13px;
}
</style>
