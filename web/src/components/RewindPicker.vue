<script setup lang="ts">
import type { ChatMessage } from '../types'

const props = defineProps<{ messages: ChatMessage[] }>()
const emit = defineEmits<{ close: []; pick: [text: string] }>()

// 历史用户消息，最新在前，最多 20 条。
const items = props.messages
  .filter((m) => m.role === 'user' && m.text.trim())
  .slice(-20)
  .reverse()
</script>

<template>
  <div class="modal-mask" @click.self="emit('close')">
    <div class="modal">
      <div class="modal-head">
        <div class="modal-path">回到历史对话</div>
        <button class="icon-btn" @click="emit('close')">✕</button>
      </div>
      <div class="modal-body">
        <div v-if="!items.length" class="sparse">没有历史消息</div>
        <button v-for="(m, i) in items" :key="m.id" class="rewind-row" @click="emit('pick', m.text)">
          <span class="rewind-idx">{{ items.length - i }}</span>
          <span class="rewind-text">{{ m.text.slice(0, 120) }}</span>
        </button>
      </div>
    </div>
  </div>
</template>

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
