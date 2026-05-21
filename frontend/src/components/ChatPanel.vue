<template>
  <div class="chat-panel">
    <div ref="messagesContainer" class="chat-messages">
      <div
        v-for="(msg, idx) in messages"
        :key="idx"
        class="chat-message"
        :class="msg.role"
      >
        <div v-if="msg.role === 'system'" class="chat-bubble">
          {{ msg.content }}
        </div>
        <div v-else class="chat-bubble" v-html="renderMarkdown(msg.content)"></div>
      </div>
      <div v-if="loading" class="chat-message assistant">
        <div class="typing-indicator">思考中...</div>
      </div>
    </div>
    <div class="chat-input-area">
      <el-input
        v-model="inputText"
        placeholder="输入你的问题..."
        @keydown.enter.exact="sendMessage"
      >
        <template #append>
          <el-button :loading="loading" @click="sendMessage">
            <el-icon><Promotion /></el-icon>
          </el-button>
        </template>
      </el-input>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, nextTick, watch } from 'vue'
import axios from 'axios'
import MarkdownIt from 'markdown-it'
import { Promotion } from '@element-plus/icons-vue'

interface ChatMessage {
  role: 'user' | 'assistant' | 'system'
  content: string
}

const md = new MarkdownIt({
  html: false,
  linkify: true,
  breaks: true
})

const messages = ref<ChatMessage[]>([
  {
    role: 'system',
    content: '与 AI 助手对话，可以咨询需求、架构或任何技术问题。'
  }
])

const inputText = ref('')
const loading = ref(false)
const messagesContainer = ref<HTMLElement | null>(null)

function renderMarkdown(text: string): string {
  return md.render(text)
}

async function sendMessage() {
  const text = inputText.value.trim()
  if (!text || loading.value) return

  messages.value.push({ role: 'user', content: text })
  inputText.value = ''
  loading.value = true

  await nextTick()
  scrollToBottom()

  try {
    const { data } = await axios.post('/api/chat', { message: text })
    messages.value.push({ role: 'assistant', content: data.reply || '暂无回复' })
  } catch (err: any) {
    messages.value.push({
      role: 'system',
      content: '错误: ' + (err.response?.data?.error || err.message || '请求失败')
    })
  } finally {
    loading.value = false
    await nextTick()
    scrollToBottom()
  }
}

function scrollToBottom() {
  if (messagesContainer.value) {
    messagesContainer.value.scrollTop = messagesContainer.value.scrollHeight
  }
}

watch(() => messages.value.length, () => {
  nextTick(scrollToBottom)
})
</script>

<style scoped>
.chat-panel {
  display: flex;
  flex-direction: column;
  height: 400px;
  border: 1px solid var(--border-subtle, #2a2a42);
  border-radius: 16px;
  overflow: hidden;
  background: var(--bg-secondary, #161625);
}

.chat-messages {
  flex: 1;
  overflow-y: auto;
  padding: 20px;
}

.chat-message {
  margin-bottom: 14px;
  display: flex;
  flex-direction: column;
}

.chat-message.user {
  align-items: flex-end;
}

.chat-message.assistant {
  align-items: flex-start;
}

.chat-message.system {
  align-items: center;
}

.chat-bubble {
  max-width: 75%;
  padding: 12px 16px;
  border-radius: 16px;
  font-size: 14px;
  line-height: 1.6;
  word-break: break-word;
}

.chat-message.user .chat-bubble {
  background: var(--accent, #6c5ce7);
  color: #fff;
  border-bottom-right-radius: 4px;
}

.chat-message.assistant .chat-bubble {
  background: var(--bg-card, #1c1c2e);
  color: var(--text-primary, #e8e8f0);
  border: 1px solid var(--border-subtle, #2a2a42);
  border-bottom-left-radius: 4px;
}

.chat-message.assistant .chat-bubble :deep(p) {
  margin: 0 0 8px 0;
}

.chat-message.assistant .chat-bubble :deep(p:last-child) {
  margin-bottom: 0;
}

.chat-message.assistant .chat-bubble :deep(code) {
  background: rgba(255, 255, 255, 0.08);
  padding: 2px 6px;
  border-radius: 4px;
  font-size: 13px;
  font-family: 'JetBrains Mono', 'Menlo', 'Monaco', monospace;
}

.chat-message.assistant .chat-bubble :deep(pre) {
  background: #0d0d18;
  color: #d4d4d4;
  padding: 14px;
  border-radius: 12px;
  overflow-x: auto;
  margin: 10px 0;
  border: 1px solid var(--border-subtle, #2a2a42);
}

.chat-message.assistant .chat-bubble :deep(pre code) {
  background: none;
  padding: 0;
  color: inherit;
}

.chat-message.system .chat-bubble {
  background: var(--bg-card, #1c1c2e);
  color: var(--text-muted, #6b6b85);
  font-size: 12px;
  padding: 8px 14px;
  border-radius: 12px;
}

.typing-indicator {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 10px 16px;
  background: var(--bg-card, #1c1c2e);
  border: 1px solid var(--border-subtle, #2a2a42);
  border-radius: 16px;
  color: var(--text-muted, #6b6b85);
  font-size: 13px;
}

.chat-input-area {
  padding: 14px 18px;
  border-top: 1px solid var(--border-subtle, #2a2a42);
  background: var(--bg-card, #1c1c2e);
  display: flex;
  gap: 8px;
}
</style>
