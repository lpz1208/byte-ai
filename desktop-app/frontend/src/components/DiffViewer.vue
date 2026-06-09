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
        <!-- Single editor for added/new files -->
        <div
          v-if="file.status === 'added' || !file.original"
          :ref="(el: any) => setContainerRef(idx, 'single', el)"
          class="diff-editor-single"
        ></div>
        <!-- Diff editor for modified files -->
        <div
          v-else
          :ref="(el: any) => setContainerRef(idx, 'diff', el)"
          class="diff-editor-diff"
        ></div>
      </div>
    </div>
    <div v-if="!files.length" class="diff-empty">暂无文件变更</div>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount, nextTick, watch, shallowRef } from 'vue'
// Lazy-load monaco — it's ~3MB, importing on first user interaction avoids
// blocking the pipeline detail view's initial render.
import type * as MonacoTypes from 'monaco-editor'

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

// Hold the monaco namespace once loaded.
const monaco = shallowRef<typeof MonacoTypes | null>(null)
const monacoLoading = ref(false)

async function ensureMonaco(): Promise<typeof MonacoTypes> {
  if (monaco.value) return monaco.value
  if (monacoLoading.value) {
    // Wait until the in-flight load finishes
    while (monacoLoading.value && !monaco.value) {
      await new Promise(r => setTimeout(r, 30))
    }
    return monaco.value!
  }
  monacoLoading.value = true
  const mod = await import('monaco-editor')
  monaco.value = mod as unknown as typeof MonacoTypes
  monacoLoading.value = false
  return mod as unknown as typeof MonacoTypes
}

// Per-file state
const expanded = ref<Record<number, boolean>>({})
const mounted = ref<Record<number, boolean>>({})  // tracks whether editor already created
const singleContainers = ref<Record<number, HTMLElement | null>>({})
const diffContainers = ref<Record<number, HTMLElement | null>>({})

const singleEditors = new Map<number, MonacoTypes.editor.IStandaloneCodeEditor>()
const diffEditors = new Map<number, MonacoTypes.editor.IStandaloneDiffEditor>()
const resizeObservers = new Map<number, ResizeObserver>()

function toggleFile(idx: number) {
  expanded.value[idx] = !expanded.value[idx]
  if (expanded.value[idx] && !mounted.value[idx]) {
    // First expand — create the editor lazily
    nextTick(() => createEditorForFile(idx))
  } else if (expanded.value[idx]) {
    // Already created — just relayout (Monaco needs this after being hidden)
    nextTick(() => layoutEditor(idx))
  }
}

