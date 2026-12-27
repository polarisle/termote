<script setup lang="ts">
import { ref } from 'vue'
import type { ChatMessage } from '../types'

const props = defineProps<{ messages: ChatMessage[] }>()
const emit = defineEmits<{ close: []; pick: [text: string, mode: string] }>()

// 第一步选消息，第二步选处理方式（仅对话 / 连代码一起恢复）。
const chosen = ref<ChatMessage | null>(null)

// 历史用户消息，最新在前，最多 20 条。
const items = props.messages
  .filter((m) => m.role === 'user' && m.text.trim())
  .slice(-20)
  .reverse()
</script>

<template>
  <div class="modal-mask" @click.self="chosen = null; emit('close')">
    <div class="modal">
      <div class="modal-head">
        <div class="modal-path">{{ chosen ? '选择处理方式' : '回到历史对话' }}</div>
        <button class="icon-btn" @click="chosen ? (chosen = null) : emit('close')">✕</button>
      </div>
      <div class="modal-body">
        <template v-if="!chosen">
          <div v-if="!items.length" class="sparse">没有历史消息</div>
          <button v-for="m in items" :key="m.id" class="rewind-row" @click="chosen = m">
            <span class="rewind-text">{{ m.text.slice(0, 120) }}</span>
          </button>
        </template>
        <template v-else>
          <div class="mode-preview">{{ chosen.text.slice(0, 160) }}</div>
          <button class="rewind-row" @click="emit('pick', chosen.text, 'code')">
            <span class="rewind-text">恢复对话和代码（文件也回到该时点）</span>
          </button>
          <button class="rewind-row" @click="emit('pick', chosen.text, 'chat')">
            <span class="rewind-text">仅恢复对话</span>
          </button>
        </template>
      </div>
    </div>
  </div>
</template>

<style scoped>
.mode-preview {
  color: var(--text-dim);
  font-size: 12.5px;
  padding: 8px 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
  margin-bottom: 8px;
  max-height: 90px;
  overflow: hidden;
  word-break: break-all;
}
</style>

<style scoped>
.rewind-row {
  display: flex;
  align-items: baseline;
  gap: 10px;
  width: 100%;
  text-align: left;
  padding: 10px 12px;
  border-radius: 10px;
}

.rewind-row:hover {
  background: var(--bg-hover);
}

.rewind-idx {
  flex: none;
  color: var(--text-dim);
  font-family: ui-monospace, Menlo, monospace;
  font-size: 11px;
  min-width: 20px;
  text-align: right;
}

.rewind-text {
  font-size: 13.5px;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  word-break: break-all;
}
</style>
