<template>
  <div class="code-preview">
    <div class="code-preview-tabs">
      <div
        v-for="file in fileList"
        :key="file"
        class="code-tab"
        :class="{ active: activeTab === file }"
        @click="activeTab = file"
      >
        {{ fileName(file) }}
      </div>
    </div>
    <div class="code-content">
      <pre><code :class="diffClass(line)" v-for="(line, idx) in currentLines" :key="idx">{{ line }}
</code></pre>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed } from 'vue'

const props = defineProps<{
  files: string[] | Record<string, string>
  workspaceRoot?: string
  diff?: boolean
}>()

const activeTab = ref('')

const fileList = computed(() => {
  if (Array.isArray(props.files)) {
    return props.files
  }
  return Object.keys(props.files)
})

if (fileList.value.length > 0 && !activeTab.value) {
  activeTab.value = fileList.value[0]
}

const currentLines = computed(() => {
  let content = ''
  if (Array.isArray(props.files)) {
    const file = activeTab.value
    content = file ? `// 文件: ${file}\n// 内容将从工作区加载` : ''
  } else {
    content = props.files[activeTab.value] || ''
  }
  return content.split('\n')
})

function fileName(path: string): string {
  const parts = path.split('/')
  return parts[parts.length - 1] || path
}

function diffClass(line: string): string {
  if (!props.diff) return ''
  if (line.startsWith('+') && !line.startsWith('+++')) return 'diff-added'
  if (line.startsWith('-') && !line.startsWith('---')) return 'diff-removed'
  return ''
}
</script>

<style scoped>
.code-preview {
  background: #0d0d18;
  border-radius: 12px;
  overflow: hidden;
  margin-top: 14px;
  border: 1px solid var(--border-subtle, #1f1f35);
}

.code-preview-tabs {
  display: flex;
  background: #0a0a14;
  border-bottom: 1px solid var(--border-subtle, #1f1f35);
  overflow-x: auto;
}

.code-tab {
  padding: 10px 18px;
  color: var(--text-muted, #6b6b85);
  font-size: 13px;
  cursor: pointer;
  border-bottom: 2px solid transparent;
  white-space: nowrap;
  transition: all 0.2s;
  font-weight: 500;
}

.code-tab:hover {
  color: var(--text-secondary, #9d9db5);
  background: rgba(255, 255, 255, 0.03);
}

.code-tab.active {
  color: var(--accent-light, #a29bfe);
  border-bottom-color: var(--accent, #6c5ce7);
  background: #0d0d18;
}

.code-content {
  padding: 18px;
  overflow: auto;
  max-height: 400px;
}

.code-content pre {
  margin: 0;
  color: #d4d4d4;
  font-family: 'JetBrains Mono', 'Menlo', 'Monaco', 'Courier New', monospace;
  font-size: 13px;
  line-height: 1.6;
}

.code-content code {
  font-family: inherit;
  font-size: inherit;
}

.diff-added {
  background: rgba(0, 206, 201, 0.1);
  color: var(--success, #00cec9);
}

.diff-removed {
  background: rgba(255, 118, 117, 0.1);
  color: var(--danger, #ff7675);
}
</style>