function setContainerRef(idx: number, type: 'single' | 'diff', el: any) {
  if (!el) return
  if (type === 'single') {
    singleContainers.value[idx] = el as HTMLElement
  } else {
    diffContainers.value[idx] = el as HTMLElement
  }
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

async function createEditorForFile(idx: number) {
  const file = props.files[idx]
  if (!file) return
  const m = await ensureMonaco()
  // Bail out if user already collapsed while monaco was loading.
  if (!expanded.value[idx]) return
  const lang = getLanguage(file.path)

  // Single editor (for added files)
  if (file.status === 'added' || !file.original) {
    const container = singleContainers.value[idx]
    if (!container) return
    disposeEditor(idx)
    const editor = m.editor.create(container, {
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
      automaticLayout: false,
      wordWrap: 'on',
    })
    singleEditors.set(idx, editor)
    attachResizeObserver(idx, container)
  } else {
    const container = diffContainers.value[idx]
    if (!container) return
    disposeEditor(idx)
    const diffEditor = m.editor.createDiffEditor(container, {
      theme: 'vs',
      readOnly: true,
      renderSideBySide: true,
      minimap: { enabled: false },
      scrollBeyondLastLine: false,
      fontSize: 13,
      overviewRulerLanes: 0,
      scrollbar: { verticalScrollbarSize: 8, horizontalScrollbarSize: 8 },
      automaticLayout: false,
      folding: true,
      renderMarginRevertIcon: false,
    })
    const originalModel = m.editor.createModel(file.original || '', lang)
    const modifiedModel = m.editor.createModel(file.modified || '', lang)
    diffEditor.setModel({ original: originalModel, modified: modifiedModel })
    diffEditors.set(idx, diffEditor)
    attachResizeObserver(idx, container)
  }
  mounted.value[idx] = true
}

function attachResizeObserver(idx: number, container: HTMLElement) {
  // Detach previous
  resizeObservers.get(idx)?.disconnect()
  if (typeof ResizeObserver === 'undefined') return
  const ro = new ResizeObserver(() => {
    layoutEditor(idx)
  })
  ro.observe(container)
  resizeObservers.set(idx, ro)
}

function layoutEditor(idx: number) {
  singleEditors.get(idx)?.layout()
  diffEditors.get(idx)?.layout()
}

function disposeEditor(idx: number) {
  const se = singleEditors.get(idx)
  if (se) { se.dispose(); singleEditors.delete(idx) }
  const de = diffEditors.get(idx)
  if (de) {
    de.getOriginalEditor().getModel()?.dispose()
    de.getModifiedEditor().getModel()?.dispose()
    de.dispose()
    diffEditors.delete(idx)
  }
  resizeObservers.get(idx)?.disconnect()
  resizeObservers.delete(idx)
  mounted.value[idx] = false
}

function disposeAll() {
  Array.from(singleEditors.keys()).forEach(disposeEditor)
  Array.from(diffEditors.keys()).forEach(disposeEditor)
  singleEditors.clear()
  diffEditors.clear()
}

// Auto-expand first file
onMounted(() => {
  if (props.files.length > 0) {
    expanded.value[0] = true
    nextTick(() => createEditorForFile(0))
  }
})

onBeforeUnmount(() => {
  disposeAll()
})

// Reset state when files array changes (e.g., new pipeline selected)
watch(() => props.files, (newFiles, oldFiles) => {
  // If file identities changed, dispose everything
  if (!oldFiles || !newFiles || oldFiles.length !== newFiles.length ||
      oldFiles.some((f, i) => f.path !== newFiles[i].path)) {
    disposeAll()
    expanded.value = {}
    mounted.value = {}
    if (newFiles && newFiles.length > 0) {
      expanded.value[0] = true
      nextTick(() => createEditorForFile(0))
    }
  }
})
</script>

<style scoped>
.diff-viewer {
  margin-top: 12px;
  border: 1px solid #e0e0e0;
  border-radius: 6px;
  overflow: hidden;
  background: #fff;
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
  padding: 10px 14px;
  background: #f8f9fa;
  cursor: pointer;
  user-select: none;
  font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif;
  font-size: 13px;
  transition: background 0.12s;
  border-left: 3px solid transparent;
}
.diff-file-header:hover {
  background: #eef0f2;
  border-left-color: #409eff;
}

.diff-toggle {
  font-size: 10px;
  color: #666;
  width: 12px;
  text-align: center;
  transition: transform 0.12s;
}

.diff-path {
  flex: 1;
  font-weight: 500;
  color: #333;
  font-family: 'SF Mono', 'Fira Code', 'Consolas', 'Monaco', monospace;
  font-size: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.diff-badge {
  padding: 1px 8px;
  border-radius: 10px;
  font-size: 11px;
  font-weight: 500;
  flex-shrink: 0;
}
.diff-badge-green { background: #e6ffed; color: #1a7f37; }
.diff-badge-blue { background: #ddf4ff; color: #0969da; }
.diff-badge-gray { background: #f0f0f0; color: #666; }

.diff-stat {
  font-family: 'SF Mono', 'Consolas', monospace;
  font-size: 12px;
  font-weight: 600;
  flex-shrink: 0;
}
.diff-stat-add { color: #1a7f37; }
.diff-stat-del { color: #cf222e; }

.diff-file-content {
  border-top: 1px solid #eaeaea;
  background: #fff;
}

/* Responsive heights using min/max + viewport units */
.diff-editor-single {
  width: 100%;
  height: 50vh;
  min-height: 200px;
  max-height: 600px;
}

.diff-editor-diff {
  width: 100%;
  height: 60vh;
  min-height: 250px;
  max-height: 800px;
}

.diff-empty {
  padding: 24px;
  text-align: center;
  color: #999;
  font-size: 13px;
}

/* On small screens, allow diff editor to be shorter */
@media (max-height: 700px) {
  .diff-editor-single { height: 40vh; min-height: 150px; }
  .diff-editor-diff { height: 45vh; min-height: 180px; }
}
</style>
